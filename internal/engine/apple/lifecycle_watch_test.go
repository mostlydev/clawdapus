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
)

func TestAppleWatchVerifiesGuestExit(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	const id = "claw-fixture"
	log := func(at time.Time, kind string) string {
		return at.Format(time.RFC3339Nano) + " info vminitd: id: " + id + kind + "\n"
	}
	prior := log(start.Add(-5*time.Second), ", status: 7 managed process exit")
	for _, tc := range []struct {
		name, raw string
		code      int
		known     bool
	}{
		{"old-exit", prior, 0, false},
		{"nonzero", prior + log(start.Add(750*time.Millisecond), ", status: 137 managed process exit"), 137, true},
		{"clean", prior + log(start.Add(750*time.Millisecond), ", status: 0 managed process exit"), 0, true},
		{"same-second-after-restart", log(start.Add(10*time.Millisecond), ", status: 7 managed process exit") + log(start.Add(20*time.Millisecond), " starting managed process"), 0, false},
		{"fake-guest-log", start.String() + " app says status: 7 managed process exit", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, known := parseVMExit(tc.raw, id, start)
			if code != tc.code && known || known != tc.known {
				t.Fatalf("got code %d known %t", code, known)
			}
		})
	}
	onFailure, err := parseRestart("on-failure:2")
	if err != nil {
		t.Fatal(err)
	}
	if onFailure.wantsRestart(0, 0, true) || onFailure.wantsRestart(7, 0, false) || onFailure.wantsRestart(7, 2, true) || !onFailure.wantsRestart(7, 1, true) {
		t.Fatal("on-failure did not discriminate clean, unknown and exhausted exits")
	}
}

func TestAppleMonitorHealthRequiresFreshHeldLease(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	snapshot := healthSnapshot{UpdatedAt: now, Services: map[string]watchHealth{"runner": {Status: "healthy", FreshFor: 15 * time.Second}}}
	if err := writeJSON(filepath.Join(dir, watchHealthFile), snapshot); err != nil {
		t.Fatal(err)
	}
	lease, held, err := lease(dir, true)
	if err != nil || held {
		t.Fatalf("take test watcher lease: %v", err)
	}
	if status, _ := healthFromWatcher(dir, "runner", now, true); status != "healthy" {
		t.Fatalf("healthy sample got %q", status)
	}
	if status, _ := healthFromWatcher(dir, "runner", now.Add(16*time.Second), true); status != monitorStopped {
		t.Fatalf("stale sample got %q", status)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if status, _ := healthFromWatcher(dir, "runner", now, true); status != monitorStopped {
		t.Fatalf("dead watcher sample got %q", status)
	}
}

func TestAppleWatchDesiredStoppedBlocksRestart(t *testing.T) {
	rt, f := newFakeLifecycle(t)
	rt.Plan.Services[0].source.Restart = "always"
	rt.StartWatcher = func(context.Context, string, string, WatchInput) error { return nil }
	if err := rt.ApplyPod(context.Background(), f.ref, engine.ApplyOptions{Detached: true}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(f.ref.ArtifactPath)
	state, err := engine.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	gen, err := generationDir(dir, state.Committed.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	def, err := loadWatchDefinition(gen)
	if err != nil {
		t.Fatal(err)
	}
	svc := def.Services[0]
	if err := disableWatchService(dir, state.Committed, svc.Name); err != nil {
		t.Fatal(err)
	}
	item := f.containers[svc.ID]
	item.Status.State = "stopped"
	f.containers[svc.ID] = item
	f.changes = nil
	w := appleWatch{runtime: rt, dir: gen, spec: def}
	if _, _, err := w.restart(context.Background(), dir, *state, svc, item, restartRule{kind: "always"}, &watchStatus{}); err != nil {
		t.Fatal(err)
	}
	if len(f.changes) != 0 {
		t.Fatalf("watcher mutated a deliberately stopped service: %v", f.changes)
	}
}

func TestAppleWatchStopIgnoresStalePID(t *testing.T) {
	rt, f := newFakeLifecycle(t)
	rt.Plan.Services[0].source.Restart = "unless-stopped"
	rt.StartWatcher = func(context.Context, string, string, WatchInput) error { return nil }
	if err := rt.ApplyPod(context.Background(), f.ref, engine.ApplyOptions{Detached: true}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(f.ref.ArtifactPath)
	state, err := engine.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	gen, err := generationDir(dir, state.Committed.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gen, watcherPIDFile), []byte(fmt.Sprint(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stopWatcher(context.Background(), dir, state.Committed); err != nil || !watchStopped(gen) {
		t.Fatalf("stop with stale PID: %v", err)
	}
}

func TestAppleWatchSpecDoesNotPersistProbeCommand(t *testing.T) {
	rt, f := newFakeLifecycle(t)
	rt.StartWatcher = func(_ context.Context, podDir, id string, probes WatchInput) error {
		p := probes["server"]
		if len(p.Command) == 0 || !strings.Contains(strings.Join(p.Command, " "), "synthetic-probe-value") {
			return fmt.Errorf("probe arguments not sent over private channel")
		}
		dir, err := generationDir(podDir, id, false)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(filepath.Join(dir, watchSpecFile))
		if err != nil || strings.Contains(string(b), "synthetic-probe-value") {
			return fmt.Errorf("probe arguments leaked into the watch spec")
		}
		return nil
	}
	plan, ref, err := testPlan(t, strings.Replace(twoServices, "command: 'echo", "healthcheck: {test: [CMD, echo, synthetic-probe-value]}\n    command: 'echo", 1), PlanOptions{Environment: map[string]string{"FIXTURE": "value"}})
	if err != nil {
		t.Fatal(err)
	}
	rt.Plan, f.ref = plan, ref
	if err := rt.ApplyPod(context.Background(), ref, engine.ApplyOptions{Detached: true}); err != nil {
		t.Fatal(err)
	}
}
