//go:build spike

package apple

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
)

// TestSpikeAppleImageOps runs the image operations against a real Apple
// container runtime:
//
//	go test -tags spike -run TestSpikeAppleImageOps -v ./internal/engine/apple/
//
// It needs an Apple Silicon Mac with the container service running
// (`container system start`), and network access to pull alpine.
func TestSpikeAppleImageOps(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("needs an Apple Silicon Mac")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	run := engine.ExecRunner{}
	status, err := run.Run(ctx, engine.AppleCLI, "system", "status", "--format", "json")
	if err != nil || !strings.Contains(string(status.Stdout), `"status":"running"`) {
		t.Skipf("the Apple container service is not running: %v %s", err, status.Stdout)
	}

	images := &Images{Run: run}
	defer images.Close()
	const base = "alpine:3.22"
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	built, alias := "claw-spike-image-ops:"+suffix, "claw-spike-image-ops-alias:"+suffix
	defer func() {
		for _, ref := range []string{built, alias} {
			if err := images.Remove(context.Background(), ref); err != nil {
				t.Errorf("cleanup %s: %v", ref, err)
			}
		}
	}()

	if err := images.Pull(ctx, base); err != nil {
		t.Fatalf("pull: %v", err)
	}
	pulled, err := images.Inspect(ctx, base)
	if err != nil {
		t.Fatalf("inspect pulled: %v", err)
	}
	t.Logf("pulled %s id=%s arm64 digest=%s platforms=%v", pulled.Name, pulled.ID, pulled.Digest, pulled.Platforms)

	release, err := images.ExtractFile(ctx, base, "/etc/alpine-release", DefaultMaxExtractBytes)
	if err != nil || !strings.HasPrefix(string(release), "3.22") {
		t.Fatalf("extract from pulled image: %q, %v", release, err)
	}
	t.Logf("extracted /etc/alpine-release from the pulled image: %q", strings.TrimSpace(string(release)))

	// A build with a local COPY, a label, and a file removed in a later layer.
	contextDir := t.TempDir()
	descriptor := fmt.Sprintf(`{"spike":%q}`, suffix)
	for name, content := range map[string]string{
		"describe.json": descriptor,
		"Dockerfile": "FROM " + base + "\n" +
			"LABEL claw.type=\"spike\" claw.describe=\"/app/.claw-describe.json\"\n" +
			"COPY describe.json /app/.claw-describe.json\n" +
			"RUN echo temporary > /app/removed\n" +
			"RUN rm /app/removed\n",
	} {
		if err := os.WriteFile(filepath.Join(contextDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	output, err := images.Build(ctx, BuildOptions{Tag: built, Dockerfile: filepath.Join(contextDir, "Dockerfile"), ContextDir: contextDir, NoCache: true})
	if err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	image, err := images.Inspect(ctx, built)
	if err != nil {
		t.Fatalf("inspect built: %v", err)
	}
	if image.Labels["claw.type"] != "spike" || image.Labels["claw.describe"] != "/app/.claw-describe.json" || len(image.Platforms) != 1 || image.Platforms[0] != NativePlatform {
		t.Fatalf("built image: %+v", image)
	}
	t.Logf("built %s labels=%v platforms=%v", image.Name, image.Labels, image.Platforms)

	got, err := images.ExtractFile(ctx, built, image.Labels["claw.describe"], DefaultMaxExtractBytes)
	if err != nil || string(got) != descriptor {
		t.Fatalf("extract the copied file: %q, %v", got, err)
	}
	t.Logf("extracted the COPY'd descriptor without starting a container: %s", got)
	if _, err := images.ExtractFile(ctx, built, "/app/removed", DefaultMaxExtractBytes); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file removed by a later layer: got %v", err)
	}
	if _, err := images.ExtractFile(ctx, built, "/bin/sh", DefaultMaxExtractBytes); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a symlink must be refused, got %v", err)
	}

	if err := images.Tag(ctx, built, alias); err != nil {
		t.Fatalf("tag: %v", err)
	}
	if exists, err := images.Exists(ctx, alias); err != nil || !exists {
		t.Fatalf("alias exists: %v, %v", exists, err)
	}
	// Tagging keeps the image ID, and the backend reports every reference
	// to it in the short form runner provenance matches against.
	backend := &ImageBackend{Images: images}
	builtInfo, err := backend.ImageInspect(ctx, built)
	if err != nil {
		t.Fatalf("inspect through the backend: %v", err)
	}
	aliasInfo, err := backend.ImageInspect(ctx, alias)
	if err != nil || aliasInfo.ID != builtInfo.ID {
		t.Fatalf("alias ID %q, built ID %q, %v", aliasInfo.ID, builtInfo.ID, err)
	}
	if !slices.Contains(aliasInfo.RepoTags, built) || !slices.Contains(aliasInfo.RepoTags, alias) {
		t.Fatalf("RepoTags %v lack %q or %q", aliasInfo.RepoTags, built, alias)
	}
	t.Logf("references to %s: %v", aliasInfo.ID, aliasInfo.RepoTags)

	if err := images.Remove(ctx, alias); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if exists, err := images.Exists(ctx, alias); err != nil || exists {
		t.Fatalf("alias after remove: %v, %v", exists, err)
	}
	if err := images.Remove(ctx, alias); err != nil {
		t.Fatalf("removing an absent reference: %v", err)
	}

	// No implicit emulation: an image published for amd64 only is refused.
	err = images.Pull(ctx, "amd64/alpine:3.22")
	var noPlatform *NoPlatformError
	if !errors.As(err, &noPlatform) {
		t.Fatalf("pull of an amd64-only image: got %v", err)
	}
	t.Logf("amd64-only image refused: %v", err)

	tooBig := "FROM " + base + "\n" + strings.Repeat("#", maxDockerfileBytes)
	if _, err := images.Build(ctx, BuildOptions{Tag: built, DockerfileContent: &tooBig}); err == nil || !strings.Contains(err.Error(), "cannot take more than") {
		t.Fatalf("oversized Dockerfile: got %v", err)
	}
}
