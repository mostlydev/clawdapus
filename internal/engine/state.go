package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// StateFileName is the journal written beside claw-pod.yml. It records which
// runtime holds the pod's containers, so `claw ps`, `claw logs` and
// `claw down` act on that runtime whatever the current default is. It holds
// no secrets.
const StateFileName = ".claw-pod-state.json"

// ComposeArtifactName is the generated file whose presence without a journal
// marks a pod brought up by a claw that predates the journal: always Docker.
const ComposeArtifactName = "compose.generated.yml"

const stateVersion = 1

// State is the journal's content.
type State struct {
	Version int    `json:"version"`
	Runtime Kind   `json:"runtime"`
	PodName string `json:"pod_name"`
	// PodPath is the resolved path of the pod file the pod was started from.
	PodPath string `json:"pod_path"`
	// PodID distinguishes two pods that share a name in different
	// directories. Runtimes without a project namespace key resources on it.
	PodID     string      `json:"pod_id"`
	Committed *Generation `json:"committed,omitempty"`
	Pending   *Generation `json:"pending,omitempty"`
}

// Generation records runtime identities before creation and the result of
// any interrupted apply. It stores no commands, environment or credentials.
type Generation struct {
	ID           string                `json:"id"`
	ArtifactHash string                `json:"artifact_hash,omitempty"`
	Networks     []string              `json:"networks,omitempty"`
	Containers   []GenerationContainer `json:"containers,omitempty"`
	Degraded     bool                  `json:"degraded,omitempty"`
}

type GenerationContainer struct {
	ID      string `json:"id"`
	Service string `json:"service"`
	State   string `json:"state,omitempty"`
}

// PodLock spans runtime resolution, mutation and journal updates. Write and
// Remove under this lock must use its methods, which do not acquire it again.
type PodLock struct {
	dir  string
	file *os.File
}

func LockPod(dir string) (*PodLock, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("lock pod directory: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock pod directory: %w", err)
	}
	return &PodLock{dir: dir, file: f}, nil
}

// WaitPodLock is for operator lifecycle commands. The watcher still uses
// LockPod so it never queues behind a foreground transaction, and releases
// that lock between actions. An operator waits for an in-flight action
// instead of losing to normal short-lived watcher contention.
func WaitPodLock(ctx context.Context, dir string) (*PodLock, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	wait, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := wait.Err(); err != nil {
			return nil, fmt.Errorf("waiting for the current pod operation in %q: %w", dir, err)
		}
		lock, err := LockPod(dir)
		if err == nil || (!errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR)) {
			return lock, err
		}
		select {
		case <-wait.Done():
		case <-tick.C:
		}
	}
}

func (l *PodLock) Close() error { return l.file.Close() }

func (l *PodLock) Dir() string { return l.dir }

// CorruptStateError means the journal exists but cannot be trusted. The live
// pod may be on either runtime, so nothing is inferred from other files.
type CorruptStateError struct {
	Path   string
	Reason string
}

func (e *CorruptStateError) Error() string {
	return fmt.Sprintf("%s is unreadable (%s)", e.Path, e.Reason)
}

var podIDUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

// NewState describes a pod started from podFile on kind.
func NewState(kind Kind, podName, podFile string) (State, error) {
	resolved, err := filepath.Abs(podFile)
	if err != nil {
		return State{}, fmt.Errorf("resolve pod file %q: %w", podFile, err)
	}
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = real
	}
	return State{
		Version: stateVersion,
		Runtime: kind,
		PodName: podName,
		PodPath: resolved,
		PodID:   PodID(podName, resolved),
	}, nil
}

// PodID is the pod's name, made safe for a resource name, plus a short hash
// of the pod file's resolved path.
func PodID(podName, resolvedPodFile string) string {
	name := strings.Trim(podIDUnsafe.ReplaceAllString(strings.ToLower(podName), "-"), "-")
	if name == "" {
		name = "pod"
	}
	sum := sha256.Sum256([]byte(resolvedPodFile))
	return name + "-" + hex.EncodeToString(sum[:4])
}

// LoadState reads the journal in podDir. It returns nil when there is none
// and a *CorruptStateError when one exists but cannot be used.
func LoadState(podDir string) (*State, error) {
	path := filepath.Join(podDir, StateFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, &CorruptStateError{Path: path, Reason: err.Error()}
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, &CorruptStateError{Path: path, Reason: "not valid JSON"}
	}
	if state.Version != stateVersion {
		return nil, &CorruptStateError{Path: path, Reason: fmt.Sprintf("version %d, this claw reads version %d", state.Version, stateVersion)}
	}
	if state.Runtime != Docker && state.Runtime != Apple {
		return nil, &CorruptStateError{Path: path, Reason: fmt.Sprintf("unknown runtime %q", state.Runtime)}
	}
	return &state, nil
}

// WriteState replaces the journal in podDir. Writers are serialized by a lock
// on the directory, and the file is replaced by rename, so a reader sees the
// old journal or the new one and never a partial write.
func WriteState(podDir string, state State) error {
	unlock, err := lockDir(podDir)
	if err != nil {
		return err
	}
	defer unlock()
	return writeState(podDir, state)
}

func (l *PodLock) Write(state State) error { return writeState(l.dir, state) }

