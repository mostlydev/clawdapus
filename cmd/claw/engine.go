package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mostlydev/clawdapus/internal/engine"
)

var runtimeFlag string

func init() {
	rootCmd.PersistentFlags().StringVar(&runtimeFlag, "runtime", "", "Container runtime: auto, docker or apple (default: $"+engine.EnvVar+", then auto)")
}

func currentHost() engine.Host {
	return engine.Host{OS: runtime.GOOS, Arch: runtime.GOARCH}
}

func selectedRuntime() (engine.Selection, error) {
	return engine.Select(runtimeFlag, os.Getenv(engine.EnvVar), currentHost())
}

// requireRunningRuntime gates a command that acts on an existing pod. Every
// such command drives Docker Compose, so a pod recorded on another runtime
// is refused instead of being looked for where it is not.
func requireRunningRuntime(podDir string) error {
	sel, err := selectedRuntime()
	if err != nil {
		return err
	}
	kind, err := engine.ResolveRunning(podDir, sel, podOwnershipProbe(podDir))
	if err != nil {
		return err
	}
	return requireImplemented(kind)
}

// requireUpRuntime resolves the runtime `claw up` applies the pod on.
func requireUpRuntime(podDir string) (engine.Kind, error) {
	sel, err := selectedRuntime()
	if err != nil {
		return "", err
	}
	kind, err := engine.ResolveUp(podDir, sel, podOwnershipProbe(podDir))
	if err != nil {
		return "", err
	}
	if kind == engine.Apple {
		if err := engine.FirstFailure(kind, applePreflight(context.Background())); err != nil {
			return "", err
		}
	}
	return kind, requireImplemented(kind)
}

func requireImplemented(kind engine.Kind) error {
	if kind == engine.Apple {
		return fmt.Errorf("runtime %q cannot run pods in this version of claw yet; use --runtime docker", kind)
	}
	return nil
}

func applePreflight(ctx context.Context) []engine.Check {
	host := engine.AppleHost{Host: currentHost()}
	if host.OS == "darwin" {
		if out, err := exec.CommandContext(ctx, "sw_vers", "-productVersion").Output(); err == nil {
			host.MacOSVersion = strings.TrimSpace(string(out))
		}
	}
	return engine.PreflightApple(ctx, engine.ExecRunner{}, host)
}

// podOwnershipProbe reports whether a runtime holds containers for the pod in
// podDir. It is consulted only to recover from an unreadable journal.
func podOwnershipProbe(podDir string) engine.OwnershipProbe {
	return func(kind engine.Kind) (bool, error) {
		if kind != engine.Docker {
			return false, nil
		}
		generatedPath := filepath.Join(podDir, engine.ComposeArtifactName)
		if _, err := os.Stat(generatedPath); err != nil {
			return false, nil
		}
		out, err := exec.Command("docker", "compose", "-f", generatedPath, "ps", "-a", "-q").Output()
		if err != nil {
			return false, fmt.Errorf("docker compose ps: %w", err)
		}
		return strings.TrimSpace(string(out)) != "", nil
	}
}

// recordPodRuntime journals the runtime before the first change to it, so a
// pod that is only partly up can still be found and taken down.
func recordPodRuntime(kind engine.Kind, podName, podFile, podDir string) error {
	state, err := engine.NewState(kind, podName, podFile)
	if err != nil {
		return err
	}
	if err := engine.WriteState(podDir, state); err != nil {
		return fmt.Errorf("record pod runtime: %w", err)
	}
	return nil
}
