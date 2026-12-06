package apple

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
)

const (
	watchSpecFile   = "watch-spec.json"
	watchHealthFile = "health.json"
	watchLeaseFile  = "watcher.lock"
	watchStopFile   = "stop"
	watcherPIDFile  = "watcher.pid"
	watchTick       = 500 * time.Millisecond
)

type watchService struct {
	Name     string   `json:"name"`
	ID       string   `json:"id"`
	Restart  string   `json:"restart,omitempty"`
	Health   bool     `json:"health,omitempty"`
	Depends  []string `json:"depends_on,omitempty"`
	Networks []string `json:"networks"`
}

type watchDefinition struct {
	Version    int            `json:"version"`
	Generation string         `json:"generation"`
	Services   []watchService `json:"services"`
}

// WatchProbe is sent over a private inherited pipe only. User healthcheck
// commands may contain private information; no component persists them.
type WatchProbe struct {
	Command  []string
	Timeout  time.Duration
	Interval time.Duration
	Grace    time.Duration
	Retries  int
}

type WatchInput map[string]WatchProbe
type WatchLauncher func(ctx context.Context, podDir, generation string, probes WatchInput) error

type restartRule struct {
	kind string
	max  int
}

func parseRestart(value string) (restartRule, error) {
	kind, limit, found := strings.Cut(value, ":")
	switch kind {
	case "", "no", "always", "unless-stopped", "on-failure":
	default:
		return restartRule{}, fmt.Errorf("Apple does not support restart policy %q", kind)
	}
	rule := restartRule{kind: kind}
	if found {
		n, err := strconv.Atoi(limit)
		if kind != "on-failure" || err != nil || n < 0 || n > 1_000_000 {
			return restartRule{}, fmt.Errorf("Apple on-failure requires a nonnegative retry count")
		}
		rule.max = n
	}
	return rule, nil
}

func (r restartRule) active() bool {
	return r.kind == "always" || r.kind == "unless-stopped" || r.kind == "on-failure"
}

func (r restartRule) wantsRestart(exit, attempted int, known bool) bool {
	if !r.active() || r.max != 0 && attempted >= r.max {
		return false
	}
	return r.kind != "on-failure" || known && exit != 0
}

func buildWatchDefinition(plan *PodPlan, generation string) (watchDefinition, WatchInput, bool, error) {
	def := watchDefinition{Version: 1, Generation: generation}
	probes := make(WatchInput)
	var needed bool
	for _, s := range plan.Services {
		restart, err := parseRestart(s.source.Restart)
		if err != nil {
			return def, nil, false, err
		}
		health, err := parseReadiness(s)
		if err != nil {
			return def, nil, false, err
		}
		spec := watchService{Name: s.Name, ID: s.ID, Restart: s.source.Restart, Health: len(health.command) > 0, Depends: s.Dependencies, Networks: s.Networks}
		if spec.Health {
			probes[s.Name] = WatchProbe{Command: health.command, Timeout: health.timeout, Interval: health.interval, Grace: health.grace, Retries: health.retries}
		}
		needed = needed || restart.active() || spec.Health
		def.Services = append(def.Services, spec)
	}
	return def, probes, needed, nil
}

func writeJSON(path string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeArtifact(path, append(b, '\n'))
}

func loadWatchDefinition(dir string) (watchDefinition, error) {
	var def watchDefinition
	b, err := os.ReadFile(filepath.Join(dir, watchSpecFile))
	if err != nil {
		return def, err
	}
	err = json.Unmarshal(b, &def)
	return def, err
}

func lease(dir string, create bool) (*os.File, bool, error) {
	return watchLock(dir, create, syscall.LOCK_EX)
}

func watcherHoldsLease(dir string) (bool, error) {
	f, held, err := watchLock(dir, false, syscall.LOCK_SH)
	if f != nil {
		f.Close()
	}
	return held, err
}

func watchLock(dir string, create bool, mode int) (*os.File, bool, error) {
	path := filepath.Join(dir, watchLeaseFile)
	flags := os.O_RDWR | syscall.O_NOFOLLOW
	if create {
		flags |= os.O_CREATE
	}
	file, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return nil, false, err
	}
	err = syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		file.Close()
		return nil, true, nil
	}
	if err != nil {
		file.Close()
		return nil, false, err
	}
	return file, false, nil
}

func stopWatcher(ctx context.Context, podDir string, gen *engine.Generation) error {
	if gen == nil {
		return nil
	}
	dir, err := generationDir(podDir, gen.ID, false)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, watchSpecFile)); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := writeArtifact(filepath.Join(dir, watchStopFile), []byte("stop\n")); err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	for {
		file, held, err := lease(dir, false)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !held {
			return file.Close()
		}
		if !sleepContext(wait, 100*time.Millisecond) {
			return fmt.Errorf("Apple watcher lease did not release: %w", wait.Err())
		}
	}
}

