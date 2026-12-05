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

	"github.com/mostlydev/clawdapus/internal/engine"
)

type fakeLifecycle struct {
	t          *testing.T
	ref        engine.PodRef
	containers map[string]appleContainer
	networks   map[string]appleNetwork
	changes    []string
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
