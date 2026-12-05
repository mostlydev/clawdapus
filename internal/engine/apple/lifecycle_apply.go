package apple

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
)

var _ engine.PodBackend = PodRuntime{}

type inventory struct {
	containers map[string]appleContainer
	networks   map[string]appleNetwork
	volumes    map[string]appleVolume
}

func (r PodRuntime) inventory(ctx context.Context, includeVolumes bool) (inventory, error) {
	items, err := r.list(ctx)
	if err != nil {
		return inventory{}, err
	}
	networks, err := r.networks(ctx)
	if err != nil {
		return inventory{}, err
	}
	out := inventory{containers: make(map[string]appleContainer), networks: networks}
	for _, item := range items {
		id := item.Configuration.ID
		if !validContainerID(id) {
			return inventory{}, fmt.Errorf("invalid container identity in Apple inventory")
		}
		if _, exists := out.containers[id]; exists {
			return inventory{}, fmt.Errorf("duplicate container identity in Apple inventory")
		}
		out.containers[id] = item
	}
	if includeVolumes {
		out.volumes, err = r.volumes(ctx)
	}
	return out, err
}

func (i inventory) check(state engine.State, generation *engine.Generation) error {
	if generation == nil {
		return nil
	}
	if !validGenerationID(generation.ID) {
		return fmt.Errorf("invalid generation identity in Apple journal")
	}
	for _, record := range generation.Containers {
		if !dnsName.MatchString(record.Service) || record.ID != resourceID(state.PodID, "service", record.Service) {
			return fmt.Errorf("invalid Apple journal container identity")
		}
		if obj, exists := i.containers[record.ID]; exists &&
			(!belongsTo(obj.Configuration.Labels, state) || obj.Configuration.Labels[serviceLabel] != record.Service) {
			return fmt.Errorf("Apple container name %q is occupied by another resource; refusing to mutate the pod", record.ID)
		}
	}
	for _, name := range generation.Networks {
		if !validContainerID(name) {
			return fmt.Errorf("invalid Apple journal network identity")
		}
		if obj, exists := i.networks[name]; exists && !belongsTo(obj.Configuration.Labels, state) {
			return fmt.Errorf("Apple network name %q is occupied by another resource; refusing to mutate the pod", name)
		}
	}
	return nil
}

func validGenerationID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16
}

func newGeneration(p *PodPlan) (*engine.Generation, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	gen := &engine.Generation{ID: hex.EncodeToString(id[:])}
	for _, network := range p.Networks {
		gen.Networks = append(gen.Networks, network.ID)
	}
	for _, service := range p.Services {
		gen.Containers = append(gen.Containers, engine.GenerationContainer{ID: service.ID, Service: service.Name, State: "not_observed"})
	}
	return gen, nil
}

