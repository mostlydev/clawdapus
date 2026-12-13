package apple

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
)

const (
	defaultAppleStopSeconds = 10
	// Cap graceful stop waits on Apple so driver defaults meant for Docker
	// scheduled turns (e.g. OpenClaw's 335s) do not stall `claw down` or block
	// Apple's container daemon when a guest ignores SIGTERM or is wedged.
	maxAppleStopSeconds = 30
)

var (
	appleStopBuffer         = 15 * time.Second
	appleCleanupStepTimeout = 15 * time.Second
)

type appleNetwork struct {
	ID            string `json:"id"`
	Configuration struct {
		Labels map[string]string `json:"labels"`
	} `json:"configuration"`
}

type appleVolume struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
}

func (r PodRuntime) networks(ctx context.Context) (map[string]appleNetwork, error) {
	out, err := r.checked(ctx, PodCommand{Args: []string{"network", "list", "--format", "json"}})
	if err != nil {
		return nil, err
	}
	var rows []appleNetwork
	if err := json.Unmarshal(out.Stdout, &rows); err != nil {
		return nil, fmt.Errorf("decode Apple container network list: %w", err)
	}
	values := make(map[string]appleNetwork, len(rows))
	for _, row := range rows {
		values[row.ID] = row
	}
	return values, nil
}

func (r PodRuntime) volumes(ctx context.Context) (map[string]appleVolume, error) {
	out, err := r.checked(ctx, PodCommand{Args: []string{"volume", "list", "--format", "json"}})
	if err != nil {
		return nil, err
	}
	var rows []appleVolume
	if err := json.Unmarshal(out.Stdout, &rows); err != nil {
		return nil, fmt.Errorf("decode Apple container volume list: %w", err)
	}
	values := make(map[string]appleVolume, len(rows))
	for _, row := range rows {
		values[row.Name] = row
	}
	return values, nil
}

func labelArgs(args []string, labels map[string]string) []string {
	for _, name := range slices.Sorted(maps.Keys(labels)) {
		args = append(args, "--label", name+"="+labels[name])
	}
	return args
}

func (r PodRuntime) podLock(ctx context.Context, ref engine.PodRef) (*engine.PodLock, func(), error) {
	dir, err := podArtifactDir(ref)
	if err != nil {
		return nil, nil, err
	}
	if r.Lock != nil {
		lockDir, err := filepath.EvalSymlinks(r.Lock.Dir())
		if err != nil || lockDir != dir {
			return nil, nil, fmt.Errorf("Apple pod transaction lock does not match the artifact directory")
		}
		return r.Lock, func() {}, nil
	}
	lock, err := engine.WaitPodLock(ctx, dir)
	if err != nil {
		return nil, nil, err
	}
	return lock, func() { _ = lock.Close() }, nil
}

func podArtifactDir(ref engine.PodRef) (string, error) {
	if !filepath.IsAbs(ref.ArtifactPath) || filepath.Base(ref.ArtifactPath) != PodArtifactName {
		return "", fmt.Errorf("an absolute Apple pod artifact path is required")
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(ref.ArtifactPath))
	if err != nil {
		return "", fmt.Errorf("resolve Apple pod directory: %w", err)
	}
	return dir, nil
}

func loadPodState(ref engine.PodRef) (*engine.State, error) {
	dir, err := podArtifactDir(ref)
	if err != nil {
		return nil, err
	}
	state, err := engine.LoadState(dir)
	if err != nil {
		return nil, err
	}
	if state == nil {
		return nil, fmt.Errorf("no Apple pod journal; run 'claw up -d' first")
	}
	if err := checkPodState(dir, *state); err != nil {
		return nil, err
	}
	return state, nil
}

func checkPodState(dir string, state engine.State) error {
	sourceDir := filepath.Dir(state.PodPath)
	if state.Runtime != engine.Apple || !filepath.IsAbs(state.PodPath) ||
		sourceDir != dir || state.PodID != engine.PodID(state.PodName, state.PodPath) {
		return fmt.Errorf("Apple pod journal does not match this pod directory")
	}
	return nil
}

func (r PodRuntime) ListPodContainers(ctx context.Context, ref engine.PodRef, opts engine.ContainerListOptions) ([]string, error) {
	state, err := loadPodState(ref)
	if err != nil {
		return nil, err
	}
	items, err := r.observedPodContainers(ctx, *state, opts)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.Configuration.ID)
	}
	return ids, nil
}

