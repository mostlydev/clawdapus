package apple

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// entry is one member of a synthetic image layer.
type entry struct {
	name     string
	body     string
	typeflag byte // 0 means a regular file
	linkname string
}

func file(name, body string) entry { return entry{name: name, body: body} }
func dir(name string) entry        { return entry{name: name, typeflag: tar.TypeDir} }
func whiteout(name string) entry {
	return file(filepath.ToSlash(filepath.Join(filepath.Dir(name), ".wh."+filepath.Base(name))), "")
}
func opaque(dirName string) entry { return file(dirName+"/.wh..wh..opq", "") }

// imageBuilder assembles an OCI image layout tar the way a runtime saves one.
type imageBuilder struct {
	t     *testing.T
	blobs map[string][]byte
}

func newImageBuilder(t *testing.T) *imageBuilder {
	return &imageBuilder{t: t, blobs: map[string][]byte{}}
}

func (b *imageBuilder) add(mediaType string, data []byte, platform *Platform) descriptor {
	sum := sha256.Sum256(data)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	b.blobs[digest] = data
	return descriptor{MediaType: mediaType, Digest: digest, Size: int64(len(data)), Platform: platform}
}

func (b *imageBuilder) json(mediaType string, value interface{}, platform *Platform) descriptor {
	data, err := json.Marshal(value)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.add(mediaType, data, platform)
}

