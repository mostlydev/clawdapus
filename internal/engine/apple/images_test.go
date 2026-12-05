package apple

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mostlydev/clawdapus/internal/engine"
)

// fakeCLI answers `container` calls and records them.
type fakeCLI struct {
	t       *testing.T
	calls   []string
	respond func(args []string) (engine.Result, error)
}

func (f *fakeCLI) Run(_ context.Context, name string, args ...string) (engine.Result, error) {
	if name != engine.AppleCLI {
		f.t.Fatalf("ran %q, want the container CLI", name)
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	return f.respond(args)
}

func recorded(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "container-1.0.0", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func failed(stderr string) engine.Result {
	return engine.Result{Stderr: []byte(stderr + "\n"), ExitCode: 1}
}

func newImages(t *testing.T, respond func(args []string) (engine.Result, error)) (*Images, *fakeCLI) {
	cli := &fakeCLI{t: t, respond: respond}
	cache := t.TempDir()
	images := &Images{Run: cli, CacheDir: func() (string, error) { return cache, nil }}
	t.Cleanup(func() { images.Close() })
	return images, cli
}

func inspectReturning(t *testing.T, fixture string) func([]string) (engine.Result, error) {
	return func(args []string) (engine.Result, error) {
		if args[0] == "image" && args[1] == "inspect" {
			return engine.Result{Stdout: recorded(t, fixture)}, nil
		}
		t.Fatalf("unexpected call: %v", args)
		return engine.Result{}, nil
	}
}

func TestInspectReadsTheArm64Variant(t *testing.T) {
	images, _ := newImages(t, inspectReturning(t, "image-inspect-built.json"))
	image, err := images.Inspect(context.Background(), "claw-s3-probe:built")
	if err != nil {
		t.Fatal(err)
	}
	if image.Name != "claw-s3-probe:built" ||
		image.ID != "sha256:be09d2716fe9764a33003275e13dab6f7fa8d756e827d52a5bbb504af4a52130" ||
		!strings.HasPrefix(image.Digest, "sha256:091b8abbba81") ||
		image.Labels["claw.type"] != "probe" || image.Labels["claw.describe"] != "/app/.claw-describe.json" ||
		len(image.Environment) != 1 || !strings.HasPrefix(image.Environment[0], "PATH=") ||
		len(image.Platforms) != 1 || image.Platforms[0] != NativePlatform {
		t.Fatalf("got %+v", image)
	}

	// A pulled image names its platform with a variant (arm64/v8); it is
	// still the native platform.
	images, _ = newImages(t, inspectReturning(t, "image-inspect-pulled.json"))
	image, err = images.Inspect(context.Background(), "alpine:3.22")
	if err != nil || image.Name != "docker.io/library/alpine:3.22" || image.Labels != nil {
		t.Fatalf("got %+v, %v", image, err)
	}
}

// No implicit emulation: an image the runtime holds only for another
// architecture is refused, and the error says what it does have.
func TestInspectRefusesAnImageWithoutArm64(t *testing.T) {
	images, _ := newImages(t, inspectReturning(t, "image-inspect-amd64-only.json"))
	_, err := images.Inspect(context.Background(), "amd64/alpine:3.22")
	var noPlatform *NoPlatformError
	if !errors.As(err, &noPlatform) {
		t.Fatalf("got %v", err)
	}
	if got := err.Error(); !strings.Contains(got, "no linux/arm64 variant (it has linux/amd64)") {
		t.Fatalf("got %q; the attestation pseudo-platform must not be listed", got)
	}
	if exists, err := images.Exists(context.Background(), "amd64/alpine:3.22"); exists || err != nil {
		t.Fatalf("Exists: got %v, %v", exists, err)
	}
}

func TestInspectMissingImage(t *testing.T) {
	images, _ := newImages(t, func([]string) (engine.Result, error) {
		return failed("Error: image not found: no-such-image:zz"), nil
	})
	if _, err := images.Inspect(context.Background(), "no-such-image:zz"); !errors.Is(err, ErrImageNotFound) {
		t.Fatalf("got %v", err)
	}
	if exists, err := images.Exists(context.Background(), "no-such-image:zz"); exists || err != nil {
		t.Fatalf("Exists: got %v, %v", exists, err)
	}
}

// A runtime failure is not "the image is absent": the caller must not go on
// to pull or build over a broken runtime.
func TestExistsReportsRuntimeFailure(t *testing.T) {
	images, _ := newImages(t, func([]string) (engine.Result, error) {
		return failed("Error: XPC connection error: Connection invalid"), nil
	})
	if _, err := images.Exists(context.Background(), "alpine:3.22"); err == nil || !strings.Contains(err.Error(), "XPC connection error") {
		t.Fatalf("got %v", err)
	}
}

func TestPullAsksForArm64Only(t *testing.T) {
	images, cli := newImages(t, func([]string) (engine.Result, error) { return engine.Result{}, nil })
	if err := images.Pull(context.Background(), "alpine:3.22"); err != nil {
		t.Fatal(err)
	}
	if want := "image pull --progress none --platform linux/arm64 alpine:3.22"; cli.calls[0] != want {
		t.Fatalf("ran %q, want %q", cli.calls[0], want)
	}

	// Recorded from pulling an amd64-only image for linux/arm64.
	images, cli = newImages(t, func([]string) (engine.Result, error) {
		return failed(`Error: unsupported platform Platform(osVersion: nil, osFeatures: nil, variant: Optional("v8"), _rawOS: "linux", _rawArch: "arm64")`), nil
	})
	err := images.Pull(context.Background(), "amd64/alpine:3.22")
	var noPlatform *NoPlatformError
	if !errors.As(err, &noPlatform) || len(cli.calls) != 1 {
		t.Fatalf("got %v after %v; want a refusal and no second pull", err, cli.calls)
	}

	images, _ = newImages(t, func([]string) (engine.Result, error) {
		return failed("Error: HTTP request to https://ghcr.io/v2/x/manifests/v0 failed with response: 401 Unauthorized."), nil
	})
	if err := images.Pull(context.Background(), "ghcr.io/x:v0"); err == nil || !strings.Contains(err.Error(), "401 Unauthorized") || errors.As(err, &noPlatform) {
		t.Fatalf("got %v", err)
	}
}

func TestTagAndRemove(t *testing.T) {
	images, cli := newImages(t, func(args []string) (engine.Result, error) {
		if args[1] == "inspect" {
			return engine.Result{Stdout: recorded(t, "image-inspect-pulled.json")}, nil
		}
		return engine.Result{}, nil
	})
	if err := images.Tag(context.Background(), "alpine:3.22", "claw-s3-probe:one"); err != nil {
		t.Fatal(err)
	}
	if err := images.Remove(context.Background(), "claw-s3-probe:one"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cli.calls, " | "); got != "image tag alpine:3.22 claw-s3-probe:one | image inspect claw-s3-probe:one | image delete claw-s3-probe:one" {
		t.Fatalf("ran %s", got)
	}

	// Removing a reference that is already gone succeeds without a delete,
	// which the runtime would report as a failure.
	images, cli = newImages(t, func([]string) (engine.Result, error) {
		return failed("Error: image not found: claw-s3-probe:one"), nil
	})
	if err := images.Remove(context.Background(), "claw-s3-probe:one"); err != nil || len(cli.calls) != 1 {
		t.Fatalf("got %v after %v", err, cli.calls)
	}

	images, _ = newImages(t, func([]string) (engine.Result, error) {
		return failed("Error: image with reference no-such:zz"), nil
	})
	if err := images.Tag(context.Background(), "no-such:zz", "x:y"); err == nil || !strings.Contains(err.Error(), "no-such:zz") {
		t.Fatalf("got %v", err)
	}
}

func TestBuildArguments(t *testing.T) {
	dir := t.TempDir()
	dockerfile := filepath.Join(dir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM alpine:3.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	images, cli := newImages(t, func([]string) (engine.Result, error) {
		return engine.Result{Stdout: []byte("#1 DONE\n"), Stderr: []byte("claw:built\n")}, nil
	})
	output, err := images.Build(context.Background(), BuildOptions{
		Tag: "claw:built", Dockerfile: dockerfile, ContextDir: dir, Pull: true, NoCache: true, Target: "final",
		BuildArgs: []BuildArg{{Name: "A", Value: "1"}, {Name: "B", Value: ""}},
	})
	if err != nil || string(output) != "#1 DONE\nclaw:built\n" {
		t.Fatalf("got %q, %v", output, err)
	}
	want := "build --progress plain --platform linux/arm64 --tag claw:built --file " + dockerfile +
		" --pull --no-cache --target final --build-arg A=1 --build-arg B= " + dir
	if cli.calls[0] != want {
		t.Fatalf("ran  %q\nwant %q", cli.calls[0], want)
	}
	// container 1.0.0 hangs on a quiet build.
	if strings.Contains(cli.calls[0], "--quiet") || strings.Contains(cli.calls[0], " -q") {
		t.Fatalf("ran a quiet build: %q", cli.calls[0])
	}
}

func TestBuildFromContentUsesAScratchContextUnderTheCacheDir(t *testing.T) {
	var cache, seenDockerfile, seenContext, seenContent string
	images, _ := newImages(t, func(args []string) (engine.Result, error) {
		for n, arg := range args {
			if arg == "--file" {
				seenDockerfile = args[n+1]
			}
		}
		seenContext = args[len(args)-1]
		data, _ := os.ReadFile(seenDockerfile)
		seenContent = string(data)
		return engine.Result{}, nil
	})
	cache, _ = images.CacheDir()
	content := "FROM alpine:3.22\nLABEL claw.type=probe\n"
	if _, err := images.Build(context.Background(), BuildOptions{Tag: "claw:built", DockerfileContent: &content}); err != nil {
		t.Fatal(err)
	}
	if seenContent != content || filepath.Dir(seenDockerfile) != seenContext || !strings.HasPrefix(seenContext, filepath.Join(cache, "clawdapus", "apple")) {
		t.Fatalf("built %q in %q with content %q", seenDockerfile, seenContext, seenContent)
	}
	if _, err := os.Stat(seenContext); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch context left behind: %v", err)
	}
}

// Past this size the runtime's builder fails with "Stream unexpectedly
// closed", which says nothing about the cause; refuse first and say why.
func TestBuildRefusesAnOversizedDockerfile(t *testing.T) {
	images, cli := newImages(t, func([]string) (engine.Result, error) { return engine.Result{}, nil })
	fits := "FROM alpine:3.22\n" + strings.Repeat("#", maxDockerfileBytes-len("FROM alpine:3.22\n"))
	if _, err := images.Build(context.Background(), BuildOptions{Tag: "claw:built", DockerfileContent: &fits}); err != nil {
		t.Fatalf("%d bytes: %v", len(fits), err)
	}
	tooBig := fits + "#"
	_, err := images.Build(context.Background(), BuildOptions{Tag: "claw:built", DockerfileContent: &tooBig})
	if err == nil || !strings.Contains(err.Error(), "16001 bytes") || !strings.Contains(err.Error(), "--runtime docker") {
		t.Fatalf("got %v", err)
	}
	if len(cli.calls) != 1 {
		t.Fatalf("the oversized build reached the runtime: %v", cli.calls)
	}
}

func TestBuildFailureKeepsTheBuilderOutput(t *testing.T) {
	content := "FROM alpine:3.22\nRUN false\n"
	images, _ := newImages(t, func([]string) (engine.Result, error) {
		return engine.Result{Stdout: []byte("#5 ERROR: exit code 1\n"), Stderr: []byte("Error: unknown: \"failed to solve\"\n"), ExitCode: 1}, nil
	})
	output, err := images.Build(context.Background(), BuildOptions{Tag: "claw:built", DockerfileContent: &content})
	if err == nil || !strings.Contains(err.Error(), "failed to solve") || !strings.Contains(string(output), "#5 ERROR") {
		t.Fatalf("got %q, %v", output, err)
	}
}

// Reading two files from one image saves it once; Close removes the copy.
func TestExtractFileSavesAnImageOncePerVariant(t *testing.T) {
	b := newImageBuilder(t)
	manifest := b.manifest(NativePlatform, false, b.layer(true, file("app/.claw-describe.json", `{"feeds":[]}`), file("app/skill.md", "skill")))
	source := b.save(manifest)
	var savedTo string
	images, cli := newImages(t, func(args []string) (engine.Result, error) {
		switch args[1] {
		case "inspect":
			return engine.Result{Stdout: inspectedAs(t, manifest.Digest)}, nil
		case "save":
			for n, arg := range args {
				if arg == "--output" {
					savedTo = args[n+1]
				}
			}
			data, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			return engine.Result{}, os.WriteFile(savedTo, data, 0o600)
		}
		t.Fatalf("unexpected call: %v", args)
		return engine.Result{}, nil
	})

	for path, want := range map[string]string{"/app/.claw-describe.json": `{"feeds":[]}`, "/app/skill.md": "skill"} {
		got, err := images.ExtractFile(context.Background(), "claw-s3-probe:built", path, DefaultMaxExtractBytes)
		if err != nil || string(got) != want {
			t.Fatalf("%s: got %q, %v", path, got, err)
		}
	}
	if _, err := images.ExtractFile(context.Background(), "claw-s3-probe:built", "/app/none", DefaultMaxExtractBytes); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: got %v", err)
	}
	saves := 0
	for _, call := range cli.calls {
		if strings.HasPrefix(call, "image save --platform linux/arm64 --output ") {
			saves++
		}
	}
	if saves != 1 {
		t.Fatalf("saved the image %d times: %v", saves, cli.calls)
	}
	if err := images.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(savedTo); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("saved image left behind: %v", err)
	}
}

