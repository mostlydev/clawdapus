package apple

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/mostlydev/clawdapus/internal/engine"
)

// maxDockerfileBytes is the largest Dockerfile handed to `container build`.
// container 1.0.0 rejects 16384 bytes and more with a clear message, but
// fails between about 16150 and 16383 with only "Stream unexpectedly
// closed". 16120 bytes was the largest measured to build.
const maxDockerfileBytes = 16000

// DefaultMaxExtractBytes bounds a file read out of an image.
const DefaultMaxExtractBytes = 4 << 20

// ErrImageNotFound means the runtime has no image under that reference.
var ErrImageNotFound = errors.New("image not found")

// Images runs image operations on the Apple runtime. Every image is used as
// its linux/arm64 variant; nothing is pulled, built or read for emulation.
//
// An Images value caches saved images for its lifetime. Close removes them.
type Images struct {
	Run engine.Runner
	// CacheDir returns the directory scratch files go under. It defaults to
	// the user's cache directory, which the runtime's builder can read.
	CacheDir func() (string, error)

	mu      sync.Mutex
	scratch string
	saved   map[string]string // variant digest -> saved image tar
}

// Image is what the runtime knows about an image's linux/arm64 variant.
type Image struct {
	// Name is the reference as the runtime stores it.
	Name string
	// ID is the digest the reference points at: the image index.
	ID string
	// Digest is the manifest digest of the linux/arm64 variant.
	Digest      string
	Labels      map[string]string
	Environment []string
	User        string
	Volumes     map[string]struct{}
	Platforms   []Platform
}

type inspectedImage struct {
	ID            string `json:"id"`
	Configuration struct {
		Name string `json:"name"`
	} `json:"configuration"`
	Variants []struct {
		Digest   string   `json:"digest"`
		Platform Platform `json:"platform"`
		Config   struct {
			Config struct {
				Labels  map[string]string   `json:"Labels"`
				Env     []string            `json:"Env"`
				User    string              `json:"User"`
				Volumes map[string]struct{} `json:"Volumes"`
			} `json:"config"`
		} `json:"config"`
	} `json:"variants"`
}

func (i *Images) cli(ctx context.Context, args ...string) (engine.Result, error) {
	return i.stream(ctx, engine.Streams{}, args...)
}

// stream runs the CLI and, when the caller gave somewhere to write and the
// runner can stream, passes the output through as it arrives.
func (i *Images) stream(ctx context.Context, streams engine.Streams, args ...string) (engine.Result, error) {
	var result engine.Result
	var err error
	if streamer, ok := i.Run.(engine.StreamRunner); ok && (streams.Stdout != nil || streams.Stderr != nil) {
		result, err = streamer.RunStreams(ctx, streams, engine.AppleCLI, args...)
	} else {
		result, err = i.Run.Run(ctx, engine.AppleCLI, args...)
	}
	if err != nil {
		return result, fmt.Errorf("run `container %s`: %w", args[0], err)
	}
	return result, nil
}

// progress is the CLI's progress mode: line-by-line when someone is
// watching, none when the output is only kept for an error message.
func progress(streams engine.Streams) string {
	if streams.Stdout != nil || streams.Stderr != nil {
		return "plain"
	}
	return "none"
}

func failure(result engine.Result) string {
	text := strings.TrimSpace(string(result.Stderr))
	if text == "" {
		text = strings.TrimSpace(string(result.Stdout))
	}
	if text == "" {
		return fmt.Sprintf("exit status %d", result.ExitCode)
	}
	return strings.TrimPrefix(text[strings.LastIndex(text, "\n")+1:], "Error: ")
}

// Inspect describes the linux/arm64 variant of ref without starting it. A
// reference the runtime does not have is ErrImageNotFound; an image with no
// arm64 variant is a *NoPlatformError.
func (i *Images) Inspect(ctx context.Context, ref string) (*Image, error) {
	result, err := i.cli(ctx, "image", "inspect", ref)
	if err != nil {
		return nil, err
	}
	if result.ExitCode != 0 {
		if strings.Contains(string(result.Stderr), "image not found") {
			return nil, fmt.Errorf("%w: %s", ErrImageNotFound, ref)
		}
		return nil, fmt.Errorf("inspect image %q: %s", ref, failure(result))
	}
	var inspected []inspectedImage
	if err := json.Unmarshal(result.Stdout, &inspected); err != nil {
		return nil, fmt.Errorf("inspect image %q: cannot read the runtime's output: %w", ref, err)
	}
	if len(inspected) != 1 {
		return nil, fmt.Errorf("inspect image %q: the runtime described %d images", ref, len(inspected))
	}
	if inspected[0].ID == "" {
		return nil, fmt.Errorf("inspect image %q: the runtime gave the image no ID", ref)
	}
	return nativeImage(ref, inspected[0])
}

func imageID(id string) string { return "sha256:" + strings.TrimPrefix(id, "sha256:") }

