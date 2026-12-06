package apple

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
)

type fakeLifecycle struct {
	t          *testing.T
	ref        engine.PodRef
	containers map[string]appleContainer
	networks   map[string]appleNetwork
	changes    []string
	probeExit  int
	probes     int
}

func (f *fakeLifecycle) RunPodCommand(_ context.Context, c PodCommand) (engine.Result, error) {
	a := c.Args
	marshal := func(value any) (engine.Result, error) {
		b, err := json.Marshal(value)
		return engine.Result{Stdout: b}, err
	}
	labels := func() map[string]string {
		values := map[string]string{}
		for i := 0; i+1 < len(a); i++ {
			if a[i] != "--label" {
				continue
			}
			k, v, _ := strings.Cut(a[i+1], "=")
			values[k] = v
		}
		return values
	}
	change := func() {
		state, err := engine.LoadState(filepath.Dir(f.ref.ArtifactPath))
		if err != nil || state == nil || state.Pending == nil {
			f.t.Fatal("runtime mutated without a pending journal")
		}
		f.changes = append(f.changes, strings.Join(a[:1], " "))
	}
	switch a[0] {
	case "list":
		list := []appleContainer{}
		for _, item := range f.containers {
			list = append(list, item)
		}
		return marshal(list)
	case "network":
		switch a[1] {
		case "list":
			list := []appleNetwork{}
			for _, item := range f.networks {
				list = append(list, item)
			}
			return marshal(list)
		case "create":
			change()
			name := a[len(a)-1]
			n := appleNetwork{ID: name}
			n.Configuration.Labels = labels()
			f.networks[name] = n
		case "delete":
			change()
			delete(f.networks, a[len(a)-1])
		}
	case "create":
		change()
		var obj appleContainer
		obj.Configuration.Labels = labels()
		obj.Configuration.Image.Descriptor.Digest = "proof"
		obj.Status.State = "created"
		for i := 0; i+1 < len(a); i++ {
			switch a[i] {
			case "--name":
				obj.Configuration.ID = a[i+1]
			case "--network":
				obj.Status.Networks = append(obj.Status.Networks, appleAttachment{Network: a[i+1], IPv4Address: "192.0.2.100/24"})
			}
		}
		f.containers[obj.Configuration.ID] = obj
	case "exec":
		f.probes++
		return engine.Result{ExitCode: f.probeExit}, nil
	case "inspect":
		obj, found := f.containers[a[1]]
		if !found {
			return engine.Result{ExitCode: 1}, nil
		}
		return marshal([]appleContainer{obj})
	case "start", "stop", "delete":
		change()
		id := a[len(a)-1]
		obj, found := f.containers[id]
		if !found {
			return engine.Result{ExitCode: 1}, nil
		}
		if a[0] == "delete" {
			delete(f.containers, id)
		} else {
			obj.Status.State = map[string]string{"start": "running", "stop": "stopped"}[a[0]]
			f.containers[id] = obj
		}
	default:
		return engine.Result{}, fmt.Errorf("unexpected command %q", a[0])
	}
	return engine.Result{}, nil
}

func newFakeLifecycle(t *testing.T) (PodRuntime, *fakeLifecycle) {
	t.Helper()
	plan, ref, err := testPlan(t, twoServices, PlanOptions{Environment: map[string]string{"FIXTURE": "value"}})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeLifecycle{t: t, ref: ref, containers: map[string]appleContainer{}, networks: map[string]appleNetwork{}}
	rt := PodRuntime{Runner: f, Plan: plan, ResolveImages: func(_ context.Context, s string) (ResolvedPodImage, error) {
		return ResolvedPodImage{Reference: s, ID: "proof"}, nil
	}}
	return rt, f
}