func (b *imageBuilder) layer(compressed bool, entries ...entry) descriptor {
	var raw bytes.Buffer
	writer := tar.NewWriter(&raw)
	for _, e := range entries {
		header := &tar.Header{Name: e.name, Mode: 0o644, Typeflag: e.typeflag, Linkname: e.linkname}
		if e.typeflag == 0 {
			header.Typeflag = tar.TypeReg
			header.Size = int64(len(e.body))
		}
		if err := writer.WriteHeader(header); err != nil {
			b.t.Fatal(err)
		}
		if header.Typeflag == tar.TypeReg {
			if _, err := writer.Write([]byte(e.body)); err != nil {
				b.t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		b.t.Fatal(err)
	}
	if !compressed {
		return b.add("application/vnd.oci.image.layer.v1.tar", raw.Bytes(), nil)
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	zw.Write(raw.Bytes())
	zw.Close()
	return b.add("application/vnd.oci.image.layer.v1.tar+gzip", zipped.Bytes(), nil)
}

// manifest adds an image for platform. When declare is false the descriptor
// carries no platform, as a single-image save does; it is then read from the
// image config.
func (b *imageBuilder) manifest(platform Platform, declare bool, layers ...descriptor) descriptor {
	config := b.json("application/vnd.oci.image.config.v1+json", platform, nil)
	var declared *Platform
	if declare {
		declared = &platform
	}
	return b.json("application/vnd.oci.image.manifest.v1+json", imageManifest{Config: config, Layers: layers}, declared)
}

func (b *imageBuilder) index(manifests ...descriptor) descriptor {
	return b.json("application/vnd.oci.image.index.v1+json", imageIndex{Manifests: manifests}, nil)
}

// save writes the layout tar with top as index.json's manifests.
func (b *imageBuilder) save(top ...descriptor) string {
	path := filepath.Join(b.t.TempDir(), "image.tar")
	out, err := os.Create(path)
	if err != nil {
		b.t.Fatal(err)
	}
	defer out.Close()
	writer := tar.NewWriter(out)
	write := func(name string, data []byte) {
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			b.t.Fatal(err)
		}
		if _, err := writer.Write(data); err != nil {
			b.t.Fatal(err)
		}
	}
	write("oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`))
	index, _ := json.Marshal(imageIndex{Manifests: top})
	write("index.json", index)
	for digest, data := range b.blobs {
		write("blobs/sha256/"+strings.TrimPrefix(digest, "sha256:"), data)
	}
	if err := writer.Close(); err != nil {
		b.t.Fatal(err)
	}
	return path
}

func read(t *testing.T, tarPath, filePath string) ([]byte, error) {
	t.Helper()
	l, err := openLayout(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.readFile(NativePlatform, filePath, 1<<10)
}

func singleImage(t *testing.T, compressed bool, layers ...[]entry) string {
	b := newImageBuilder(t)
	var descriptors []descriptor
	for _, entries := range layers {
		descriptors = append(descriptors, b.layer(compressed, entries...))
	}
	return b.save(b.manifest(NativePlatform, false, descriptors...))
}

func TestReadFileLayerSemantics(t *testing.T) {
	cases := []struct {
		name    string
		layers  [][]entry // lowest first
		want    string
		missing bool
	}{
		{"single layer", [][]entry{{dir("app"), file("app/.claw-describe.json", "v1")}}, "v1", false},
		{"upper layer replaces the file", [][]entry{{file("app/.claw-describe.json", "old")}, {file("app/.claw-describe.json", "new")}}, "new", false},
		{"unrelated upper layer leaves it", [][]entry{{file("app/.claw-describe.json", "kept")}, {file("etc/other", "x")}}, "kept", false},
		{"whiteout of the file", [][]entry{{file("app/.claw-describe.json", "gone")}, {whiteout("app/.claw-describe.json")}}, "", true},
		{"whiteout of a parent directory", [][]entry{{file("app/.claw-describe.json", "gone")}, {whiteout("app")}}, "", true},
		{"opaque parent directory", [][]entry{{file("app/.claw-describe.json", "gone")}, {dir("app"), opaque("app")}}, "", true},
		// An opaque directory hides lower layers only; the layer's own files stay.
		{"opaque directory with a new file in the same layer", [][]entry{{file("app/.claw-describe.json", "old")}, {opaque("app"), file("app/.claw-describe.json", "fresh")}}, "fresh", false},
		{"removed then added again above", [][]entry{{file("app/.claw-describe.json", "v1")}, {whiteout("app")}, {file("app/.claw-describe.json", "v3")}}, "v3", false},
		{"parent directory replaced by a file", [][]entry{{file("app/.claw-describe.json", "gone")}, {file("app", "now a file")}}, "", true},
		{"never present", [][]entry{{file("etc/other", "x")}}, "", true},
		{"whiteout of a sibling does not hide it", [][]entry{{file("app/.claw-describe.json", "kept")}, {whiteout("app/other")}}, "kept", false},
	}
	for _, tc := range cases {
		for _, compressed := range []bool{false, true} {
			name := tc.name
			if compressed {
				name += " (gzip)"
			}
			t.Run(name, func(t *testing.T) {
				got, err := read(t, singleImage(t, compressed, tc.layers...), "/app/.claw-describe.json")
				if tc.missing {
					if !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("got %q, %v; want os.ErrNotExist", got, err)
					}
					return
				}
				if err != nil || string(got) != tc.want {
					t.Fatalf("got %q, %v; want %q", got, err, tc.want)
				}
			})
		}
	}
}

func TestReadFilePathForms(t *testing.T) {
	image := singleImage(t, true, []entry{file("./app/skill.md", "body")})
	for _, form := range []string{"/app/skill.md", "app/skill.md", "./app/skill.md", "/app//skill.md"} {
		if got, err := read(t, image, form); err != nil || string(got) != "body" {
			t.Fatalf("%q: got %q, %v", form, got, err)
		}
	}
	for _, form := range []string{"/app/../etc/passwd", "../x", "", "/"} {
		if _, err := read(t, image, form); err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%q: got %v; want a refusal, not a missing file", form, err)
		}
	}
}

// A file reached through a link, or that is itself a link or directory, is
// refused: following it could read something other than what was asked for.
func TestReadFileRefusesLinksAndNonFiles(t *testing.T) {
	cases := map[string][]entry{
		"symlink":       {{name: "app/skill.md", typeflag: tar.TypeSymlink, linkname: "/etc/shadow"}},
		"hardlink":      {{name: "app/skill.md", typeflag: tar.TypeLink, linkname: "etc/shadow"}},
		"directory":     {dir("app/skill.md")},
		"linked parent": {{name: "app", typeflag: tar.TypeSymlink, linkname: "/etc"}},
		"device":        {{name: "app/skill.md", typeflag: tar.TypeChar}},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := read(t, singleImage(t, false, []entry{file("app/skill.md", "real")}, entries), "/app/skill.md")
			if err == nil || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("got %v; want a refusal", err)
			}
		})
	}
}

func TestReadFileSizeBound(t *testing.T) {
	image := singleImage(t, true, []entry{file("app/big", strings.Repeat("x", 1<<10+1)), file("app/fits", strings.Repeat("x", 1<<10))})
	if _, err := read(t, image, "/app/big"); err == nil || !strings.Contains(err.Error(), "more than the 1024 allowed") {
		t.Fatalf("got %v", err)
	}
	if got, err := read(t, image, "/app/fits"); err != nil || len(got) != 1<<10 {
		t.Fatalf("got %d bytes, %v", len(got), err)
	}
}

