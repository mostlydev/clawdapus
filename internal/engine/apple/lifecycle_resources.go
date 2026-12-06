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

	"github.com/mostlydev/clawdapus/internal/engine"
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
		return nil, fmt.Errorf("no Apple pod journal; run 'claw up --runtime apple -d' first")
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
	fresh, err := r.inspect(ctx, id)
	if err != nil || !sameContainerOwnership(fresh, item, state) {
		return fmt.Errorf("could not verify ownership of Apple container %q before removal", id)
	}
	if fresh.Status.State == "running" || fresh.Status.State == "stopping" {

		delay := fresh.Configuration.Labels[stopTimeLabel]
		if seconds, err := strconv.ParseUint(delay, 10, 32); err != nil || seconds > 86400 {
			delay = "10"
		}
		_, err := r.checked(ctx, PodCommand{Args: []string{"stop", "--time", delay, id}, Streams: streams})
		if err != nil {
			fresh, checkErr := r.inspect(ctx, id)
			if checkErr != nil || !sameContainerOwnership(fresh, item, state) {
				return errors.Join(err, fmt.Errorf("could not verify Apple container %q before kill", id))
			}
			if fresh.Status.State == "running" || fresh.Status.State == "stopping" {
				if _, killErr := r.checked(ctx, PodCommand{Args: []string{"kill", "--signal", "KILL", id}, Streams: streams}); killErr != nil {
					return errors.Join(err, killErr)
				}
			}
		}
	}
	if _, err := r.checked(ctx, PodCommand{Args: []string{"delete", id}, Streams: streams}); err != nil {
		return err
	}
	// A failed inspect alone cannot distinguish "not found" from a dead
	// service. A successful inventory that no longer contains the ID can.
	items, err := r.list(ctx)
	if err != nil {
		return fmt.Errorf("verify Apple container %q removal: %w", id, err)
	}
	for _, item := range items {
		if item.Configuration.ID == id {
			return fmt.Errorf("Apple container %q is still present after deletion", id)
		}
	}
	return nil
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