func watchStopped(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, watchStopFile))
	return err == nil || !os.IsNotExist(err)
}

// WatcherReady is the startup handshake for the launcher. A PID is compared
// only to the just-spawned process and is never used for signaling.
func WatcherReady(podDir, generation string, pid int) bool {
	dir, err := generationDir(podDir, generation, false)
	if err != nil {
		return false
	}
	b, err := os.ReadFile(filepath.Join(dir, watcherPIDFile))
	if err != nil || strings.TrimSpace(string(b)) != strconv.Itoa(pid) {
		return false
	}
	// The receipt is written only after the exclusive lease is acquired.
	// Checking it first avoids racing the child for the newly created lock.
	held, err := watcherHoldsLease(dir)
	return err == nil && held
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// WatchPod is the detached observer for one compiled Apple generation. It
// will not mutate a pod unless its freshly loaded journal still commits that
// exact generation and the watcher holds the pod's transaction lock.
func (r PodRuntime) WatchPod(ctx context.Context, podDir, generation string, input io.Reader) error {
	if !filepath.IsAbs(podDir) {
		return fmt.Errorf("Apple watcher requires an absolute pod directory")
	}
	dir, err := generationDir(podDir, generation, false)
	if err != nil {
		return err
	}
	def, err := loadWatchDefinition(dir)
	if err != nil {
		return err
	}
	if def.Version != 1 || def.Generation != generation || watchStopped(dir) {
		return fmt.Errorf("Apple watcher generation is not active")
	}
	var probes WatchInput
	decoder := json.NewDecoder(io.LimitReader(input, 256<<10))
	if err := decoder.Decode(&probes); err != nil {
		return fmt.Errorf("could not load Apple watcher probe plan")
	}
	if err := def.validate(probes); err != nil {
		return err
	}
	file, held, err := lease(dir, true)
	if err != nil {
		return err
	}
	if held {
		return fmt.Errorf("Apple generation already has a watcher")
	}
	defer file.Close()
	loop, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for sleepContext(loop, 100*time.Millisecond) {
			if watchStopped(dir) {
				cancel()
				return
			}
		}
	}()
	// The creator observes this PID only as a startup receipt, not as an
	// authority to signal anyone. Cancellation uses the lease exclusively.
	if watchStopped(dir) {
		return nil
	}
	if err := writeArtifact(filepath.Join(dir, watcherPIDFile), []byte(strconv.Itoa(os.Getpid())+"\n")); err != nil {
		return err
	}

	w := appleWatch{runtime: r, dir: dir, spec: def, probes: probes, services: make(map[string]*watchStatus)}
	defer func() { cancel(); w.checks.Wait() }()
	for loop.Err() == nil {
		state, err := engine.LoadState(podDir)
		if err != nil || state == nil || checkPodState(podDir, *state) != nil {
			return nil
		}
		if state.Committed != nil && state.Committed.ID == generation && state.Pending == nil {
			if err := w.scan(loop, podDir, *state); err != nil && loop.Err() == nil && !errors.Is(err, syscall.EWOULDBLOCK) {
				// Retain an old snapshot on inventory or write failure.
				// Its freshness expires and consumers see unavailable health.
				_ = writeArtifact(filepath.Join(dir, "watcher.log"), []byte("Apple monitor could not complete its latest reconciliation.\n"))
			}
		} else if state.Pending == nil || state.Pending.ID != generation || state.Pending.Degraded {
			return nil
		}
		if !sleepContext(loop, watchTick) {
			break
		}
	}
	return nil
}

func (d watchDefinition) validate(probes WatchInput) error {
	seen := map[string]bool{}
	for _, svc := range d.Services {
		if !dnsName.MatchString(svc.Name) || !validContainerID(svc.ID) || seen[svc.Name] {
			return fmt.Errorf("invalid Apple watcher service identity")
		}
		if _, err := parseRestart(svc.Restart); err != nil {
			return err
		}
		if svc.Health {
			p, ok := probes[svc.Name]
			if !ok || len(p.Command) == 0 || p.Timeout <= 0 || p.Interval <= 0 || p.Grace < 0 || p.Retries <= 0 {
				return fmt.Errorf("invalid Apple watcher health configuration")
			}
		}
		for _, dep := range svc.Depends {
			if !seen[dep] {
				return fmt.Errorf("invalid Apple watcher dependency order")
			}
		}
		seen[svc.Name] = true
	}
	return nil
}
