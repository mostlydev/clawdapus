package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/engine/apple"
)

func lifecyclePodFile() (string, error) {
	path := composePodFile
	if path == "" {
		path = "claw-pod.yml"
	}
	return filepath.Abs(path)
}

func lifecycleRuntime(podDir string) (engine.Kind, error) {
	sel, err := selectedRuntime()
	if err != nil {
		return "", err
	}
	return engine.ResolveRunning(podDir, sel, podOwnershipProbe(podDir))
}

// appleLifecycleRef returns false for Docker to preserve the existing Compose
// staleness diagnostics and Docker command paths.
func appleLifecycleRef(ctx context.Context, allowStale bool) (engine.PodRef, bool, error) {
	path, err := lifecyclePodFile()
	if err != nil {
		return engine.PodRef{}, false, err
	}
	return appleLifecycleRefFor(ctx, path, allowStale)
}

func appleLifecycleRefFor(ctx context.Context, source string, allowStale bool) (engine.PodRef, bool, error) {
	dir := filepath.Dir(source)
	kind, err := lifecycleRuntime(dir)
	if err != nil || kind != engine.Apple {
		return engine.PodRef{}, false, err
	}
	ref := engine.PodRef{ArtifactPath: filepath.Join(dir, apple.PodArtifactName)}
	state, err := engine.LoadState(dir)
	if err != nil {
		return ref, true, err
	}
	if state == nil {
		return ref, true, fmt.Errorf("no active Apple pod at %s; run 'claw up --runtime apple -d' first", dir)
	}
	if composePodFile != "" && canonicalPath(source) != state.PodPath {
		return ref, true, fmt.Errorf("Apple pod journal belongs to %q, not the requested file", state.PodPath)
	}
	if !allowStale && state.Pending == nil {
		info, err := os.Stat(ref.ArtifactPath)
		if err != nil {
			return ref, true, fmt.Errorf("cannot read active Apple pod artifact: %w", err)
		}
		if p, err := os.Stat(state.PodPath); err == nil && p.ModTime().After(info.ModTime()) {
			return ref, true, fmt.Errorf("pod file is newer than %s; run 'claw up -d' to regenerate", apple.PodArtifactName)
		}
	}
	return ref, true, engine.FirstFailure(kind, applePreflight(ctx))
}

func showApplePodStatus(ctx context.Context, ref engine.PodRef) error {

	if needed, healthy := appleMonitorHealth(filepath.Dir(ref.ArtifactPath)); needed && !healthy {
		fmt.Fprintln(os.Stderr, "[claw] warning: Apple health/restart monitor is not running or its status is stale; re-run 'claw up -d'")
	}
	rows, err := (apple.PodRuntime{}).Status(ctx, ref)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SERVICE\tCONTAINER\tSTATE\tVM IPv4")
	for _, row := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", row.Service, row.ID, row.State, strings.Join(row.IPv4, ", "))
	}
	return w.Flush()
}

func appleMonitorHealth(dir string) (bool, bool) { return apple.PodMonitorHealth(dir) }
