package apple

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
)

const desiredStateFile = "desired-state.json"

type healthSnapshot struct {
	UpdatedAt time.Time              `json:"updated_at"`
	Services  map[string]watchHealth `json:"services"`
}

type watchHealth struct {
	Status       string        `json:"status"`
	Detail       string        `json:"detail,omitempty"`
	FreshFor     time.Duration `json:"fresh_for_ns"`
	RestartCount int           `json:"restart_count"`
}

type healthProbeResult struct {
	code      int
	err       bool
	startedAt time.Time
}

type watchStatus struct {
	health       watchHealth
	results      chan healthProbeResult
	startedAt    time.Time
	firstSeen    time.Time
	probeAt      time.Time
	failed       int
	restartAt    time.Time
	restartTries int
	backoff      time.Duration
	resetFor     time.Time
}

type appleWatch struct {
	runtime    PodRuntime
	dir        string
	spec       watchDefinition
	probes     WatchInput
	services   map[string]*watchStatus
	checks     sync.WaitGroup
	lastHealth healthSnapshot
}

func (w *appleWatch) scan(ctx context.Context, podDir string, state engine.State) error {
	query, cancel := context.WithTimeout(ctx, 4*time.Second)
	items, err := w.runtime.list(query)
	cancel()
	if err != nil {
		return err
	}
	observed := map[string]appleContainer{}
	for _, item := range items {
		if belongsTo(item.Configuration.Labels, state) && containsGenerationContainer(state.Committed, item) {
			observed[item.Configuration.Labels[serviceLabel]] = item
		}
	}
	var actions []error
	now := time.Now()
	snapshot := healthSnapshot{UpdatedAt: now, Services: make(map[string]watchHealth)}
	for _, svc := range w.spec.Services {
		s := w.services[svc.Name]
		if s == nil {
			s = &watchStatus{}
			w.services[svc.Name] = s
		}
		item, found := observed[svc.Name]
		rule, _ := parseRestart(svc.Restart)
		probe := w.probes[svc.Name]
		s.health.FreshFor = max(2*probe.Interval+probe.Timeout, 15*time.Second)
		if !found || item.Status.State != "running" {
			status, detail := "not-running", "Apple container is not running"
			if !found {
				detail = "Apple container is absent"
			}
			s.health.Status, s.health.Detail = status, detail
			if found && item.Status.State == "stopped" && rule.active() && !now.Before(s.restartAt) && (rule.max == 0 || s.restartTries < rule.max) {
				// Hold the pod lock only for the mutation. Continuous
				// probes and the runtime inventory never hold it.
				restarted, latest, err := w.restart(ctx, podDir, state, svc, item, rule, s)
				if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
					actions = append(actions, err)
				}
				if restarted {
					item, found = latest, true
					observed[svc.Name] = item
				}
			}
		}
		if found && item.Status.State == "running" {
			if err := w.syncHosts(ctx, podDir, state, svc, observed); err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
				actions = append(actions, err)
			}
			if svc.Health {
				w.advanceProbe(ctx, svc, s, probe, item.Status.StartedDate, now)
			} else {
				s.health.Status, s.health.Detail = "running", ""
			}
			if item.Status.StartedDate != s.resetFor && !item.Status.StartedDate.IsZero() && now.Sub(item.Status.StartedDate) >= 60*time.Second {
				s.resetFor = item.Status.StartedDate
				s.restartTries = 0
				s.backoff = 0
			}
		}
		if svc.Health || rule.active() {
			s.health.RestartCount = s.restartTries
			snapshot.Services[svc.Name] = s.health
		}
	}
	if ctx.Err() != nil || watchStopped(w.dir) {
		return ctx.Err()
	}
	// This file belongs to a single generation. A writer never edits any
	// other generation's artifact and the watcher lease exits on down.
	// Persist state transitions promptly, but heartbeat at 5s rather than
	// syncing the same status to disk twice per second.
	if w.lastHealth.UpdatedAt.IsZero() || now.Sub(w.lastHealth.UpdatedAt) >= 5*time.Second ||
		!maps.Equal(w.lastHealth.Services, snapshot.Services) {
		if err := writeJSON(filepath.Join(w.dir, watchHealthFile), snapshot); err != nil {
			return err
		}
		w.lastHealth = snapshot
	}
	return errors.Join(actions...)
}