func TestPlatformSelection(t *testing.T) {
	amd64 := Platform{OS: "linux", Architecture: "amd64"}
	attestation := Platform{OS: "unknown", Architecture: "unknown"}

	t.Run("multi-arch index picks arm64", func(t *testing.T) {
		b := newImageBuilder(t)
		image := b.save(b.index(
			b.manifest(amd64, true, b.layer(true, file("arch", "amd64"))),
			b.manifest(NativePlatform, true, b.layer(true, file("arch", "arm64"))),
			b.manifest(attestation, true, b.layer(false, file("arch", "attestation"))),
		))
		if got, err := read(t, image, "/arch"); err != nil || string(got) != "arm64" {
			t.Fatalf("got %q, %v", got, err)
		}
	})

	// No implicit emulation: an image without an arm64 variant is an error
	// that says what the image does have.
	t.Run("amd64-only image is refused", func(t *testing.T) {
		b := newImageBuilder(t)
		for name, image := range map[string]string{
			"declared on the descriptor": b.save(b.index(b.manifest(amd64, true, b.layer(true, file("arch", "amd64"))))),
			"only in the image config":   b.save(b.manifest(amd64, false, b.layer(true, file("arch", "amd64")))),
		} {
			_, err := read(t, image, "/arch")
			var noPlatform *NoPlatformError
			if !errors.As(err, &noPlatform) || !strings.Contains(err.Error(), "linux/arm64") || !strings.Contains(err.Error(), "linux/amd64") {
				t.Fatalf("%s: got %v", name, err)
			}
		}
	})

	t.Run("two arm64 images in one save are ambiguous", func(t *testing.T) {
		b := newImageBuilder(t)
		image := b.save(
			b.manifest(NativePlatform, false, b.layer(true, file("arch", "one"))),
			b.manifest(NativePlatform, false, b.layer(true, file("arch", "two"))),
		)
		if _, err := read(t, image, "/arch"); err == nil || !strings.Contains(err.Error(), "expected one image") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestCorruptSavedImageIsRefused(t *testing.T) {
	t.Run("layer content does not match its digest", func(t *testing.T) {
		b := newImageBuilder(t)
		layer := b.layer(true, file("app/skill.md", "body"))
		tampered := append([]byte{}, b.blobs[layer.Digest]...)
		tampered[len(tampered)-1] ^= 0xff
		b.blobs[layer.Digest] = tampered
		_, err := read(t, b.save(b.manifest(NativePlatform, false, layer)), "/app/skill.md")
		if err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("manifest content does not match its digest", func(t *testing.T) {
		b := newImageBuilder(t)
		manifest := b.manifest(NativePlatform, false, b.layer(true, file("app/skill.md", "body")))
		b.blobs[manifest.Digest] = append(b.blobs[manifest.Digest], ' ')
		if _, err := read(t, b.save(manifest), "/app/skill.md"); err == nil || !strings.Contains(err.Error(), "does not match its digest") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("missing blob", func(t *testing.T) {
		b := newImageBuilder(t)
		layer := b.layer(true, file("app/skill.md", "body"))
		manifest := b.manifest(NativePlatform, false, layer)
		delete(b.blobs, layer.Digest)
		if _, err := read(t, b.save(manifest), "/app/skill.md"); err == nil || !strings.Contains(err.Error(), "missing blob") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("zstd layer is named, not misread", func(t *testing.T) {
		b := newImageBuilder(t)
		layer := b.add("application/vnd.oci.image.layer.v1.tar+zstd", []byte{0x28, 0xb5, 0x2f, 0xfd, 0, 0, 0, 0}, nil)
		if _, err := read(t, b.save(b.manifest(NativePlatform, false, layer)), "/app/skill.md"); err == nil || !strings.Contains(err.Error(), "zstd") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("not an image layout", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "x.tar")
		var buf bytes.Buffer
		w := tar.NewWriter(&buf)
		w.WriteHeader(&tar.Header{Name: "hello", Size: 2, Typeflag: tar.TypeReg, Mode: 0o644})
		w.Write([]byte("hi"))
		w.Close()
		os.WriteFile(path, buf.Bytes(), 0o644)
		if _, err := read(t, path, "/app/skill.md"); err == nil || !strings.Contains(err.Error(), "index.json") {
			t.Fatalf("got %v", err)
		}
	})
}
