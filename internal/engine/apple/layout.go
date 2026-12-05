// Package apple drives Apple's container runtime through its `container` CLI.
package apple

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// Platform is an image platform, such as linux/arm64.
type Platform struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
}

func (p Platform) String() string { return p.OS + "/" + p.Architecture }

// NativePlatform is the only platform the Apple runtime runs without
// emulation, and the only one claw uses on it.
var NativePlatform = Platform{OS: "linux", Architecture: "arm64"}

const (
	// maxMetadataBytes bounds an index, manifest or config blob.
	maxMetadataBytes = 4 << 20
	// maxIndexDepth bounds how deeply image indexes may nest.
	maxIndexDepth = 4

	whiteoutPrefix = ".wh."
	opaqueMarker   = ".wh..wh..opq"
)

type descriptor struct {
	MediaType string    `json:"mediaType"`
	Digest    string    `json:"digest"`
	Size      int64     `json:"size"`
	Platform  *Platform `json:"platform,omitempty"`
}

type imageIndex struct {
	Manifests []descriptor `json:"manifests"`
}

type imageManifest struct {
	Config descriptor   `json:"config"`
	Layers []descriptor `json:"layers"`
	// digest is the verified digest the manifest was read under.
	digest string
}

// layout is a saved image: a tar of an OCI image layout, read in place.
type layout struct {
	file    *os.File
	entries map[string]tarEntry
}

type tarEntry struct {
	offset int64
	size   int64
}

// openLayout indexes the members of an OCI layout tar without unpacking it.
func openLayout(tarPath string) (*layout, error) {
	file, err := os.Open(tarPath)
	if err != nil {
		return nil, err
	}
	l := &layout{file: file, entries: map[string]tarEntry{}}
	reader := tar.NewReader(file)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("read saved image: %w", err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		// archive/tar reads headers unbuffered, so the file position after
		// Next is where this member's content starts.
		offset, err := file.Seek(0, io.SeekCurrent)
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("read saved image: %w", err)
		}
		l.entries[path.Clean(header.Name)] = tarEntry{offset: offset, size: header.Size}
	}
	return l, nil
}

func (l *layout) Close() error { return l.file.Close() }

// blob opens a blob by digest. The caller verifies content it reads fully
// through verifiedBlob; raw access is for streaming layers.
func (l *layout) blob(digest string) (*io.SectionReader, error) {
	algorithm, encoded, ok := strings.Cut(digest, ":")
	if !ok || algorithm != "sha256" || len(encoded) != sha256.Size*2 {
		return nil, fmt.Errorf("unsupported blob digest %q", digest)
	}
	if _, err := hex.DecodeString(encoded); err != nil {
		return nil, fmt.Errorf("unsupported blob digest %q", digest)
	}
	entry, ok := l.entries[path.Join("blobs", algorithm, encoded)]
	if !ok {
		return nil, fmt.Errorf("saved image is missing blob %s", digest)
	}
	return io.NewSectionReader(l.file, entry.offset, entry.size), nil
}

// metadata reads a small blob whole and checks it against its digest.
func (l *layout) metadata(digest string) ([]byte, error) {
	blob, err := l.blob(digest)
	if err != nil {
		return nil, err
	}
	if blob.Size() > maxMetadataBytes {
		return nil, fmt.Errorf("blob %s is %d bytes, more than the %d allowed for image metadata", digest, blob.Size(), maxMetadataBytes)
	}
	data, err := io.ReadAll(blob)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if "sha256:"+hex.EncodeToString(sum[:]) != digest {
		return nil, fmt.Errorf("blob %s does not match its digest", digest)
	}
	return data, nil
}

// manifestFor returns the manifest of the image's variant for platform.
func (l *layout) manifestFor(platform Platform) (*imageManifest, error) {
	entry, ok := l.entries["index.json"]
	if !ok {
		return nil, errors.New("saved image has no index.json: not an OCI image layout")
	}
	if entry.size > maxMetadataBytes {
		return nil, errors.New("saved image index.json is too large")
	}
	data, err := io.ReadAll(io.NewSectionReader(l.file, entry.offset, entry.size))
	if err != nil {
		return nil, err
	}
	var index imageIndex
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, fmt.Errorf("read saved image index.json: %w", err)
	}
	found, seen, err := l.resolve(index.Manifests, platform, 0)
	if err != nil {
		return nil, err
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return nil, &NoPlatformError{Want: platform, Have: seen}
	default:
		return nil, fmt.Errorf("saved image holds %d manifests for %s; expected one image", len(found), platform)
	}
}