func TestInitialApplyFailureJournalAndCleanup(t *testing.T) {
	rt, f := newFakeLifecycle(t)
	rt.Verify = func(_ context.Context, service, id string) error {
		if service == "client" {
			return errors.New("post-apply refused fixture")
		}
		return nil
	}
	ctx := context.Background()
	err := rt.ApplyPod(ctx, f.ref, engine.ApplyOptions{Detached: true})
	if err == nil || !strings.Contains(err.Error(), "was not rolled back") {
		t.Fatalf("unexpected apply error: %v", err)
	}
	dir := filepath.Dir(f.ref.ArtifactPath)
	state, err := engine.LoadState(dir)
	if err != nil || state == nil || state.Pending == nil || !state.Pending.Degraded || state.Committed != nil {
		t.Fatalf("bad generation state: %+v %v", state, err)
	}
	for _, c := range state.Pending.Containers {
		if c.State != "absent" {
			t.Fatalf("cleanup not proven: %+v", c)
		}
	}
	if _, err := os.Stat(f.ref.ArtifactPath); !os.IsNotExist(err) {
		t.Fatalf("failed apply published active artifact: %v", err)
	}
	if err := rt.DownPod(ctx, f.ref, engine.Streams{}); err != nil {
		t.Fatal(err)
	}
	if state, err = engine.LoadState(dir); err != nil || state != nil || len(f.containers) != 0 || len(f.networks) != 0 {
		t.Fatalf("down did not clear owned state: %+v %v", state, err)
	}
}

func TestApplyRejectsForeignContainerBeforeAnyMutation(t *testing.T) {
	rt, f := newFakeLifecycle(t)
	var foreign appleContainer
	foreign.Configuration.ID = rt.Plan.Services[0].ID
	foreign.Configuration.Labels = map[string]string{podIDLabel: rt.Plan.PodID}
	f.containers[foreign.Configuration.ID] = foreign
	err := rt.ApplyPod(context.Background(), f.ref, engine.ApplyOptions{Detached: true})
	if err == nil || !strings.Contains(err.Error(), "another resource") || len(f.changes) > 0 {
		t.Fatalf("expected pre-mutation collision refusal: %v, %v", err, f.changes)
	}
}

func TestAppleImageIdentityCheckedBeforeStart(t *testing.T) {
	rt, f := newFakeLifecycle(t)
	rt.ResolveImages = func(_ context.Context, s string) (ResolvedPodImage, error) {
		return ResolvedPodImage{Reference: s, ID: "not-the-created-image"}, nil
	}
	err := rt.ApplyPod(context.Background(), f.ref, engine.ApplyOptions{Detached: true})
	if err == nil || !strings.Contains(err.Error(), "was not executed") {
		t.Fatalf("expected a digest refusal: %v", err)
	}
	for _, verb := range f.changes {
		if verb == "start" {
			t.Fatal("wrong image was started")
		}
	}
}

func TestApplyOnlyGatesExplicitHealthyDependencies(t *testing.T) {
	yml := strings.Replace(twoServices, "image: fake:server", "image: fake:server\n    healthcheck: {test: [CMD, 'false'], interval: 1ms, retries: 1, start_period: 120s}", 1)
	for _, gate := range []bool{false, true} {
		t.Run(fmt.Sprintf("wait=%t", gate), func(t *testing.T) {
			src := yml
			if gate {
				src = strings.Replace(src, "depends_on: [server]", "depends_on: {server: {condition: service_healthy}}", 1)
			}
			plan, ref, err := testPlan(t, src, PlanOptions{Environment: map[string]string{"FIXTURE": "synthetic"}})
			if err != nil {
				t.Fatal(err)
			}
			if plan.Services[0].waitHealthy != gate {
				t.Fatalf("unexpected readiness gate for %s", plan.Services[0].Name)
			}
			cfg, err := parseReadiness(plan.Services[0])
			if err != nil || cfg.budget() <= 120*time.Second {
				t.Fatalf("long start period not honored: %s, %v", cfg.budget(), err)
			}
			// For an explicit gate, return a successful health probe so
			// the test does not actually wait out the fixture's grace.
			f := &fakeLifecycle{t: t, ref: ref, containers: map[string]appleContainer{}, networks: map[string]appleNetwork{}}
			if !gate {
				f.probeExit = 1
			}
			rt := PodRuntime{Runner: f, Plan: plan, ResolveImages: func(_ context.Context, ref string) (ResolvedPodImage, error) {
				return ResolvedPodImage{Reference: ref, ID: "proof"}, nil
			}}
			if err := rt.ApplyPod(context.Background(), ref, engine.ApplyOptions{Detached: true}); err != nil {
				t.Fatal(err)
			}
			if (f.probes > 0) != gate {
				t.Fatalf("wanted readiness probe %v, got %d probes", gate, f.probes)
			}
		})
	}
}