// builtManifestDigest is the arm64 manifest in image-inspect-built.json.
const builtManifestDigest = "sha256:091b8abbba8179dbfe1197a14d999f42be7b9984bf46bfffd45f2857d4cca484"

// inspectedAs is the recorded inspect output with its arm64 manifest digest
// replaced, so it describes a synthetic saved image.
func inspectedAs(t *testing.T, digest string) []byte {
	t.Helper()
	data := recorded(t, "image-inspect-built.json")
	if !bytes.Contains(data, []byte(builtManifestDigest)) {
		t.Fatal("the recorded inspect output no longer holds the expected manifest digest")
	}
	return bytes.ReplaceAll(data, []byte(builtManifestDigest), []byte(digest))
}

// A reference can be retagged between the inspect and the save. The saved
// tar must then be refused, not cached under the digest that was inspected.
func TestExtractFileRefusesASaveOfADifferentManifest(t *testing.T) {
	b := newImageBuilder(t)
	source := b.save(b.manifest(NativePlatform, false, b.layer(true, file("app/.claw-describe.json", `{"other":true}`))))
	var savedTo []string
	images, _ := newImages(t, func(args []string) (engine.Result, error) {
		switch args[1] {
		case "inspect":
			return engine.Result{Stdout: recorded(t, "image-inspect-built.json")}, nil
		case "save":
			for n, arg := range args {
				if arg == "--output" {
					savedTo = append(savedTo, args[n+1])
				}
			}
			data, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			return engine.Result{}, os.WriteFile(savedTo[len(savedTo)-1], data, 0o600)
		}
		t.Fatalf("unexpected call: %v", args)
		return engine.Result{}, nil
	})

	for attempt := 1; attempt <= 2; attempt++ {
		got, err := images.ExtractFile(context.Background(), "claw-s3-probe:built", "/app/.claw-describe.json", DefaultMaxExtractBytes)
		if err == nil || !strings.Contains(err.Error(), "the reference changed while it was being read") || !strings.Contains(err.Error(), builtManifestDigest) {
			t.Fatalf("attempt %d: got %q, %v", attempt, got, err)
		}
		if errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a moved reference must not read as a missing file: %v", err)
		}
	}
	if len(savedTo) != 2 {
		t.Fatalf("the refused tar was cached: %d saves", len(savedTo))
	}
	if _, err := os.Stat(savedTo[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the refused tar was left behind: %v", err)
	}
}

func TestExtractFileRefusesAnImageWithoutArm64BeforeSaving(t *testing.T) {
	images, cli := newImages(t, inspectReturning(t, "image-inspect-amd64-only.json"))
	_, err := images.ExtractFile(context.Background(), "amd64/alpine:3.22", "/etc/os-release", DefaultMaxExtractBytes)
	var noPlatform *NoPlatformError
	if !errors.As(err, &noPlatform) || len(cli.calls) != 1 {
		t.Fatalf("got %v after %v", err, cli.calls)
	}
}