func writeState(podDir string, state State) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(podDir, StateFileName+".tmp-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", StateFileName, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", StateFileName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", StateFileName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", StateFileName, err)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", StateFileName, err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(podDir, StateFileName)); err != nil {
		return fmt.Errorf("write %s: %w", StateFileName, err)
	}
	return syncDir(podDir)
}

// syncDir makes a rename or removal in dir survive a crash.
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("sync pod directory: %w", err)
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync pod directory: %w", err)
	}
	return nil
}

// RemoveState deletes the journal once the pod is down. A missing journal is
// not an error.
func RemoveState(podDir string) error {
	unlock, err := lockDir(podDir)
	if err != nil {
		return err
	}
	defer unlock()
	return removeState(podDir)
}

func (l *PodLock) Remove() error { return removeState(l.dir) }

func removeState(podDir string) error {
	if err := os.Remove(filepath.Join(podDir, StateFileName)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return syncDir(podDir)
}

func lockDir(dir string) (func(), error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("lock pod directory: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock pod directory: %w", err)
	}
	return func() { f.Close() }, nil
}

// OwnershipProbe reports whether kind holds containers for the pod in podDir.
// It is consulted only to recover from a corrupt journal.
type OwnershipProbe func(kind Kind) (bool, error)

// ResolveRunning returns the runtime that holds an existing pod, for commands
// that act on one (`ps`, `logs`, `health`, `down`, `compose`).
//
//   - A journal decides. A --runtime or CLAW_RUNTIME naming another runtime is
//     refused, so a command never acts on a runtime the pod is not on.
//   - No journal beside a compose.generated.yml is a pod from a claw that
//     predates the journal: Docker.
//   - A corrupt journal fails closed. The operator names the runtime, and it
//     is accepted only if that runtime shows it holds the pod.
func ResolveRunning(podDir string, sel Selection, owns OwnershipProbe) (Kind, error) {
	state, err := LoadState(podDir)
	var corrupt *CorruptStateError
	switch {
	case errors.As(err, &corrupt):
		return recoverCorrupt(corrupt, sel, owns)
	case err != nil:
		return "", err
	case state != nil:
		if sel.Explicit && sel.Kind != state.Runtime {
			return "", fmt.Errorf("this pod was brought up on runtime %q, but %s asks for %q; drop the override, or run `claw down` and bring the pod up again on %q", state.Runtime, sel.Source, sel.Kind, sel.Kind)
		}
		return state.Runtime, nil
	}

	if _, err := os.Stat(filepath.Join(podDir, ComposeArtifactName)); err == nil {
		if sel.Explicit && sel.Kind != Docker {
			return "", fmt.Errorf("this pod was brought up on runtime %q (it has a %s and no %s), but %s asks for %q; drop the override, or run `claw down` and bring the pod up again on %q", Docker, ComposeArtifactName, StateFileName, sel.Source, sel.Kind, sel.Kind)
		}
		return Docker, nil
	}
	return sel.Kind, nil
}

// ResolveUp returns the runtime `claw up` applies the pod on. A pod already
// journaled on one runtime stays there: an explicit request for another is
// refused until the pod is taken down, and a request that names no runtime
// follows the journal.
func ResolveUp(podDir string, sel Selection, owns OwnershipProbe) (Kind, error) {
	state, err := LoadState(podDir)
	var corrupt *CorruptStateError
	switch {
	case errors.As(err, &corrupt):
		return recoverCorrupt(corrupt, sel, owns)
	case err != nil:
		return "", err
	case state == nil:
		if sel.Kind != Docker {
			_, statErr := os.Stat(filepath.Join(podDir, ComposeArtifactName))
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				return "", fmt.Errorf("check prior Compose artifact: %w", statErr)
			}
			if statErr == nil {
				if owns == nil {
					return "", fmt.Errorf("cannot verify whether the legacy Docker pod is down")
				}
				held, probeErr := owns(Docker)
				if probeErr != nil {
					return "", fmt.Errorf("verify legacy Docker pod before switching runtimes: %w. If you have confirmed that the Docker pod is down, move the stale %s aside and retry", probeErr, ComposeArtifactName)
				}
				if held {
					return "", fmt.Errorf("this pod is still active on Docker; run 'claw down --runtime docker' first")
				}
			}
		}
		return sel.Kind, nil
	}
	if sel.Explicit && sel.Kind != state.Runtime {
		return "", fmt.Errorf("this pod is up on runtime %q, but %s asks for %q; run `claw down` first, then `claw up` on %q", state.Runtime, sel.Source, sel.Kind, sel.Kind)
	}
	return state.Runtime, nil
}

func recoverCorrupt(corrupt *CorruptStateError, sel Selection, owns OwnershipProbe) (Kind, error) {
	if !sel.Explicit {
		return "", fmt.Errorf("%w, so claw cannot tell which runtime holds this pod. Name it with --runtime docker or --runtime apple; if no pod is running, delete the file", corrupt)
	}
	held, err := owns(sel.Kind)
	if err != nil {
		return "", fmt.Errorf("%w, and checking runtime %q for this pod failed: %v", corrupt, sel.Kind, err)
	}
	if !held {
		return "", fmt.Errorf("%w, and runtime %q holds no containers for this pod. Try the other runtime; if no pod is running, delete the file", corrupt, sel.Kind)
	}
	return sel.Kind, nil
}
