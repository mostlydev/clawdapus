package apple

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mostlydev/clawdapus/internal/engine"
)

// streamingCLI is a fakeCLI that can also stream.
type streamingCLI struct {
	*fakeCLI
	streamed []string
}

func (s *streamingCLI) RunStreams(ctx context.Context, streams engine.Streams, name string, args ...string) (engine.Result, error) {
	s.streamed = append(s.streamed, strings.Join(args, " "))
	result, err := s.fakeCLI.Run(ctx, name, args...)
	if streams.Stdout != nil {
		streams.Stdout.Write(result.Stdout)
	}
	if streams.Stderr != nil {
		streams.Stderr.Write(result.Stderr)
	}
	return result, err
}

func TestFamiliarName(t *testing.T) {
	for name, want := range map[string]string{
		"docker.io/library/openclaw:v1": "openclaw:v1",
		"docker.io/amd64/alpine:3.22":   "amd64/alpine:3.22",
		"ghcr.io/mostlydev/cllama:v1":   "ghcr.io/mostlydev/cllama:v1",
		"openclaw:latest":               "openclaw:latest",
	} {
		if got := FamiliarName(name); got != want {
			t.Errorf("FamiliarName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestImageInspectListsEveryReferenceToTheImage(t *testing.T) {
	images, _ := newImages(t, func(args []string) (engine.Result, error) {
		switch args[1] {
		case "inspect":
			return engine.Result{Stdout: recorded(t, "image-inspect-pulled.json")}, nil
		case "list":
			return engine.Result{Stdout: recorded(t, "image-list.json")}, nil
		}
		t.Fatalf("unexpected call: %v", args)
		return engine.Result{}, nil
	})
	backend := &ImageBackend{Images: images}
	info, err := backend.ImageInspect(context.Background(), "claw-s3b-probe:latest")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"alpine:3.22", "claw-s3b-probe:latest", "claw-s3b-probe:v1.2.3"}
	if !reflect.DeepEqual(info.RepoTags, want) {
		t.Fatalf("RepoTags = %v, want %v", info.RepoTags, want)
	}
	if !strings.HasPrefix(info.ID, "sha256:49340b346798") || !strings.HasPrefix(info.Digest, "sha256:") || info.Digest == info.ID {
		t.Fatalf("ID %q, Digest %q", info.ID, info.Digest)
	}
	if info.Labels == nil {
		t.Fatal("Labels must be a map callers can read")
	}
	if len(info.Platforms) == 0 || info.Platforms[0].Architecture != "arm64" {
		t.Fatalf("Platforms = %+v", info.Platforms)
	}
}

func TestImageInspectReadsVariantConfigUser(t *testing.T) {
	const inspectJSON = `[{
		"id": "sha256:1111",
		"configuration": {"name": "openclaw-nonroot:latest"},
		"variants": [{
			"digest": "sha256:2222",
			"platform": {"os": "linux", "architecture": "arm64"},
			"config": {
				"config": {
					"User": "1000:1000",
					"Labels": {"claw.type": "openclaw"}
				}
			}
		}]
	}]`
	images, _ := newImages(t, func(args []string) (engine.Result, error) {
		switch args[1] {
		case "inspect":
			return engine.Result{Stdout: []byte(inspectJSON)}, nil
		case "list":
			return engine.Result{Stdout: []byte("[]")}, nil
		}
		t.Fatalf("unexpected call: %v", args)
		return engine.Result{}, nil
	})
	backend := &ImageBackend{Images: images}
	info, err := backend.ImageInspect(context.Background(), "openclaw-nonroot:latest")
	if err != nil {
		t.Fatal(err)
	}
	if info.User != "1000:1000" {
		t.Fatalf("User = %q, want %q", info.User, "1000:1000")
	}
}

func TestImageInspectAndExistsKeepTheMissingImageDistinct(t *testing.T) {
	images, _ := newImages(t, func([]string) (engine.Result, error) {
		return failed("Error: image not found: nope:latest"), nil
	})
	backend := &ImageBackend{Images: images}
	if _, err := backend.ImageInspect(context.Background(), "nope:latest"); !errors.Is(err, ErrImageNotFound) {
		t.Fatalf("got %v, want ErrImageNotFound", err)
	}
	if backend.ImageExists(context.Background(), "nope:latest") {
		t.Fatal("a missing image exists")
	}
}

func TestImagePullStreamsProgressWhenWatched(t *testing.T) {
	cli := &streamingCLI{fakeCLI: &fakeCLI{t: t, respond: func([]string) (engine.Result, error) {
		return engine.Result{Stdout: []byte("[1/2] Fetching image\n")}, nil
	}}}
	backend := &ImageBackend{Images: &Images{Run: cli}}
	var out bytes.Buffer
	if err := backend.ImagePull(context.Background(), "alpine:3.22", engine.Streams{Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	if want := "image pull --progress plain --platform linux/arm64 alpine:3.22"; len(cli.streamed) != 1 || cli.streamed[0] != want {
		t.Fatalf("streamed %v, want %q", cli.streamed, want)
	}
	if out.String() != "[1/2] Fetching image\n" {
		t.Fatalf("progress = %q", out.String())
	}

	// Nobody watching: no streaming and no progress output asked for.
	if err := backend.ImagePull(context.Background(), "alpine:3.22", engine.Streams{}); err != nil {
		t.Fatal(err)
	}
	if len(cli.streamed) != 1 || cli.calls[1] != "image pull --progress none --platform linux/arm64 alpine:3.22" {
		t.Fatalf("calls %v, streamed %v", cli.calls, cli.streamed)
	}
}

func TestImagePullOfAnImageWithoutArm64WhileStreaming(t *testing.T) {
	cli := &streamingCLI{fakeCLI: &fakeCLI{t: t, respond: func([]string) (engine.Result, error) {
		return failed(`Error: unsupported platform Platform(arch: "arm64", os: "linux")`), nil
	}}}
	backend := &ImageBackend{Images: &Images{Run: cli}}
	err := backend.ImagePull(context.Background(), "amd64/alpine:3.22", engine.Streams{Stderr: &bytes.Buffer{}})
	var noPlatform *NoPlatformError
	if !errors.As(err, &noPlatform) {
		t.Fatalf("got %v, want a NoPlatformError", err)
	}
}

func TestImageBuildResolvesInheritedArguments(t *testing.T) {
	dir := t.TempDir()
	dockerfile := filepath.Join(dir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cli := &streamingCLI{fakeCLI: &fakeCLI{t: t, respond: func([]string) (engine.Result, error) {
		return engine.Result{Stdout: []byte("#1 DONE\n")}, nil
	}}}
	backend := &ImageBackend{
		Images: &Images{Run: cli},
		LookupEnv: func(name string) (string, bool) {
			if name == "FROM_ENV" {
				return "inherited", true
			}
			return "", false
		},
	}
	var out bytes.Buffer
	err := backend.ImageBuild(context.Background(), engine.ImageBuildOptions{
		Tag: "app:dev", Dockerfile: dockerfile, ContextDir: dir, Target: "runtime",
		BuildArgs: []engine.BuildArg{
			{Name: "FIXED", Value: "1"},
			{Name: "FROM_ENV", Inherit: true},
			{Name: "UNSET", Inherit: true},
		},
		Streams: engine.Streams{Stdout: &out},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "build --progress plain --platform linux/arm64 --tag app:dev --file " + dockerfile +
		" --target runtime --build-arg FIXED=1 --build-arg FROM_ENV=inherited " + dir
	if len(cli.streamed) != 1 || cli.streamed[0] != want {
		t.Fatalf("streamed\n %v\nwant\n %q", cli.streamed, want)
	}
	if out.String() != "#1 DONE\n" {
		t.Fatalf("builder output = %q", out.String())
	}
}

func TestExtractFileFromImageKeepsMissingFilesDistinct(t *testing.T) {
	images, _ := newImages(t, func(args []string) (engine.Result, error) {
		return failed("Error: image not found: nope:latest"), nil
	})
	backend := &ImageBackend{Images: images}
	_, err := backend.ExtractFileFromImage(context.Background(), "nope:latest", "/app/x")
	if !errors.Is(err, ErrImageNotFound) || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing image must not read as a missing file: %v", err)
	}
}
