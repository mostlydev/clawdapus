//go:build spike && darwin && arm64

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/engine/apple"
	"github.com/spf13/cobra"
)

func TestSpikeAppleClawPodLifecycle(t *testing.T) {
	if err := engine.FirstFailure(engine.Apple, applePreflight(context.Background())); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(cache, "claw-apple-cli-spike-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	// Use scratch names and the selected native image store. Keep the
	// released image if it was already present before this test.
	images := apple.NewImageBackend()
	t.Cleanup(func() { _ = images.Close() })
	proxyImage := resolveProxyImageRef("passthrough")
	if !images.ImageExists(ctx, proxyImage) {
		if err := images.ImagePull(ctx, proxyImage, engine.Streams{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			if err := images.ImageRemove(cleanup, proxyImage); err != nil {
				t.Error(err)
			}
		})
	}
	testImage := fmt.Sprintf("claw-apple-cli-spike:%d", time.Now().UnixNano())
	file := `FROM alpine:3.22
LABEL claw.type=picoclaw claw.model.primary=openai/fixture
RUN adduser -D picoclaw && printf '#!/bin/sh\nfor arg; do url=$arg; done\nexec wget -qO- "$url"\n' > /usr/local/bin/curl && chmod 0755 /usr/local/bin/curl
CMD ["sh", "-ec", "while true; do printf 'HTTP/1.0 200 OK\\r\\nContent-Length: 16\\r\\n\\r\\n{\"status\":\"ok\"}\\n' | nc -l -p 18790; done"]
`
	if err := images.ImageBuild(ctx, engine.ImageBuildOptions{Tag: testImage, DockerfileContent: &file}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := images.ImageRemove(cleanup, testImage); err != nil {
			t.Error(err)
		}
	})

	podPath := filepath.Join(dir, "claw-pod.yml")
	contents := fmt.Sprintf(`
x-claw:
  pod: apple-cli-spike
services:
  runner:
    image: %s
    healthcheck:
      test: [CMD, wget, -qO-, "http://127.0.0.1:18790/health"]
      retries: 3
      interval: 100ms
    environment:
      TELEGRAM_BOT_TOKEN: synthetic-fixture-token-no-external-use
    x-claw:
      agent: AGENTS.md
      cllama: [passthrough]
      handles:
        telegram:
          id: "100000"
`, testImage)
	if err := os.WriteFile(podPath, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("Apple CLI spike contract\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	prevRuntime, prevFile, prevDetach, prevFix := runtimeFlag, composePodFile, composeUpDetach, composeUpFix
	t.Cleanup(func() {
		runtimeFlag, composePodFile, composeUpDetach, composeUpFix = prevRuntime, prevFile, prevDetach, prevFix
	})
	runtimeFlag, composePodFile, composeUpDetach, composeUpFix = "apple", podPath, true, false
	t.Setenv("CLAWDASH_ENABLED", "true")
	t.Setenv("CLAW_DASHBOARD_BIND", "")
	t.Setenv("CLLAMA_UI_PORT", "")
	for _, key := range []string{"CLAW_DASHBOARD_BIND", "CLLAMA_UI_PORT"} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	ref := engine.PodRef{ArtifactPath: filepath.Join(dir, apple.PodArtifactName)}
	rt := apple.PodRuntime{}
	t.Cleanup(func() {
		if state, err := engine.LoadState(dir); err == nil && state != nil {
			cleanup, stop := context.WithTimeout(context.Background(), 40*time.Second)
			defer stop()
			if err := rt.DownPod(cleanup, ref, engine.Streams{}); err != nil {
				t.Error(err)
			}
		}
	})
	if err := runComposeUp(podPath); err != nil {
		t.Fatal(err)
	}
	rows, err := rt.Status(ctx, ref)
	if err != nil || len(rows) != 2 {
		t.Fatalf("expected runner and real cllama: %v, %v", rows, err)
	}
	runner, err := rt.ListPodContainers(ctx, ref, engine.ContainerListOptions{Services: []string{"runner"}})
	if err != nil || len(runner) != 1 {
		t.Fatalf("runner missing: %v %v", runner, err)
	}
	out, _, code, err := rt.Exec(ctx, runner[0], []string{"wget", "-qO-", "http://cllama:8080/health"})
	if err != nil || code != 0 || !strings.Contains(out, "ok") {
		t.Fatalf("proxy health from the runner: %d %v %q", code, err, out)
	}
	artifact, err := os.ReadFile(ref.ArtifactPath)
	if err != nil || bytes.Contains(artifact, []byte("synthetic-fixture-token")) {
		t.Fatalf("invalid Apple artifact: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "compose.generated.yml")); !os.IsNotExist(err) {
		t.Fatal("Apple emitted a Docker Compose artifact")
	}
	for _, cmd := range []*cobra.Command{composePsCmd, composeHealthCmd, composeLogsCmd, composePassthroughCmd, composeDownCmd} {
		previous := cmd.Context()
		cmd.SetContext(ctx)
		t.Cleanup(func() { cmd.SetContext(previous) })
	}
	if err := composePsCmd.RunE(composePsCmd, nil); err != nil {
		t.Fatal(err)
	}
	if err := composeHealthCmd.RunE(composeHealthCmd, nil); err != nil {
		t.Fatal(err)
	}
	if err := composeLogsCmd.RunE(composeLogsCmd, []string{"cllama"}); err != nil {
		t.Fatal(err)
	}
	if err := composePassthroughCmd.RunE(composePassthroughCmd, []string{"ps"}); err == nil || !strings.Contains(err.Error(), "Docker Compose") {
		t.Fatalf("Apple escape hatch did not refuse: %v", err)
	}
	if err := os.WriteFile(podPath, []byte("service: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := composeDownCmd.RunE(composeDownCmd, nil); err != nil {
		t.Fatal(err)
	}
	if state, err := engine.LoadState(dir); err != nil || state != nil {
		t.Fatalf("down retained the Apple journal: %v", err)
	}
}