func (r PodRuntime) ApplyPod(ctx context.Context, ref engine.PodRef, opts engine.ApplyOptions) error {
	if !opts.Detached || len(opts.Services) != 0 {
		return fmt.Errorf("Apple runtime requires a detached whole-pod apply ('claw up -d')")
	}
	if r.Plan == nil || r.ResolveImages == nil {
		return fmt.Errorf("Apple pod apply requires a validated plan and image resolver")
	}
	lock, release, err := r.podLock(ctx, ref)
	if err != nil {
		return err
	}
	defer release()
	dir, err := podArtifactDir(ref)
	if err != nil {
		return err
	}
	state := r.Plan.state
	if err := checkPodState(dir, state); err != nil {
		return err
	}
	prior, err := engine.LoadState(dir)
	if err != nil {
		return err
	}
	if prior != nil {
		if prior.Runtime != engine.Apple || prior.PodID != state.PodID || prior.PodPath != state.PodPath {
			return fmt.Errorf("Apple plan does not match the existing pod journal; run 'claw down' first")
		}
		if prior.Pending != nil {
			return fmt.Errorf("Apple pod has an interrupted or degraded generation; run 'claw down' before applying again")
		}
		state.Committed = prior.Committed
	}

	images := make(map[string]ResolvedPodImage)
	for _, service := range r.Plan.Services {
		if images[service.Image].ID != "" {
			continue
		}
		ref, err := r.ResolveImages(ctx, service.Image)
		if err != nil {
			return fmt.Errorf("service %q image: %w", service.Name, err)
		}
		if ref.Reference == "" || ref.Reference[0] == '-' || ref.ID == "" {
			return fmt.Errorf("service %q image resolver returned an empty reference", service.Name)
		}
		images[service.Image] = ref
	}
	next, err := newGeneration(r.Plan)
	if err != nil {
		return err
	}
	def, probes, watch, err := buildWatchDefinition(r.Plan, next.ID)
	if err != nil {
		return err
	}
	watch = watch && r.StartWatcher != nil
	artifact, err := json.MarshalIndent(r.Plan, "", "  ")
	if err != nil {
		return err
	}
	fingerprint := sha256.Sum256(artifact)
	next.ArtifactHash = hex.EncodeToString(fingerprint[:])

	observed, err := r.inventory(ctx, len(r.Plan.Volumes) != 0)
	if err != nil {
		return err
	}
	if err := observed.check(state, state.Committed); err != nil {
		return err
	}
	if err := observed.check(state, next); err != nil {
		return err
	}
	for _, volume := range r.Plan.Volumes {
		if obj, exists := observed.volumes[volume.ID]; exists && !belongsTo(obj.Labels, state) {
			return fmt.Errorf("Apple volume name %q is occupied by another resource; refusing to mutate the pod", volume.ID)
		}
	}
	for _, record := range next.Containers {
		if item, found := observed.containers[record.ID]; found && !containsGenerationContainer(state.Committed, item) {
			return fmt.Errorf("Apple container %q has no matching committed generation; refusing to adopt it", record.ID)
		}
	}
	state.Pending = next
	if err := lock.Write(state); err != nil {
		return err
	}
	if err := stopWatcher(ctx, dir, state.Committed); err != nil {
		return fmt.Errorf("Apple watcher could not be stopped. Teardown was not started: %w", err)
	}
	if err := r.applyGeneration(ctx, dir, state, observed, images, opts.Streams); err != nil {
		return r.failGeneration(ctx, lock, state, err, opts.Streams)
	}
	if watch {
		root, err := generationDir(dir, next.ID, false)
		if err == nil {
			err = writeJSON(filepath.Join(root, watchSpecFile), def)
		}
		if err == nil {
			err = writeJSON(filepath.Join(root, desiredStateFile), def.initialDesired())
		}
		if err == nil {
			err = r.StartWatcher(ctx, dir, next.ID, probes)
		}
		if err != nil {
			return r.failGeneration(ctx, lock, state, fmt.Errorf("start Apple health/restart monitor: %w", err), opts.Streams)
		}
	}
	if err := writeArtifact(filepath.Join(dir, PodArtifactName), append(artifact, '\n')); err != nil {
		return r.failGeneration(ctx, lock, state, err, opts.Streams)
	}
	old := state.Committed
	final := state
	final.Committed, final.Pending = next, nil
	if err := lock.Write(final); err != nil {
		// Rename may have succeeded even if syncing the directory failed.
		// Do not tear down a possibly committed generation.
		return fmt.Errorf("Apple containers started but committing the journal could not be verified; check 'claw ps' and run 'claw down' before retrying: %w", err)
	}
	if old != nil {
		if err := removeGenerationDir(dir, old.ID); err != nil {
			return fmt.Errorf("Apple pod committed, but old generation files could not be cleaned up: %w", err)
		}
	}
	return nil
}

func containsGenerationContainer(gen *engine.Generation, item appleContainer) bool {
	if gen == nil || item.Configuration.Labels[generationLabel] != gen.ID {
		return false
	}
	for _, record := range gen.Containers {
		if record.ID == item.Configuration.ID && record.Service == item.Configuration.Labels[serviceLabel] {
			return true
		}
	}
	return false
}

