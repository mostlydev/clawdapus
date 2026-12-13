package apple

import (
	"context"
	"os"

	"github.com/mostlydev/clawdapus/internal/engine"
)

// ImageBackend is the Apple runtime's engine.ImageBackend. It holds saved
// images for file extraction until Close.
type ImageBackend struct {
	Images *Images
	// LookupEnv resolves a build argument that takes its value from the
	// environment. It defaults to os.LookupEnv.
	LookupEnv func(string) (string, bool)
}

var _ engine.ImageBackend = (*ImageBackend)(nil)

// NewImageBackend returns a backend that calls the installed `container` CLI.
func NewImageBackend() *ImageBackend {
	return &ImageBackend{Images: &Images{Run: engine.ExecRunner{}}}
}

// Close removes the images saved for file extraction.
func (b *ImageBackend) Close() error { return b.Images.Close() }

func (b *ImageBackend) ImageExists(ctx context.Context, ref string) bool {
	ok, err := b.Images.Exists(ctx, ref)
	return ok && err == nil
}

// ImageInspect reports the image index digest as the ID: every reference to
// one image shares it, a rebuild changes it, and tagging keeps it. Digest is
// the linux/arm64 manifest. RepoTags are all the references to that ID.
func (b *ImageBackend) ImageInspect(ctx context.Context, ref string) (engine.ImageInfo, error) {
	image, err := b.Images.Inspect(ctx, ref)
	if err != nil {
		return engine.ImageInfo{}, err
	}
	refs, err := b.Images.References(ctx, image.ID)
	if err != nil {
		return engine.ImageInfo{}, err
	}
	info := engine.ImageInfo{
		ID:          image.ID,
		Digest:      image.Digest,
		RepoTags:    refs,
		Labels:      image.Labels,
		Environment: image.Environment,
		User:        image.User,
		Volumes:     image.Volumes,
	}
	if info.Labels == nil {
		info.Labels = map[string]string{}
	}
	for _, platform := range image.Platforms {
		info.Platforms = append(info.Platforms, engine.Platform{OS: platform.OS, Architecture: platform.Architecture})
	}
	return info, nil
}

func (b *ImageBackend) ImagePull(ctx context.Context, ref string, streams engine.Streams) error {
	return b.Images.PullTo(ctx, ref, streams)
}

func (b *ImageBackend) ImageBuild(ctx context.Context, opts engine.ImageBuildOptions) error {
	build := BuildOptions{
		Tag:               opts.Tag,
		Dockerfile:        opts.Dockerfile,
		ContextDir:        opts.ContextDir,
		DockerfileContent: opts.DockerfileContent,
		Target:            opts.Target,
		Pull:              opts.Pull,
		NoCache:           opts.NoCache,
		Streams:           opts.Streams,
	}
	lookup := b.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	for _, arg := range opts.BuildArgs {
		value := arg.Value
		if arg.Inherit {
			// As with Docker, a variable that is not set leaves the
			// argument to the Dockerfile's default.
			inherited, ok := lookup(arg.Name)
			if !ok {
				continue
			}
			value = inherited
		}
		build.BuildArgs = append(build.BuildArgs, BuildArg{Name: arg.Name, Value: value})
	}
	_, err := b.Images.Build(ctx, build)
	return err
}

func (b *ImageBackend) ImageTag(ctx context.Context, source, target string, _ engine.Streams) error {
	return b.Images.Tag(ctx, source, target)
}

func (b *ImageBackend) ImageRemove(ctx context.Context, ref string) error {
	return b.Images.Remove(ctx, ref)
}

func (b *ImageBackend) ExtractFileFromImage(ctx context.Context, ref, path string) ([]byte, error) {
	return b.Images.ExtractFile(ctx, ref, path, DefaultMaxExtractBytes)
}
