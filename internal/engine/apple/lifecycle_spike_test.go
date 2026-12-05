//go:build spike && darwin && arm64

package apple

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/pod"
)

func TestSpikeApplePodBackend(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(cache, "claw-apple-lifecycle-spike-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	yml := filepath.Join(dir, "claw-pod.yml")
	contract := filepath.Join(dir, "contract")
	if err := os.WriteFile(contract, []byte("live-ro-contract\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "not-a-guest-file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yml, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}

	compiled, err := pod.Parse(strings.NewReader(fmt.Sprintf(`
x-claw:
  pod: lifecycle-spike
services:
  producer:
    image: alpine:3.22
    command:
      - sh
      - -ec
      - |-
        while true; do printf 'HTTP/1.0 200 OK\r\nContent-Length: 6\r\n\r\nready\n' | nc -l -p 8080; done
    healthcheck:
      test: [CMD, wget, -qO-, "http://127.0.0.1:8080/"]
      retries: 5
      interval: 200ms
  consumer:
    image: alpine:3.22
    depends_on:
      producer: {condition: service_healthy}
    read_only: true
    volumes:
      - %q
    environment:
      SPIKE_VALUE: "test-value-for-env-only"
    command: [sh, -ec, "test \"$$SPIKE_VALUE\" = test-value-for-env-only; echo consumer-started; exec sleep 600"]
`, contract+":/fixture/contract:ro")))
	if err != nil {
		t.Fatal(err)
	}
	ir, err := pod.Compile(compiled, nil)
	if err != nil {
		t.Fatal(err)
	}
	state, err := engine.NewState(engine.Apple, ir.Name, yml)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanPod(ir, PlanOptions{State: state, TrustedFiles: map[string]bool{contract: true}})
	if err != nil {
		t.Fatal(err)
	}
	images := NewImageBackend()
	t.Cleanup(func() { _ = images.Close() })
	rt := PodRuntime{Plan: plan, ResolveImages: func(ctx context.Context, ref string) (ResolvedPodImage, error) {
		info, err := images.ImageInspect(ctx, ref)
		return ResolvedPodImage{Reference: ref, ID: info.ID}, err
	}}
	ref := engine.PodRef{ArtifactPath: filepath.Join(dir, PodArtifactName)}
	t.Cleanup(func() {
		state, err := engine.LoadState(dir)
		if err != nil || state == nil {
			return
		}
		cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		if err := rt.DownPod(cleanup, ref, engine.Streams{}); err != nil {
			t.Error(err)
		}
	})

	if err := rt.ApplyPod(ctx, ref, engine.ApplyOptions{Detached: true}); err != nil {
		t.Fatal(err)
	}
	ids, err := rt.ListPodContainers(ctx, ref, engine.ContainerListOptions{Services: []string{"consumer"}})
	if err != nil || len(ids) != 1 {
		t.Fatalf("list consumer: %v, %v", ids, err)
	}
	out, _, exit, err := rt.Exec(ctx, ids[0], []string{"sh", "-ec", "test ! -e /fixture/not-a-guest-file; ! touch /fixture/no-write 2>/dev/null; cat /fixture/contract; wget -qO- http://producer:8080/"})
	if err != nil || exit != 0 || out != "live-ro-contract\nready\n" {
		t.Fatalf("consumer verification exit=%d stdout=%q err=%v", exit, out, err)
	}
	var logs strings.Builder
	if err := rt.Logs(ctx, ref, engine.LogOptions{Services: []string{"consumer"}, Streams: engine.Streams{Stdout: &logs}}); err != nil || !strings.Contains(logs.String(), "consumer-started") {
		t.Fatalf("consumer logs not available: %q %v", logs.String(), err)
	}
	artifact, err := os.ReadFile(ref.ArtifactPath)
	if err != nil || strings.Contains(string(artifact), "test-value-for-env-only") || strings.Contains(string(artifact), contract) {
		t.Fatalf("artifact exposed runtime inputs or could not be read: %v", err)
	}
	// Exercise reapply, then prove teardown does not parse the source file.
	if err := rt.ApplyPod(ctx, ref, engine.ApplyOptions{Detached: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yml, []byte("bad: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := rt.DownPod(ctx, ref, engine.Streams{}); err != nil {
		t.Fatal(err)
	}
	if state, err := engine.LoadState(dir); err != nil || state != nil {
		t.Fatalf("journal still present: %v", err)
	}
}