func (r PodRuntime) Logs(ctx context.Context, ref engine.PodRef, opts engine.LogOptions) error {
	ids, err := r.ListPodContainers(ctx, ref, engine.ContainerListOptions{All: true, Services: opts.Services})
	if err != nil {
		return err
	}
	if len(ids) == 0 && len(opts.Services) > 0 {
		return fmt.Errorf("no matching Apple pod services")
	}
	if opts.Follow && len(ids) != 1 {
		return fmt.Errorf("Apple log streaming requires one service name")
	}
	for _, id := range ids {
		if !validContainerID(id) {
			return fmt.Errorf("invalid Apple container ID")
		}
		args := []string{"logs"}
		if opts.Follow {
			args = append(args, "--follow")
		}
		if _, err := r.checked(ctx, PodCommand{Args: append(args, id), Streams: opts.Streams}); err != nil {
			return err
		}
	}
	return nil
}

func (r PodRuntime) StopAndVerifyGone(ctx context.Context, ref engine.PodRef, service string, streams engine.Streams) error {
	lock, unlock, err := r.podLock(ctx, ref)
	if err != nil {
		return err
	}
	defer unlock()
	state, err := loadPodState(ref)
	if err != nil {
		return err
	}
	items, err := r.observedPodContainers(ctx, *state, engine.ContainerListOptions{All: true, Services: []string{service}})
	if err != nil {
		return err
	}

	if !dnsName.MatchString(service) {
		return fmt.Errorf("invalid Apple service name")
	}
	for _, gen := range []*engine.Generation{state.Pending, state.Committed} {
		if err := disableWatchService(lock.Dir(), gen, service); err != nil {
			return err
		}
	}
	for _, item := range items {
		if !containsGenerationContainer(state.Pending, item) && !containsGenerationContainer(state.Committed, item) {
			return fmt.Errorf("cannot prove Apple service belongs to a journaled generation")
		}
		if err := r.removeOwnedContainer(ctx, *state, item, streams); err != nil {
			return err
		}
	}
	return nil
}

func (r PodRuntime) removeOwnedContainer(ctx context.Context, state engine.State, item appleContainer, streams engine.Streams) error {
	id := item.Configuration.ID
	if !validContainerID(id) || !belongsTo(item.Configuration.Labels, state) {
		return fmt.Errorf("refusing to remove unowned Apple container %q", id)
	}
	// Always recheck the stable name before stopping. A failed stop is not
	// proof of a stopped container, so inspect again before escalating.
	inspectCtx, cancelInspect := context.WithTimeout(ctx, appleCleanupStepTimeout)
	fresh, err := r.inspect(inspectCtx, id)
	cancelInspect()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return appleUnresponsiveContainerError(id, "inspect", err)
		}
		return fmt.Errorf("could not verify ownership of Apple container %q before removal", id)
	}
	if !sameContainerOwnership(fresh, item, state) {
		return fmt.Errorf("could not verify ownership of Apple container %q before removal", id)
	}
	forceDeleted := false
	if fresh.Status.State == "running" || fresh.Status.State == "stopping" {
		stopSeconds := appleStopSeconds(fresh.Configuration.Labels[stopTimeLabel])
		delay := strconv.FormatUint(stopSeconds, 10)
		stopTimeout := time.Duration(stopSeconds)*time.Second + appleStopBuffer
		stopCtx, cancelStop := context.WithTimeout(ctx, stopTimeout)
		_, stopErr := r.checked(stopCtx, PodCommand{Args: []string{"stop", "--time", delay, id}, Streams: streams})
		cancelStop()
		if stopErr != nil {
			recheckCtx, cancelRecheck := context.WithTimeout(ctx, appleCleanupStepTimeout)
			fresh, checkErr := r.inspect(recheckCtx, id)
			cancelRecheck()
			if checkErr != nil {
				if errors.Is(checkErr, context.DeadlineExceeded) && ctx.Err() == nil {
					return appleUnresponsiveContainerError(id, fmt.Sprintf("stop (%ds) and follow-up inspect", stopSeconds), stopErr)
				}
				return errors.Join(stopErr, fmt.Errorf("could not verify Apple container %q before kill", id))
			}
			if !sameContainerOwnership(fresh, item, state) {
				return errors.Join(stopErr, fmt.Errorf("could not verify Apple container %q before kill", id))
			}
			if fresh.Status.State == "running" || fresh.Status.State == "stopping" {
				killCtx, cancelKill := context.WithTimeout(ctx, appleCleanupStepTimeout)
				_, killErr := r.checked(killCtx, PodCommand{Args: []string{"kill", "--signal", "KILL", id}, Streams: streams})
				cancelKill()
				if killErr != nil {
					preForceCtx, cancelPreForce := context.WithTimeout(ctx, appleCleanupStepTimeout)
					fresh, preForceErr := r.inspect(preForceCtx, id)
					cancelPreForce()
					if preForceErr != nil {
						if errors.Is(preForceErr, context.DeadlineExceeded) && ctx.Err() == nil {
							return appleUnresponsiveContainerError(id, fmt.Sprintf("stop (%ds), kill, and follow-up inspect", stopSeconds), errors.Join(stopErr, killErr, preForceErr))
						}
						return errors.Join(stopErr, killErr, fmt.Errorf("could not verify Apple container %q before force-delete", id))
					}
					if !sameContainerOwnership(fresh, item, state) {
						return errors.Join(stopErr, killErr, fmt.Errorf("refusing to force-delete Apple container %q: ownership changed after kill", id))
					}
					if fresh.Status.State == "running" || fresh.Status.State == "stopping" {
						forceCtx, cancelForce := context.WithTimeout(ctx, appleCleanupStepTimeout)
						_, forceErr := r.checked(forceCtx, PodCommand{Args: []string{"delete", "--force", id}, Streams: streams})
						cancelForce()
						if forceErr != nil {
							if (errors.Is(stopErr, context.DeadlineExceeded) || errors.Is(killErr, context.DeadlineExceeded) || errors.Is(forceErr, context.DeadlineExceeded)) && ctx.Err() == nil {
								return appleUnresponsiveContainerError(id, fmt.Sprintf("stop (%ds), kill, and force-delete", stopSeconds), errors.Join(stopErr, killErr, forceErr))
							}
							return errors.Join(stopErr, killErr, forceErr)
						}
						forceDeleted = true
					}
				}
			}
		}
	}
	if !forceDeleted {
		delCtx, cancelDel := context.WithTimeout(ctx, appleCleanupStepTimeout)
		_, err := r.checked(delCtx, PodCommand{Args: []string{"delete", id}, Streams: streams})
		cancelDel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return appleUnresponsiveContainerError(id, "delete", err)
			}
			return err
		}
	}
	// A failed inspect alone cannot distinguish "not found" from a dead
	// service. A successful inventory that no longer contains the ID can.
	listCtx, cancelList := context.WithTimeout(ctx, appleCleanupStepTimeout)
	items, err := r.list(listCtx)
	cancelList()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return appleUnresponsiveContainerError(id, "list verification", err)
		}
		return fmt.Errorf("verify Apple container %q removal: %w", id, err)
	}
	for _, item := range items {
		if item.Configuration.ID == id {
			return fmt.Errorf("Apple container %q is still present after deletion", id)
		}
	}
	return nil
}