func nativeImage(ref string, inspected inspectedImage) (*Image, error) {
	image := &Image{Name: inspected.Configuration.Name, ID: imageID(inspected.ID)}
	found := false
	for _, variant := range inspected.Variants {
		platform := Platform{OS: variant.Platform.OS, Architecture: variant.Platform.Architecture}
		if platform.OS == "unknown" {
			continue // attestations
		}
		image.Platforms = append(image.Platforms, platform)
		if platform == NativePlatform && !found {
			found = true
			image.Digest = variant.Digest
			image.Labels = variant.Config.Config.Labels
			image.Environment = variant.Config.Config.Env
			image.User = variant.Config.Config.User
			image.Volumes = variant.Config.Config.Volumes
		}
	}
	if !found {
		return nil, fmt.Errorf("image %q: %w", ref, &NoPlatformError{Want: NativePlatform, Have: image.Platforms})
	}
	return image, nil
}

// References lists every reference the runtime holds for the image id, in
// the short form Docker prints: the runtime stores "app:v1" under
// "docker.io/library/app:v1" once it has been tagged.
func (i *Images) References(ctx context.Context, id string) ([]string, error) {
	result, err := i.cli(ctx, "image", "list", "--format", "json")
	if err != nil {
		return nil, err
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("list images: %s", failure(result))
	}
	var listed []inspectedImage
	if err := json.Unmarshal(result.Stdout, &listed); err != nil {
		return nil, fmt.Errorf("list images: cannot read the runtime's output: %w", err)
	}
	var refs []string
	for _, image := range listed {
		if imageID(image.ID) == id {
			refs = append(refs, FamiliarName(image.Configuration.Name))
		}
	}
	sort.Strings(refs)
	return refs, nil
}

// FamiliarName shortens a Docker Hub reference the way Docker does:
// "docker.io/library/app:v1" is "app:v1" and "docker.io/org/app" is
// "org/app". Other registries are left alone.
func FamiliarName(name string) string {
	rest, ok := strings.CutPrefix(name, "docker.io/")
	if !ok {
		return name
	}
	return strings.TrimPrefix(rest, "library/")
}

// Exists reports whether the runtime has ref with a linux/arm64 variant.
func (i *Images) Exists(ctx context.Context, ref string) (bool, error) {
	_, err := i.Inspect(ctx, ref)
	var noPlatform *NoPlatformError
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrImageNotFound), errors.As(err, &noPlatform):
		return false, nil
	default:
		return false, err
	}
}

// Pull fetches the linux/arm64 variant of ref. An image published without
// one is a *NoPlatformError: no other architecture is pulled in its place.
func (i *Images) Pull(ctx context.Context, ref string) error {
	return i.PullTo(ctx, ref, engine.Streams{})
}

// PullTo is Pull with the runtime's progress written to streams.
func (i *Images) PullTo(ctx context.Context, ref string, streams engine.Streams) error {
	result, err := i.stream(ctx, streams, "image", "pull", "--progress", progress(streams), "--platform", NativePlatform.String(), ref)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		if strings.Contains(string(result.Stderr), "unsupported platform") {
			return fmt.Errorf("pull image %q: %w", ref, &NoPlatformError{Want: NativePlatform})
		}
		return fmt.Errorf("pull image %q: %s", ref, failure(result))
	}
	return nil
}

// Tag makes target another reference to source.
func (i *Images) Tag(ctx context.Context, source, target string) error {
	result, err := i.cli(ctx, "image", "tag", source, target)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("tag image %q as %q: %s", source, target, failure(result))
	}
	return nil
}

// Remove deletes the reference ref. A reference that is already absent is
// not an error.
func (i *Images) Remove(ctx context.Context, ref string) error {
	if _, err := i.Inspect(ctx, ref); errors.Is(err, ErrImageNotFound) {
		return nil
	}
	result, err := i.cli(ctx, "image", "delete", ref)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("remove image %q: %s", ref, failure(result))
	}
	return nil
}

// BuildArg is one build-time variable.
type BuildArg struct {
	Name  string
	Value string
}

// BuildOptions describes one image build.
type BuildOptions struct {
	Tag string
	// Dockerfile and ContextDir build from files on disk. DockerfileContent,
	// when set, builds that text in an empty context instead.
	Dockerfile        string
	ContextDir        string
	DockerfileContent *string
	Target            string
	BuildArgs         []BuildArg
	Pull              bool
	NoCache           bool
	// Streams, when set, receives the builder's output as it arrives.
	Streams engine.Streams
}