// NoPlatformError means the image has no variant for the wanted platform.
type NoPlatformError struct {
	Want Platform
	Have []Platform
}

func (e *NoPlatformError) Error() string {
	if len(e.Have) == 0 {
		return fmt.Sprintf("image has no %s variant", e.Want)
	}
	have := make([]string, len(e.Have))
	for i, p := range e.Have {
		have[i] = p.String()
	}
	return fmt.Sprintf("image has no %s variant (it has %s)", e.Want, strings.Join(have, ", "))
}

func isIndexMediaType(mediaType string) bool {
	return mediaType == "application/vnd.oci.image.index.v1+json" ||
		mediaType == "application/vnd.docker.distribution.manifest.list.v2+json"
}

// resolve walks descriptors, descending into nested indexes, and returns the
// manifests for platform plus every platform it saw.
func (l *layout) resolve(descriptors []descriptor, platform Platform, depth int) ([]*imageManifest, []Platform, error) {
	if depth > maxIndexDepth {
		return nil, nil, errors.New("saved image nests image indexes too deeply")
	}
	var found []*imageManifest
	var seen []Platform
	for _, d := range descriptors {
		if isIndexMediaType(d.MediaType) {
			data, err := l.metadata(d.Digest)
			if err != nil {
				return nil, nil, err
			}
			var nested imageIndex
			if err := json.Unmarshal(data, &nested); err != nil {
				return nil, nil, fmt.Errorf("read image index %s: %w", d.Digest, err)
			}
			manifests, platforms, err := l.resolve(nested.Manifests, platform, depth+1)
			if err != nil {
				return nil, nil, err
			}
			found = append(found, manifests...)
			seen = append(seen, platforms...)
			continue
		}
		// Attestation manifests and the like carry a platform that is not a
		// real one; a declared platform that differs is skipped unread.
		if d.Platform != nil && *d.Platform != platform {
			if d.Platform.OS != "unknown" {
				seen = append(seen, *d.Platform)
			}
			continue
		}
		data, err := l.metadata(d.Digest)
		if err != nil {
			return nil, nil, err
		}
		var manifest imageManifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, nil, fmt.Errorf("read image manifest %s: %w", d.Digest, err)
		}
		manifest.digest = d.Digest
		actual := d.Platform
		if actual == nil {
			// A bare manifest says its platform only in its config.
			config, err := l.metadata(manifest.Config.Digest)
			if err != nil {
				return nil, nil, err
			}
			actual = &Platform{}
			if err := json.Unmarshal(config, actual); err != nil {
				return nil, nil, fmt.Errorf("read image config %s: %w", manifest.Config.Digest, err)
			}
		}
		seen = append(seen, *actual)
		if *actual == platform {
			found = append(found, &manifest)
		}
	}
	return found, seen, nil
}

// readFile returns the content of filePath in the image's variant for
// platform, as the layers leave it. A path that no layer provides, or that an
// upper layer deletes, is os.ErrNotExist.
func (l *layout) readFile(platform Platform, filePath string, maxBytes int64) ([]byte, error) {
	target, err := cleanImagePath(filePath)
	if err != nil {
		return nil, err
	}
	manifest, err := l.manifestFor(platform)
	if err != nil {
		return nil, err
	}
	for i := len(manifest.Layers) - 1; i >= 0; i-- {
		result, err := l.scanLayer(manifest.Layers[i], target, maxBytes)
		if err != nil {
			return nil, fmt.Errorf("layer %s: %w", manifest.Layers[i].Digest, err)
		}
		switch {
		case result.found:
			return result.content, nil
		case result.hidden:
			return nil, fmt.Errorf("%w: %s (removed by an upper image layer)", os.ErrNotExist, filePath)
		}
	}
	return nil, fmt.Errorf("%w: %s", os.ErrNotExist, filePath)
}

type layerScan struct {
	found   bool
	content []byte
	// hidden: this layer removes the path from the layers beneath it.
	hidden bool
}

