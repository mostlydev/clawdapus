//go:build spike && darwin && arm64

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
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
	watcher := filepath.Join(dir, "claw")
	built, err := exec.CommandContext(ctx, "go", "build", "-o", watcher, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("build watcher: %v: %s", err, built)
	}
	previousExecutable := appleWatchExecutable
	appleWatchExecutable = func() (string, error) { return watcher, nil }
	t.Cleanup(func() { appleWatchExecutable = previousExecutable })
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
	state, err := engine.LoadState(dir)
	if err != nil || state == nil || state.Committed == nil {
		t.Fatalf("Apple commit not recorded: %v", err)
	}
	gen := state.Committed.ID
	proxy, err := rt.ListPodContainers(ctx, ref, engine.ContainerListOptions{Services: []string{"cllama"}})
	if err != nil || len(proxy) != 1 {
		t.Fatalf("proxy missing: %v %v", proxy, err)
	}
	beforeProxy, beforeGuest := appleStartedAt(t, ctx, proxy[0]), appleStartedAt(t, ctx, runner[0])
	probeUntil(t, ctx, 10*time.Second, func() bool {
		info, err := rt.InspectContainer(ctx, runner[0])
		return err == nil && info.State != nil && info.State.HealthStatus == "healthy"
	}, "runner becomes healthy under its background monitor")
	// The producer crashes. Its on-failure restart and hostname update must
	// not restart the consumer or interrupt its agent session.
	ticker := time.NewTimer(time.Second)
	select {
	case <-ticker.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if result, err := (engine.ExecRunner{}).Run(ctx, "container", "kill", "--signal", "KILL", proxy[0]); err != nil || result.ExitCode != 0 {
		t.Fatalf("signal spike proxy: %v, %d", err, result.ExitCode)
	}
	probeUntil(t, ctx, 35*time.Second, func() bool {
		inspected, err := rt.InspectContainer(ctx, proxy[0])
		if err != nil || inspected.State == nil || !inspected.State.Running || appleStartedAt(t, ctx, proxy[0]) == beforeProxy {
			return false
		}
		out, _, code, err := rt.Exec(ctx, runner[0], []string{"wget", "-qO-", "http://cllama:8080/health"})
		return err == nil && code == 0 && strings.Contains(out, "ok")
	}, "proxy restarts and consumer resolves it")
	if after := appleStartedAt(t, ctx, runner[0]); after != beforeGuest {
		t.Fatalf("consumer restarted when producer IP changed: %s -> %s", beforeGuest, after)
	}

	if err := rt.StopAndVerifyGone(ctx, ref, "runner", engine.Streams{}); err != nil {
		t.Fatal(err)
	}
	done, err := rt.ListPodContainers(ctx, ref, engine.ContainerListOptions{All: true, Services: []string{"runner"}})
	if err != nil || len(done) != 0 {
		t.Fatalf("expected stop left the consumer present: %v %v", done, err)
	}

	// Kill only the watcher started by this test, then verify stale health
	// and replace its receipt with our own PID to exercise safe teardown.
	pidFile := filepath.Join(dir, ".claw-apple", "gen-"+gen, "watcher.pid")
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 || !apple.WatcherReady(dir, gen, pid) {
		t.Fatal("cannot prove ownership of the test watcher")
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	probeUntil(t, ctx, 5*time.Second, func() bool {
		info, err := rt.InspectContainer(ctx, proxy[0])
		return err == nil && info.State != nil && info.State.HealthStatus == "monitor-stopped"
	}, "dead watcher stops reporting healthy")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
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

func appleStartedAt(t *testing.T, ctx context.Context, id string) string {
	t.Helper()
	result, err := (engine.ExecRunner{}).Run(ctx, "container", "inspect", id)
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("inspect Apple spike container: %v", err)
	}
	var rows []struct {
		Status struct {
			StartedDate string `json:"startedDate"`
		} `json:"status"`
	}
	if err := json.Unmarshal(result.Stdout, &rows); err != nil || len(rows) != 1 {
		t.Fatalf("decode Apple spike inspect: %v", err)
	}
	return rows[0].Status.StartedDate
}

func probeUntil(t *testing.T, ctx context.Context, timeout time.Duration, check func() bool, description string) {
	t.Helper()
	until := time.Now().Add(timeout)
	for !time.Now().After(until) {
		if check() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
	t.Fatalf("timed out waiting for %s", description)
}

// Reproduces the watcher/foreground collision with a real crash-loop pod.
// The first pair deliberately overlaps a transaction to verify the waiting
// path even if the native watcher starts its next restart a little earlier.
func TestSpikeAppleCrashLoopLock(t *testing.T) {
	if err := engine.FirstFailure(engine.Apple, applePreflight(context.Background())); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(cache, "claw-apple-crash-lock-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	binary := filepath.Join(dir, "claw")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build claw: %v: %s", err, out)
	}
	pod := []byte(`services:
  loop:
    image: alpine:3.22
    command: [sh, -c, "sleep 2; exit 1"]
    restart: always
`)
	if err := os.WriteFile(filepath.Join(dir, "claw-pod.yml"), pod, 0o600); err != nil {
		t.Fatal(err)
	}
	command := func(ctx context.Context, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, binary, append([]string{"--runtime", "apple"}, args...)...)
		cmd.Dir = dir
		return cmd
	}
	t.Cleanup(func() {
		if state, err := engine.LoadState(dir); err == nil && state != nil {
			cleanup, stop := context.WithTimeout(context.Background(), 55*time.Second)
			defer stop()
			if out, err := command(cleanup, "down").CombinedOutput(); err != nil {
				t.Errorf("cleanup Apple crash fixture: %v: %s", err, out)
			}
		}
	})
	check := func(args ...string) {
		t.Helper()
		if out, err := command(ctx, args...).CombinedOutput(); err != nil {
			t.Fatalf("claw %v: %v: %s", args, err, out)
		}
	}
	whileLocked := func(args ...string) {
		t.Helper()
		var lock *engine.PodLock
		probeUntil(t, ctx, 10*time.Second, func() bool {
			lock, err = engine.LockPod(dir)
			return err == nil
		}, "test transaction lock")
		out := make(chan error, 1)
		go func() {
			actual, err := command(ctx, args...).CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, actual)
			}
			out <- err
		}()
		select {
		case err := <-out:
			_ = lock.Close()
			t.Fatalf("claw %v returned while the lock was held: %v", args, err)
		case <-time.After(500 * time.Millisecond):
			if err := lock.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if err := <-out; err != nil {
			t.Fatalf("claw %v did not recover after lock release: %v", args, err)
		}
	}
	for i := 0; i < 6; i++ {
		check("up", "-d")
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(2*time.Second + time.Duration(i%3)*180*time.Millisecond):
		}
		switch i {
		case 0:
			whileLocked("down")
		case 1:
			whileLocked("up", "-d")
			check("down")
		default:
			check("down")
		}
		if state, err := engine.LoadState(dir); err != nil || state != nil {
			t.Fatalf("cycle %d did not finish teardown: %+v %v", i+1, state, err)
		}
		t.Logf("crash-loop cycle %d/6: up and down succeeded", i+1)
	}
}
