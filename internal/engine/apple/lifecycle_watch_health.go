package apple

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
)

const monitorStopped = "monitor-stopped"
const monitorStoppedDetail = "health monitor not running or its status is stale"

func observeWatchHealth(item appleContainer, info *engine.ContainerInfo) {
	if info.State == nil {
		return
	}
	labels := item.Configuration.Labels
	path := labels[podPathLabel]
	gen := labels[generationLabel]
	if !filepath.IsAbs(path) || !validGenerationID(gen) || labels[managedLabel] != "clawdapus" {
		return
	}
	ownerDir := filepath.Dir(path)
	state, err := engine.LoadState(ownerDir)
	if err != nil || state == nil || checkPodState(ownerDir, *state) != nil ||
		!belongsTo(labels, *state) || !containsGenerationContainer(state.Committed, item) {
		return
	}
	dir, err := generationDir(ownerDir, gen, false)
	if err != nil {
		return
	}
	def, err := loadWatchDefinition(dir)
	if err != nil || def.Generation != gen || !def.manages(labels[serviceLabel]) {
		return
	}
	info.State.HealthStatus, info.State.HealthDetail = healthFromWatcher(dir, labels[serviceLabel], time.Now(), info.State.Running)
}

func healthFromWatcher(dir, svc string, now time.Time, running bool) (string, string) {
	held, err := watcherHoldsLease(dir)
	if err != nil || !held || watchStopped(dir) {
		return monitorStopped, monitorStoppedDetail
	}
	b, err := os.ReadFile(filepath.Join(dir, watchHealthFile))
	if os.IsNotExist(err) && running {
		return "starting", "waiting for first Apple health sample"
	}
	if err != nil {
		return monitorStopped, monitorStoppedDetail
	}
	var snapshot healthSnapshot
	if err := json.Unmarshal(b, &snapshot); err != nil {
		return monitorStopped, monitorStoppedDetail
	}
	h, found := snapshot.Services[svc]
	if !found || h.FreshFor <= 0 || snapshot.UpdatedAt.IsZero() ||
		now.Sub(snapshot.UpdatedAt) > h.FreshFor || snapshot.UpdatedAt.Sub(now) > time.Second {
		return monitorStopped, monitorStoppedDetail
	}
	if h.Status == "not-running" && running {
		return "starting", "waiting for current Apple health sample"
	}
	if !running && h.Status != "not-running" {
		return "not-running", "Apple container is not running"
	}
	return h.Status, h.Detail
}

// PodMonitorHealth reports a missing watcher without inspecting unrelated
// containers, so both ps and doctor can surface the condition promptly.
func PodMonitorHealth(podDir string) (needed, healthy bool) {
	dir, err := filepath.EvalSymlinks(podDir)
	if err != nil {
		return false, false
	}
	state, err := engine.LoadState(dir)
	if err != nil || state == nil || state.Committed == nil || checkPodState(dir, *state) != nil {
		return false, false
	}
	genDir, err := generationDir(dir, state.Committed.ID, false)
	if err != nil {
		return false, false
	}
	def, err := loadWatchDefinition(genDir)
	if err != nil || def.Generation != state.Committed.ID {
		return false, false
	}
	for _, svc := range def.Services {
		if !def.manages(svc.Name) {
			continue
		}
		needed = true
		status, _ := healthFromWatcher(genDir, svc.Name, time.Now(), true)
		if status == monitorStopped {
			return true, false
		}
	}
	return needed, needed
}

func (r PodRuntime) probe(ctx context.Context, id string, args []string) (int, error) {
	if !validContainerID(id) || len(args) == 0 {
		return -1, fmt.Errorf("invalid Apple healthcheck")
	}
	result, err := r.invoke(ctx, PodCommand{
		Args:    append([]string{"exec", id}, args...),
		Streams: engine.Streams{Stdout: io.Discard, Stderr: io.Discard},
	})
	return result.ExitCode, err
}