func (w *appleWatch) advanceProbe(ctx context.Context, svc watchService, s *watchStatus, probe WatchProbe, started time.Time, now time.Time) {
	if s.firstSeen.IsZero() || !s.startedAt.Equal(started) {
		s.startedAt, s.firstSeen, s.probeAt = started, now, now
		s.failed = 0
		s.health.Status, s.health.Detail = "starting", "awaiting Apple healthcheck"
	}
	if s.results != nil {
		select {
		case result := <-s.results:
			s.results = nil
			s.probeAt = now.Add(probe.Interval)
			if result.startedAt != s.startedAt {
				return
			}
			switch {
			case !result.err && result.code == 0:
				s.failed = 0
				s.health.Status, s.health.Detail = "healthy", "Apple healthcheck passed"
			case s.health.Status == "starting" && now.Before(s.firstSeen.Add(probe.Grace)):
				s.health.Detail = "within Apple healthcheck start period"
			default:
				s.failed++
				detail := fmt.Sprintf("Apple healthcheck exited with status %d", result.code)
				if result.err {
					detail = "Apple healthcheck did not complete"
				}
				if s.failed >= probe.Retries {
					s.health.Status = "unhealthy"
					s.health.Detail = detail
				} else {
					s.health.Detail = fmt.Sprintf("%s (%d/%d failures)", detail, s.failed, probe.Retries)
				}
			}
		default:
		}
	}
	if s.results == nil && !now.Before(s.probeAt) {
		result := make(chan healthProbeResult, 1)
		s.results = result
		w.checks.Add(1)
		go func() {
			defer w.checks.Done()
			check, cancel := context.WithTimeout(ctx, probe.Timeout)
			defer cancel()
			// Do not retain raw output; authored probes sometimes echo
			// process environment or credentials during diagnostics.
			code, err := w.runtime.probe(check, svc.ID, probe.Command)
			result <- healthProbeResult{code: code, err: err != nil, startedAt: started}
		}()
	}
}

func (w *appleWatch) restart(ctx context.Context, podDir string, state engine.State, svc watchService, item appleContainer, rule restartRule, s *watchStatus) (bool, appleContainer, error) {
	var latest appleContainer
	mutated := false
	err := w.mutate(ctx, podDir, state, svc, func(ctx context.Context, fresh appleContainer) error {
		if !sameContainerOwnership(fresh, item, state) || fresh.Status.State != "stopped" {
			return nil
		}
		if rule.kind == "on-failure" {
			out, err := w.runtime.checked(ctx, PodCommand{Args: []string{"logs", "--boot", "-n", "30", svc.ID}})
			code, found := parseVMExit(string(out.Stdout), svc.ID, fresh.Status.StartedDate)
			if err != nil || !found {
				s.health.Detail = "Apple could not verify the exit code; on-failure did not restart"
				s.restartAt = time.Now().Add(5 * time.Second)
				return nil
			}
			if !rule.wantsRestart(code, s.restartTries, true) {
				s.health.Detail = fmt.Sprintf("Apple container exited with status %d", code)
				s.restartAt = time.Now().Add(5 * time.Second)
				return nil
			}
		}
		s.restartTries++
		s.backoff = min(30*time.Second, max(time.Second, 2*s.backoff))
		s.restartAt = time.Now().Add(s.backoff)
		if _, err := w.runtime.checked(ctx, PodCommand{Args: []string{"start", svc.ID}}); err != nil {
			return err
		}
		verified, err := w.runtime.inspect(ctx, svc.ID)
		if err != nil || !sameContainerOwnership(verified, fresh, state) {
			return fmt.Errorf("verify restarted Apple container %q", svc.ID)
		}
		latest = verified
		mutated = true
		return nil
	})
	return mutated, latest, err
}