func (r PodRuntime) applyGeneration(ctx context.Context, dir string, state engine.State, observed inventory, images map[string]ResolvedPodImage, streams engine.Streams) error {
	next := state.Pending
	if old := state.Committed; old != nil {
		// Recreate Apple services in v1. Stop consumers before producers.
		for p := len(old.Containers) - 1; p >= 0; p-- {
			if item, exists := observed.containers[old.Containers[p].ID]; exists {
				if !containsGenerationContainer(old, item) {
					return fmt.Errorf("Apple container %q generation changed", old.Containers[p].ID)
				}
				if err := r.removeOwnedContainer(ctx, state, item, streams); err != nil {
					return err
				}
			}
		}
		for _, name := range old.Networks {
			if !slices.Contains(next.Networks, name) {
				if err := r.removeNetwork(ctx, state, name); err != nil {
					return err
				}
			}
		}
	}
	for _, network := range r.Plan.Networks {
		if _, exists := observed.networks[network.ID]; !exists {
			labels := podLabels(state)
			labels[generationLabel] = next.ID
			args := append(labelArgs([]string{"network", "create"}, labels), network.ID)
			if _, err := r.checked(ctx, PodCommand{Args: args}); err != nil {
				return fmt.Errorf("create Apple network %q: %w", network.Name, err)
			}
		}
	}
	for _, volume := range r.Plan.Volumes {
		if _, exists := observed.volumes[volume.ID]; !exists {
			labels := podLabels(state)
			labels[generationLabel] = next.ID
			args := append(labelArgs([]string{"volume", "create"}, labels), volume.ID)
			if _, err := r.checked(ctx, PodCommand{Args: args}); err != nil {
				return fmt.Errorf("create Apple volume %q: %w", volume.Name, err)
			}
		}
	}
	started := make(map[string]appleContainer)
	root, err := generationDir(dir, next.ID, true)
	if err != nil {
		return err
	}
	for i, service := range r.Plan.Services {
		container, err := r.startService(ctx, root, state, service, images[service.Image], started, streams)
		if err != nil {
			return fmt.Errorf("Apple service %q: %w", service.Name, err)
		}
		started[service.Name] = container
		next.Containers[i].State = "running"
	}
	return nil
}

func (r PodRuntime) failGeneration(ctx context.Context, lock *engine.PodLock, state engine.State, cause error, streams engine.Streams) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	var failures []error
	if err := stopWatcher(cleanup, lock.Dir(), state.Pending); err != nil {
		failures = append(failures, err)
	}
	for i := len(state.Pending.Containers) - 1; i >= 0; i-- {
		record := state.Pending.Containers[i]
		items, err := r.list(cleanup)
		if err != nil {
			failures = append(failures, err)
			break
		}
		for _, item := range items {
			if item.Configuration.ID != record.ID || !belongsTo(item.Configuration.Labels, state) || !containsGenerationContainer(state.Pending, item) {
				continue
			}
			if err := r.removeOwnedContainer(cleanup, state, item, streams); err != nil {
				failures = append(failures, err)
			}
		}
	}
	state.Pending.Degraded = true
	items, err := r.list(cleanup)
	if err != nil {
		failures = append(failures, err)
	}
	for _, gen := range []*engine.Generation{state.Pending, state.Committed} {
		if gen == nil {
			continue
		}
		for i := range gen.Containers {
			record := &gen.Containers[i]
			record.State = "not_observed"
			if err == nil {
				record.State = "absent"
			}
			for _, item := range items {
				if item.Configuration.ID == record.ID && belongsTo(item.Configuration.Labels, state) && containsGenerationContainer(gen, item) {
					record.State = item.Status.State
				}
			}
		}
	}
	if err := lock.Write(state); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(fmt.Errorf("Apple apply failed; the pod may be degraded and was not rolled back. Run 'claw down' before retrying: %w", cause), errors.Join(failures...))
}