// scanLayer reads one layer to its end. The whole layer is read even after
// the file is found, because a later entry in the same layer can replace it
// and because the layer's digest is checked over every byte.
func (l *layout) scanLayer(layer descriptor, target string, maxBytes int64) (layerScan, error) {
	var scan layerScan
	blob, err := l.blob(layer.Digest)
	if err != nil {
		return scan, err
	}
	hash := sha256.New()
	stream, err := decompress(layer.MediaType, bufio.NewReader(io.TeeReader(blob, hash)))
	if err != nil {
		return scan, err
	}
	ancestors := ancestorsOf(target)
	reader := tar.NewReader(stream)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return scan, fmt.Errorf("read layer: %w", err)
		}
		name, err := cleanImagePath(header.Name)
		if err != nil {
			continue // an entry outside the image root cannot be the target
		}
		dir, base := path.Split(name)
		dir = strings.TrimSuffix(dir, "/")

		switch {
		case base == opaqueMarker:
			// Everything the lower layers put in dir is gone.
			if dir == "" || ancestors[dir] {
				scan.hidden = true
			}
		case strings.HasPrefix(base, whiteoutPrefix):
			removed := path.Join(dir, strings.TrimPrefix(base, whiteoutPrefix))
			if removed == target || ancestors[removed] {
				scan.hidden = true
			}
		case name == target:
			if header.Typeflag != tar.TypeReg {
				return scan, fmt.Errorf("%s is not a regular file in the image (tar type %q)", target, string(header.Typeflag))
			}
			if header.Size > maxBytes {
				return scan, fmt.Errorf("%s is %d bytes, more than the %d allowed", target, header.Size, maxBytes)
			}
			content, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
			if err != nil {
				return scan, fmt.Errorf("read %s: %w", target, err)
			}
			if int64(len(content)) > maxBytes {
				return scan, fmt.Errorf("%s is more than the %d bytes allowed", target, maxBytes)
			}
			scan.found, scan.content = true, content
		case ancestors[name] && header.Typeflag != tar.TypeDir:
			// A parent directory replaced by a file or link: nothing beneath
			// it survives from lower layers, and a link is never followed.
			if header.Typeflag == tar.TypeSymlink || header.Typeflag == tar.TypeLink {
				return scan, fmt.Errorf("%s is reached through a link at %s, which is not followed", target, name)
			}
			scan.hidden = true
			scan.found, scan.content = false, nil
		}
	}
	// Drain what the decompressor left unread so the digest covers the blob.
	if _, err := io.Copy(io.Discard, io.TeeReader(blob, hash)); err != nil {
		return scan, err
	}
	if "sha256:"+hex.EncodeToString(hash.Sum(nil)) != layer.Digest {
		return scan, errors.New("content does not match its digest")
	}
	return scan, nil
}

var (
	gzipMagic = []byte{0x1f, 0x8b}
	zstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}
)

// decompress opens a layer by what its bytes are, since a media type can be
// missing or wrong. zstd layers are refused by name instead of being misread.
func decompress(mediaType string, stream *bufio.Reader) (io.Reader, error) {
	magic, err := stream.Peek(4)
	if err != nil && err != io.EOF {
		return nil, err
	}
	switch {
	case bytes.HasPrefix(magic, gzipMagic):
		return gzip.NewReader(stream)
	case bytes.HasPrefix(magic, zstdMagic):
		return nil, fmt.Errorf("zstd-compressed layers are not supported (media type %q)", mediaType)
	default:
		return stream, nil
	}
}

// cleanImagePath turns a path into its form relative to the image root, and
// refuses one that would leave it.
func cleanImagePath(p string) (string, error) {
	cleaned := strings.TrimPrefix(path.Clean("/"+p), "/")
	if cleaned == "" {
		return "", fmt.Errorf("%q does not name a file in the image", p)
	}
	for _, segment := range strings.Split(p, "/") {
		if segment == ".." {
			return "", fmt.Errorf("%q leaves the image root", p)
		}
	}
	return cleaned, nil
}

func ancestorsOf(target string) map[string]bool {
	ancestors := map[string]bool{}
	for dir := path.Dir(target); dir != "." && dir != "/"; dir = path.Dir(dir) {
		ancestors[dir] = true
	}
	return ancestors
}