func TestAppleOwnershipWithoutOptionalPodDisplayName(t *testing.T) {
	state, err := engine.NewState(engine.Apple, "", filepath.Join(t.TempDir(), "claw-pod.yml"))
	if err != nil {
		t.Fatal(err)
	}
	labels := podLabels(state)
	if _, exists := labels["claw.pod"]; exists || !belongsTo(labels, state) {
		t.Fatalf("unnamed pod should omit the display label without losing ownership: %v", labels)
	}
}

type scriptedPodRunner struct {
	fn func(context.Context, PodCommand) (engine.Result, error)
}

func (s scriptedPodRunner) RunPodCommand(ctx context.Context, cmd PodCommand) (engine.Result, error) {
	return s.fn(ctx, cmd)
}

func TestAppleRemoveOwnedContainerCapsStopGraceAndBoundsUnresponsiveVM(t *testing.T) {
	origBuf, origStep := appleStopBuffer, appleCleanupStepTimeout
	appleStopBuffer = 25 * time.Millisecond
	appleCleanupStepTimeout = 40 * time.Millisecond
	t.Cleanup(func() {
		appleStopBuffer = origBuf
		appleCleanupStepTimeout = origStep
	})

	state, err := engine.NewState(engine.Apple, "fixture", filepath.Join(t.TempDir(), "claw-pod.yml"))
	if err != nil {
		t.Fatal(err)
	}
	id := resourceID(state.PodID, "service", "assistant")
	makeContainer := func(stopLabel string) appleContainer {
		var c appleContainer
		c.Configuration.ID = id
		c.Configuration.Labels = podLabels(state)
		c.Configuration.Labels[serviceLabel] = "assistant"
		c.Configuration.Labels[generationLabel] = "0123456789abcdef0123456789abcdef"
		c.Configuration.Labels[specHashLabel] = "abc"
		c.Configuration.Labels[stopTimeLabel] = stopLabel
		c.Status.State = "running"
		return c
	}

	t.Run("caps-335s-grace-to-30s", func(t *testing.T) {
		item := makeContainer("335")
		var gotStopDelay string
		deleted := false
		rt := PodRuntime{Runner: scriptedPodRunner{fn: func(_ context.Context, cmd PodCommand) (engine.Result, error) {
			switch cmd.Args[0] {
			case "inspect":
				b, _ := json.Marshal([]appleContainer{item})
				return engine.Result{Stdout: b}, nil
			case "stop":
				if len(cmd.Args) >= 3 && cmd.Args[1] == "--time" {
					gotStopDelay = cmd.Args[2]
				}
				item.Status.State = "stopped"
				return engine.Result{}, nil
			case "delete":
				deleted = true
				return engine.Result{}, nil
			case "list":
				if deleted {
					return engine.Result{Stdout: []byte("[]")}, nil
				}
				b, _ := json.Marshal([]appleContainer{item})
				return engine.Result{Stdout: b}, nil
			default:
				return engine.Result{}, fmt.Errorf("unexpected cmd %v", cmd.Args)
			}
		}}}
		if err := rt.removeOwnedContainer(context.Background(), state, item, engine.Streams{}); err != nil {
			t.Fatalf("removeOwnedContainer failed: %v", err)
		}
		if gotStopDelay != "30" {
			t.Fatalf("stop --time = %q, want %q", gotStopDelay, "30")
		}
	})

	t.Run("escalates-to-force-delete-when-stop-and-kill-fail", func(t *testing.T) {
		item := makeContainer("0")
		var verbs []string
		deleted := false
		rt := PodRuntime{Runner: scriptedPodRunner{fn: func(ctx context.Context, cmd PodCommand) (engine.Result, error) {
			verbs = append(verbs, strings.Join(cmd.Args, " "))
			switch cmd.Args[0] {
			case "inspect":
				b, _ := json.Marshal([]appleContainer{item})
				return engine.Result{Stdout: b}, nil
			case "stop":
				<-ctx.Done()
				return engine.Result{ExitCode: -1}, ctx.Err()
			case "kill":
				return engine.Result{ExitCode: 1}, nil
			case "delete":
				if len(cmd.Args) < 3 || cmd.Args[1] != "--force" {
					return engine.Result{}, fmt.Errorf("expected delete --force, got %v", cmd.Args)
				}
				deleted = true
				return engine.Result{}, nil
			case "list":
				if deleted {
					return engine.Result{Stdout: []byte("[]")}, nil
				}
				b, _ := json.Marshal([]appleContainer{item})
				return engine.Result{Stdout: b}, nil
			default:
				return engine.Result{}, fmt.Errorf("unexpected cmd %v", cmd.Args)
			}
		}}}
		if err := rt.removeOwnedContainer(context.Background(), state, item, engine.Streams{}); err != nil {
			t.Fatalf("force-delete escalation failed: %v", err)
		}
		joined := strings.Join(verbs, "\n")
		for _, want := range []string{"stop --time 0", "kill --signal KILL", "delete --force"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("missing expected escalation step %q in:\n%s", want, joined)
			}
		}
	})

	t.Run("bounds-wedged-vm-with-recovery-guidance", func(t *testing.T) {
		item := makeContainer("0")
		rt := PodRuntime{Runner: scriptedPodRunner{fn: func(ctx context.Context, cmd PodCommand) (engine.Result, error) {
			switch cmd.Args[0] {
			case "inspect":
				b, _ := json.Marshal([]appleContainer{item})
				return engine.Result{Stdout: b}, nil
			case "stop", "kill", "delete":
				<-ctx.Done()
				return engine.Result{ExitCode: -1}, ctx.Err()
			default:
				return engine.Result{}, fmt.Errorf("unexpected cmd %v", cmd.Args)
			}
		}}}
		start := time.Now()
		err := rt.removeOwnedContainer(context.Background(), state, item, engine.Streams{})
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("expected error for wedged VM")
		}
		if elapsed > 2*time.Second {
			t.Fatalf("removeOwnedContainer took %s on wedged VM, expected bounded failure", elapsed)
		}
		for _, want := range []string{id, "container delete --force", "container system stop && container system start"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("refuses-force-delete-when-ownership-changes-after-kill", func(t *testing.T) {
		item := makeContainer("0")
		foreign := makeContainer("0")
		foreign.Configuration.Labels = map[string]string{
			podIDLabel:      "other-pod-id",
			serviceLabel:    "assistant",
			generationLabel: "fedcba9876543210fedcba9876543210",
			specHashLabel:   "other",
		}
		inspects := 0
		var verbs []string
		rt := PodRuntime{Runner: scriptedPodRunner{fn: func(ctx context.Context, cmd PodCommand) (engine.Result, error) {
			verbs = append(verbs, strings.Join(cmd.Args, " "))
			switch cmd.Args[0] {
			case "inspect":
				inspects++
				if inspects >= 3 {
					b, _ := json.Marshal([]appleContainer{foreign})
					return engine.Result{Stdout: b}, nil
				}
				b, _ := json.Marshal([]appleContainer{item})
				return engine.Result{Stdout: b}, nil
			case "stop":
				<-ctx.Done()
				return engine.Result{ExitCode: -1}, ctx.Err()
			case "kill":
				return engine.Result{ExitCode: 1}, nil
			case "delete":
				t.Fatalf("delete must not be called after foreign ownership was observed: %v", cmd.Args)
				return engine.Result{}, nil
			default:
				return engine.Result{}, fmt.Errorf("unexpected cmd %v", cmd.Args)
			}
		}}}
		err := rt.removeOwnedContainer(context.Background(), state, item, engine.Streams{})
		if err == nil || !strings.Contains(err.Error(), "ownership changed after kill") {
			t.Fatalf("expected ownership refusal before force-delete, got: %v", err)
		}
		if inspects != 3 {
			t.Fatalf("expected 3 inspects (initial, pre-kill, pre-force-delete), got %d (%v)", inspects, verbs)
		}
	})
}
