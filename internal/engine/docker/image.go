package docker

import (
	"archive/tar"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/mostlydev/clawdapus/internal/engine"
)

func (Backend) ImageExists(ctx context.Context, ref string) bool {
	return RunCLI(ctx, engine.Streams{}, "image", "inspect", ref) == nil
}

// BuildBackend keeps build and provenance reads on the Docker CLI's context.
func BuildBackend() Backend {
	return Backend{cliImageInspect: true}
}

func (b Backend) ImageInspect(ctx context.Context, ref string) (engine.ImageInfo, error) {
	if b.cliImageInspect {
		return inspectLocalImage(ctx, ref)
	}
	session, err := openSession()
	if err != nil {
		return engine.ImageInfo{}, fmt.Errorf("create docker client: %w", err)
	}
	defer session.Close()

	info, _, err := session.client.ImageInspectWithRaw(ctx, ref)
	if err != nil {
		return engine.ImageInfo{}, fmt.Errorf("inspect image %q: %w", ref, err)
	}
	return imageInfo(info), nil
}

func imageInfo(info types.ImageInspect) engine.ImageInfo {
	result := engine.ImageInfo{
		ID:          info.ID,
		RepoTags:    info.RepoTags,
		RepoDigests: info.RepoDigests,
		Labels:      map[string]string{},
	}
	if len(info.RepoDigests) > 0 {
		_, result.Digest, _ = strings.Cut(info.RepoDigests[0], "@")
	}
	if info.Os != "" || info.Architecture != "" {
		result.Platforms = []engine.Platform{{OS: info.Os, Architecture: info.Architecture, Variant: info.Variant}}
	}
	if info.Config != nil {
		if info.Config.Labels != nil {
			result.Labels = info.Config.Labels
		}
		result.Environment = info.Config.Env
		result.User = info.Config.User
		result.Volumes = info.Config.Volumes
	}
	return result
}

func inspectLocalImage(ctx context.Context, ref string) (engine.ImageInfo, error) {
	out, err := OutputCLI(ctx, "image", "inspect", ref)
	if err != nil {
		return engine.ImageInfo{}, fmt.Errorf("inspect local image %q: %w", ref, err)
	}
	var items []types.ImageInspect
	if err := json.Unmarshal(out, &items); err != nil {
		return engine.ImageInfo{}, fmt.Errorf("decode local image inspect %q: %w", ref, err)
	}
	if len(items) == 0 {
		return engine.ImageInfo{}, fmt.Errorf("inspect local image %q: no results", ref)
	}
	return imageInfo(items[0]), nil
}

func (b Backend) ImagePull(ctx context.Context, ref string, streams engine.Streams) error {
	return b.run(ctx, streams, "pull", ref)
}

func (Backend) ImageBuild(ctx context.Context, opts engine.ImageBuildOptions) error {
	if opts.DockerfileContent == nil {
		return imageBuild(ctx, opts, false)
	}
	dir, err := os.MkdirTemp("", "claw-base-*")
	if err != nil {
		return fmt.Errorf("create temp dir for base image build: %w", err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(*opts.DockerfileContent), 0o644); err != nil {
		return fmt.Errorf("write base image Dockerfile: %w", err)
	}
	opts.ContextDir = dir
	if err := imageBuild(ctx, opts, false); err != nil {
		return fmt.Errorf("build base image %s: %w", opts.Tag, err)
	}
	return nil
}

// BuildTaggedImage preserves the existing argument order for pod service builds.
func BuildTaggedImage(ctx context.Context, opts engine.ImageBuildOptions) error {
	return imageBuild(ctx, opts, true)
}

func imageBuild(ctx context.Context, opts engine.ImageBuildOptions, tagFirst bool) error {
	args := []string{"build"}
	if opts.Pull {
		args = append(args, "--pull")
	}
	if opts.NoCache {
		args = append(args, "--no-cache")
	}
	if !tagFirst && opts.Dockerfile != "" {
		args = append(args, "-f", opts.Dockerfile)
	}
	if opts.Tag != "" || tagFirst {
		args = append(args, "-t", opts.Tag)
	}
	if tagFirst {
		args = append(args, "-f", opts.Dockerfile)
	}
	if opts.Target != "" {
		args = append(args, "--target", opts.Target)
	}
	for _, arg := range opts.BuildArgs {
		value := arg.Name
		if !arg.Inherit {
			value += "=" + arg.Value
		}
		args = append(args, "--build-arg", value)
	}
	return RunCLI(ctx, opts.Streams, append(args, opts.ContextDir)...)
}

func (Backend) ImageTag(ctx context.Context, source, target string, streams engine.Streams) error {
	return RunCLI(ctx, streams, "tag", source, target)
}

func (Backend) ImageRemove(ctx context.Context, ref string) error {
	return RunCLI(ctx, engine.Streams{}, "image", "rm", ref)
}

func (Backend) ExtractFileFromImage(ctx context.Context, ref, path string) ([]byte, error) {
	return extractFile(ctx, ref, path, true)
}

// ExtractServiceSkill retains the original skill diagnostics. Descriptor
// discovery, in contrast, distinguishes a missing file via os.ErrNotExist.
func ExtractServiceSkill(ctx context.Context, ref, path string) ([]byte, error) {
	return extractFile(ctx, ref, path, false)
}

func extractFile(ctx context.Context, ref, path string, classifyMissing bool) ([]byte, error) {
	session, err := openSession()
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}
	defer session.Close()

	cli := session.client
	resp, err := cli.ContainerCreate(ctx, &container.Config{Image: ref}, nil, nil, nil, "")
	if err != nil {
		return nil, fmt.Errorf("create temp container from %q: %w", ref, err)
	}
	defer cli.ContainerRemove(context.WithoutCancel(ctx), resp.ID, container.RemoveOptions{})

	reader, _, err := cli.CopyFromContainer(ctx, resp.ID, path)
	if err != nil {
		text := strings.ToLower(err.Error())
		if classifyMissing && (strings.Contains(text, "no such file or directory") || strings.Contains(text, "could not find the file")) {
			return nil, fmt.Errorf("%w: copy %q from %q", os.ErrNotExist, path, ref)
		}
		return nil, fmt.Errorf("copy %q from %q: %w", path, ref, err)
	}
	defer reader.Close()

	tr := tar.NewReader(reader)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			if classifyMissing {
				return nil, fmt.Errorf("%w: file %q not found in tar stream from %q", os.ErrNotExist, path, ref)
			}
			return nil, fmt.Errorf("file %q not found in tar stream from %q", path, ref)
		}
		if err != nil {
			return nil, fmt.Errorf("read tar from %q: %w", ref, err)
		}
		if header.Typeflag == tar.TypeReg {
			data, err := io.ReadAll(tr)
			if err != nil {
				return nil, fmt.Errorf("read file %q from %q: %w", path, ref, err)
			}
			return data, nil
		}
	}
}