func (w *appleWatch) mutate(ctx context.Context, podDir string, state engine.State, svc watchService, action func(context.Context, appleContainer) error) error {
	lock, err := engine.LockPod(podDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	current, err := engine.LoadState(podDir)
	if err != nil {
		return err
	}
	if current == nil || current.Pending != nil || current.Committed == nil ||
		current.Committed.ID != state.Committed.ID || watchStopped(w.dir) {
		return nil
	}
	desired, err := readDesired(w.dir)
	if err != nil {
		return err
	}
	if desired[svc.Name] != "running" {
		return nil
	}
	op, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	item, err := w.runtime.inspect(op, svc.ID)
	if err != nil {
		return err
	}
	if !belongsTo(item.Configuration.Labels, *current) || !containsGenerationContainer(current.Committed, item) {
		return fmt.Errorf("Apple watcher refused a container without journal ownership")
	}
	return action(op, item)
}

func parseVMExit(raw, id string, started time.Time) (int, bool) {
	if started.IsZero() || !validContainerID(id) {
		return 0, false
	}
	prefix := "info vminitd: id: " + id + ", status: "
	var code int
	var stamp time.Time
	for _, line := range strings.Split(raw, "\n") {
		ts, rest, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil || at.Before(started.Truncate(time.Second)) {
			continue
		}
		if strings.HasPrefix(rest, "info vminitd: id: "+id+" starting managed process") && !at.Before(stamp) {
			stamp = time.Time{}
		}
		status, ok := strings.CutPrefix(rest, prefix)
		if !ok {
			continue
		}
		status, ok = strings.CutSuffix(status, " managed process exit")
		if !ok {
			continue
		}
		value, err := strconv.Atoi(status)
		if err != nil || value < 0 || value > 255 || at.Before(stamp) {
			continue
		}
		stamp, code = at, value
	}
	return code, !stamp.IsZero()
}

func (w *appleWatch) syncHosts(ctx context.Context, podDir string, state engine.State, svc watchService, observed map[string]appleContainer) error {
	if len(svc.Depends) == 0 {
		return nil
	}
	// A missing producer is not a new address. Keep the last known
	// mapping until its replacement has reported a usable network.
	for _, upstream := range svc.Depends {
		if _, ok := observed[upstream]; !ok {
			return nil
		}
	}
	hosts, err := sharedHosts(PlannedService{Dependencies: svc.Depends, Networks: svc.Networks}, observed)
	if err != nil {
		return nil
	}
	for _, entry := range hosts {
		if !entry.IPv4.IsValid() || entry.IPv4 == netip.IPv4Unspecified() {
			return nil
		}
	}
	path := filepath.Join(w.dir, svc.Name, "hosts")
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	data := renderHosts(hosts)
	if string(old) == data {
		return nil
	}
	return w.mutate(ctx, podDir, state, svc, func(ctx context.Context, _ appleContainer) error {
		// The guest mounts this inode read-only. The host writes a
		// fixed-width replacement so the guest never sees truncation or
		// a partial record caused by rewriting multiple smaller chunks.
		if len(old) != len(data) {
			return fmt.Errorf("Apple hosts topology changed unexpectedly; refusing to alter its size")
		}
		f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
			return fmt.Errorf("Apple hosts snapshot did not match its staged inode shape")
		}
		n, err := f.WriteAt([]byte(data), 0)
		if err != nil || n != len(data) {
			return fmt.Errorf("write Apple hosts mapping: %w", err)
		}
		return f.Sync()
	})
}

func readDesired(dir string) (map[string]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, desiredStateFile))
	if err != nil {
		return nil, err
	}
	var desired map[string]string
	if err := json.Unmarshal(data, &desired); err != nil {
		return nil, err
	}
	for service, want := range desired {
		if !dnsName.MatchString(service) || (want != "running" && want != "stopped") {
			return nil, fmt.Errorf("invalid Apple desired state")
		}
	}
	return desired, nil
}

func disableWatchService(podDir string, gen *engine.Generation, service string) error {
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
	desired, err := readDesired(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, exists := desired[service]; !exists {
		return nil
	}
	desired[service] = "stopped"
	return writeJSON(filepath.Join(dir, desiredStateFile), desired)
}

func (d watchDefinition) initialDesired() map[string]string {
	return maps.Collect(func(yield func(string, string) bool) {
		for _, s := range d.Services {
			if !yield(s.Name, "running") {
				return
			}
		}
	})
}

func (d watchDefinition) manages(name string) bool {
	return slices.ContainsFunc(d.Services, func(s watchService) bool {
		rule, _ := parseRestart(s.Restart)
		return s.Name == name && (s.Health || rule.active())
	})
}
