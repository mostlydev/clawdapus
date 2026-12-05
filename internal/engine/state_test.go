package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func noOwner(Kind) (bool, error) { return false, nil }

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func journal(t *testing.T, dir string, kind Kind) {
	t.Helper()
	state, err := NewState(kind, "desk", filepath.Join(dir, "claw-pod.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteState(dir, state); err != nil {
		t.Fatal(err)
	}
}

var (
	implicitDocker = Selection{Kind: Docker, Source: SourceDefault}
	implicitApple  = Selection{Kind: Apple, Source: SourceDefault}
	explicitDocker = Selection{Kind: Docker, Source: SourceFlag, Explicit: true}
	explicitApple  = Selection{Kind: Apple, Source: SourceFlag, Explicit: true}
)

func TestStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if state, err := LoadState(dir); state != nil || err != nil {
		t.Fatalf("empty dir: %+v, %v", state, err)
	}
	journal(t, dir, Apple)
	state, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if state.Runtime != Apple || state.PodName != "desk" || !strings.HasPrefix(state.PodID, "desk-") {
		t.Fatalf("got %+v", state)
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, StateFileName+".tmp-*"))
	if len(leftovers) != 0 {
		t.Fatalf("temp files left behind: %v", leftovers)
	}
	if err := RemoveState(dir); err != nil {
		t.Fatal(err)
	}
	if err := RemoveState(dir); err != nil {
		t.Fatalf("removing a missing journal: %v", err)
	}
}

// Two checkouts can both declare the same pod name; their resources must not
// collide.
func TestPodIDSeparatesSameNameInDifferentDirectories(t *testing.T) {
	a := PodID("Trading Desk", "/srv/a/claw-pod.yml")
	b := PodID("Trading Desk", "/srv/b/claw-pod.yml")
	if a == b || !strings.HasPrefix(a, "trading-desk-") || a != PodID("Trading Desk", "/srv/a/claw-pod.yml") {
		t.Fatalf("a=%q b=%q", a, b)
	}
	if got := PodID("***", "/x"); !strings.HasPrefix(got, "pod-") {
		t.Fatalf("got %q", got)
	}
}

func TestResolveRunning(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(t *testing.T, dir string)
		sel     Selection
		want    Kind
		wantErr string
	}{
		{"journal decides over a different default", func(t *testing.T, d string) { journal(t, d, Docker) }, implicitApple, Docker, ""},
		{"journal agrees with override", func(t *testing.T, d string) { journal(t, d, Apple) }, explicitApple, Apple, ""},
		{"journal refuses a conflicting override", func(t *testing.T, d string) { journal(t, d, Docker) }, explicitApple, "", `brought up on runtime "docker"`},
		// A pod started by a claw that predates the journal is a Docker pod,
		// even once the host default is something else.
		{"legacy compose artifact means docker", func(t *testing.T, d string) { writeFile(t, d, ComposeArtifactName, "services: {}\n") }, implicitApple, Docker, ""},
		{"legacy compose artifact refuses apple override", func(t *testing.T, d string) { writeFile(t, d, ComposeArtifactName, "services: {}\n") }, explicitApple, "", "no " + StateFileName},
		{"nothing recorded follows the selection", func(t *testing.T, d string) {}, implicitApple, Apple, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)
			got, err := ResolveRunning(dir, tc.sel, noOwner)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got %q, %v; want error mentioning %q", got, err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// A corrupt journal beside a stale compose.generated.yml must not be read as
// "Docker": the live pod may be on the other runtime.
func TestCorruptJournalFailsClosed(t *testing.T) {
	for name, content := range map[string]string{
		"truncated":       `{"version": 1, "runt`,
		"unknown runtime": `{"version": 1, "runtime": "podman"}`,
		"future version":  `{"version": 2, "runtime": "docker"}`,
		"empty":           ``,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, StateFileName, content)
			writeFile(t, dir, ComposeArtifactName, "services: {}\n")

			for _, resolve := range []func(string, Selection, OwnershipProbe) (Kind, error){ResolveRunning, ResolveUp} {
				_, err := resolve(dir, implicitDocker, noOwner)
				var corrupt *CorruptStateError
				if !errors.As(err, &corrupt) || !strings.Contains(err.Error(), "--runtime") {
					t.Fatalf("no override: got %v", err)
				}

				_, err = resolve(dir, explicitDocker, noOwner)
				if err == nil || !strings.Contains(err.Error(), "holds no containers") {
					t.Fatalf("override without ownership: got %v", err)
				}

				got, err := resolve(dir, explicitDocker, func(kind Kind) (bool, error) { return kind == Docker, nil })
				if err != nil || got != Docker {
					t.Fatalf("override with ownership: got %q, %v", got, err)
				}

				_, err = resolve(dir, explicitDocker, func(Kind) (bool, error) { return false, errors.New("daemon unreachable") })
				if err == nil || !strings.Contains(err.Error(), "daemon unreachable") {
					t.Fatalf("probe failure: got %v", err)
				}
			}
		})
	}
}

func TestResolveUp(t *testing.T) {
	dir := t.TempDir()
	if got, err := ResolveUp(dir, implicitApple, noOwner); err != nil || got != Apple {
		t.Fatalf("fresh pod: got %q, %v", got, err)
	}
	journal(t, dir, Docker)
	if got, err := ResolveUp(dir, implicitApple, noOwner); err != nil || got != Docker {
		t.Fatalf("journaled pod, no override: got %q, %v", got, err)
	}
	if _, err := ResolveUp(dir, explicitApple, noOwner); err == nil || !strings.Contains(err.Error(), "claw down") {
		t.Fatalf("journaled pod, conflicting override: got %v", err)
	}
	if got, err := ResolveUp(dir, explicitDocker, noOwner); err != nil || got != Docker {
		t.Fatalf("journaled pod, matching override: got %q, %v", got, err)
	}
}

// Concurrent writers must leave one whole journal, never a mixture.
func TestConcurrentWritesLeaveAValidJournal(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		kind := Docker
		if i%2 == 1 {
			kind = Apple
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			state, err := NewState(kind, "desk", filepath.Join(dir, "claw-pod.yml"))
			if err == nil {
				err = WriteState(dir, state)
			}
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	state, err := LoadState(dir)
	if err != nil || state == nil {
		t.Fatalf("got %+v, %v", state, err)
	}
}

func TestWaitPodLockSeparatesForegroundWaitFromBackgroundTry(t *testing.T) {
	dir := t.TempDir()
	lock, err := LockPod(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockPod(dir); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("background lock did not yield: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		waiter, err := WaitPodLock(ctx, dir)
		if err == nil {
			err = waiter.Close()
		}
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("foreground returned while watcher owned the lock: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatalf("foreground lock did not recover: %v", err)
	}

	lock, err = LockPod(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	expires, stop := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer stop()
	if _, err := WaitPodLock(expires, dir); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "waiting for the current pod operation") {
		t.Fatalf("foreground deadline not reported: %v", err)
	}
}