func appleStopSeconds(raw string) uint64 {
	seconds, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || seconds > 86400 {
		return defaultAppleStopSeconds
	}
	if seconds > maxAppleStopSeconds {
		return maxAppleStopSeconds
	}
	return seconds
}

func appleUnresponsiveContainerError(id, phase string, cause error) error {
	return fmt.Errorf(
		"Apple container %q did not respond during %s (%w); the guest VM may be wedged. "+
			"Retry with 'container delete --force %s', or stop the stuck container-runtime-linux process for %s "+
			"(or restart Apple's container service with 'container system stop && container system start') before re-running 'claw down'",
		id, phase, cause, id, id,
	)
}

func removeArtifact(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func sameContainerOwnership(fresh, observed appleContainer, state engine.State) bool {
	return fresh.Configuration.ID == observed.Configuration.ID && belongsTo(fresh.Configuration.Labels, state) &&
		fresh.Configuration.Labels[generationLabel] == observed.Configuration.Labels[generationLabel] &&
		fresh.Configuration.Labels[serviceLabel] == observed.Configuration.Labels[serviceLabel] &&
		fresh.Configuration.Labels[specHashLabel] == observed.Configuration.Labels[specHashLabel]
}

// StatusRow contains only operator-facing identity, state and IP information.
type StatusRow struct {
	Service string
	ID      string
	State   string
	IPv4    []string
}

func (r PodRuntime) Status(ctx context.Context, ref engine.PodRef) ([]StatusRow, error) {
	state, err := loadPodState(ref)
	if err != nil {
		return nil, err
	}
	items, err := r.observedPodContainers(ctx, *state, engine.ContainerListOptions{All: true})
	if err != nil {
		return nil, err
	}
	var rows []StatusRow
	seen := map[string]bool{}
	for _, item := range items {
		row := StatusRow{Service: item.Configuration.Labels[serviceLabel], ID: item.Configuration.ID, State: item.Status.State}
		for _, attachment := range item.Status.Networks {
			if ip, err := attachment.ip(); err == nil {
				row.IPv4 = append(row.IPv4, ip.String())
			}
		}
		rows = append(rows, row)
		seen[row.ID] = true
	}
	if state.Pending != nil {
		for _, gen := range []*engine.Generation{state.Pending, state.Committed} {
			if gen == nil {
				continue
			}
			for _, record := range gen.Containers {
				if seen[record.ID] {
					continue
				}
				seen[record.ID] = true
				rows = append(rows, StatusRow{Service: record.Service, ID: record.ID, State: "not present (incomplete apply)"})
			}
		}
	}
	return rows, nil
}