// Build builds a linux/arm64 image and returns the builder's output.
func (i *Images) Build(ctx context.Context, opts BuildOptions) ([]byte, error) {
	if opts.Tag == "" {
		return nil, errors.New("build image: no tag given")
	}
	dockerfile, contextDir := opts.Dockerfile, opts.ContextDir
	if opts.DockerfileContent != nil {
		dir, err := i.scratchDir("build-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		dockerfile, contextDir = filepath.Join(dir, "Dockerfile"), dir
		if err := os.WriteFile(dockerfile, []byte(*opts.DockerfileContent), 0o600); err != nil {
			return nil, fmt.Errorf("build image %q: %w", opts.Tag, err)
		}
	}
	info, err := os.Stat(dockerfile)
	if err != nil {
		return nil, fmt.Errorf("build image %q: %w", opts.Tag, err)
	}
	if info.Size() > maxDockerfileBytes {
		return nil, fmt.Errorf("build image %q: the Dockerfile is %d bytes and the Apple runtime's builder cannot take more than %d; shorten it, or build with --runtime docker", opts.Tag, info.Size(), maxDockerfileBytes)
	}

	// --quiet is never passed: container 1.0.0 hangs on it.
	args := []string{"build", "--progress", "plain", "--platform", NativePlatform.String(), "--tag", opts.Tag, "--file", dockerfile}
	if opts.Pull {
		args = append(args, "--pull")
	}
	if opts.NoCache {
		args = append(args, "--no-cache")
	}
	if opts.Target != "" {
		args = append(args, "--target", opts.Target)
	}
	for _, arg := range opts.BuildArgs {
		args = append(args, "--build-arg", arg.Name+"="+arg.Value)
	}
	args = append(args, contextDir)

	result, err := i.stream(ctx, opts.Streams, args...)
	output := append(append([]byte{}, result.Stdout...), result.Stderr...)
	if err != nil {
		return output, err
	}
	if result.ExitCode != 0 {
		return output, fmt.Errorf("build image %q: %s", opts.Tag, failure(result))
	}
	return output, nil
}

// ExtractFile returns the content of filePath in ref's linux/arm64 variant
// without running the image. A path the image does not have is
// os.ErrNotExist. Files larger than maxBytes are refused.
func (i *Images) ExtractFile(ctx context.Context, ref, filePath string, maxBytes int64) ([]byte, error) {
	image, err := i.Inspect(ctx, ref)
	if err != nil {
		return nil, err
	}
	tarPath, err := i.save(ctx, ref, image.Digest)
	if err != nil {
		return nil, err
	}
	saved, err := openLayout(tarPath)
	if err != nil {
		return nil, fmt.Errorf("read saved image %q: %w", ref, err)
	}
	defer saved.Close()
	content, err := saved.readFile(NativePlatform, filePath, maxBytes)
	if err != nil {
		return nil, fmt.Errorf("read %s from image %q: %w", filePath, ref, err)
	}
	return content, nil
}

// save writes ref's linux/arm64 variant to a tar once per variant digest.
func (i *Images) save(ctx context.Context, ref, digest string) (string, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if tarPath, ok := i.saved[digest]; ok {
		return tarPath, nil
	}
	if i.scratch == "" {
		dir, err := i.scratchDir("images-*")
		if err != nil {
			return "", err
		}
		i.scratch = dir
		i.saved = map[string]string{}
	}
	tarPath := filepath.Join(i.scratch, strings.NewReplacer(":", "-", "/", "-").Replace(digest)+".tar")
	result, err := i.cli(ctx, "image", "save", "--platform", NativePlatform.String(), "--output", tarPath, ref)
	if err != nil {
		return "", err
	}
	if result.ExitCode != 0 {
		os.Remove(tarPath)
		return "", fmt.Errorf("save image %q: %s", ref, failure(result))
	}
	// ref is mutable: it can be retagged between the inspect that gave
	// digest and this save. The tar is kept only if it holds that manifest.
	if err := holdsManifest(tarPath, digest); err != nil {
		os.Remove(tarPath)
		return "", fmt.Errorf("save image %q: %w", ref, err)
	}
	i.saved[digest] = tarPath
	return tarPath, nil
}

func holdsManifest(tarPath, digest string) error {
	saved, err := openLayout(tarPath)
	if err != nil {
		return err
	}
	defer saved.Close()
	manifest, err := saved.manifestFor(NativePlatform)
	if err != nil {
		return err
	}
	if manifest.digest != digest {
		return fmt.Errorf("the runtime saved %s manifest %s, but the image was inspected as %s; the reference changed while it was being read", NativePlatform, manifest.digest, digest)
	}
	return nil
}

// Close removes the saved images.
func (i *Images) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.scratch == "" {
		return nil
	}
	err := os.RemoveAll(i.scratch)
	i.scratch, i.saved = "", nil
	return err
}

func (i *Images) scratchDir(pattern string) (string, error) {
	cacheDir := i.CacheDir
	if cacheDir == nil {
		cacheDir = os.UserCacheDir
	}
	base, err := cacheDir()
	if err != nil {
		return "", fmt.Errorf("find a cache directory: %w", err)
	}
	root := filepath.Join(base, "clawdapus", "apple")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, pattern)
}
