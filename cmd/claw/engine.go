package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mostlydev/clawdapus/internal/describe"
	"github.com/mostlydev/clawdapus/internal/engine"
	enginedocker "github.com/mostlydev/clawdapus/internal/engine/docker"
)

var runtimeFlag string
var dockerRuntime engine.Backend = enginedocker.Backend{}

// composeRuntime retains the command injection used by the Compose compiler
// tests while the production backend uses the existing Docker CLI.
func composeRuntime() engine.PodBackend {
	return enginedocker.Backend{StreamCommand: runComposeDockerCommand}
}

func pullDockerImage(ref string) error {
	backend := enginedocker.Backend{StreamCommand: runInfraDockerCommand}
	return backend.ImagePull(context.Background(), ref, cliOutput())
}

func loadRuntimeDescriptorFromImage(imageRef, path string) (*describe.ServiceDescriptor, error) {
	return describe.LoadFromRuntimeImage(context.Background(), dockerRuntime, imageRef, path)
}

func cliOutput() engine.Streams {
	return engine.Streams{Stdout: os.Stdout, Stderr: os.Stderr}
}

func init() {
	rootCmd.PersistentFlags().StringVar(&runtimeFlag, "runtime", "", "Container runtime: auto, docker or apple (default: $"+engine.EnvVar+", then auto)")
}

var currentHost = func() engine.Host {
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
	return kind, nil
}

func requireImplemented(kind engine.Kind) error {
	if kind == engine.Apple {
		return fmt.Errorf("this command requires a Docker Compose pod; runtime %q does not support it. Use claw ps, logs, health, or down for an Apple pod", kind)
	}
	return nil
}

var applePreflight = func(ctx context.Context) []engine.Check {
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
		ctx := context.Background()
		ids, err := dockerRuntime.ListPodContainers(ctx, engine.PodRef{ArtifactPath: generatedPath}, engine.ContainerListOptions{All: true})
		if err != nil {
			return false, fmt.Errorf("docker compose ps: %w", err)
		}
		if len(ids) == 0 {
			return false, nil
		}
		// Compose matches containers by project name alone, and two pod
		// directories can share one. Each container must also say it was
		// created from this directory's generated file.
		format := `{{index .Config.Labels "` + composeWorkingDirLabel + `"}}` + "\t" + `{{index .Config.Labels "` + composeConfigFilesLabel + `"}}`
		out, err := enginedocker.OutputCLI(ctx, append([]string{"inspect", "--format", format}, ids...)...)
		if err != nil {
			return false, fmt.Errorf("docker inspect: %w", err)
		}
		return true, composeContainersBelongTo(podDir, generatedPath, strings.Split(strings.TrimSpace(string(out)), "\n"))
	}
}

const (
	composeWorkingDirLabel  = "com.docker.compose.project.working_dir"
	composeConfigFilesLabel = "com.docker.compose.project.config_files"
)

// composeContainersBelongTo checks "working_dir<TAB>config_files" label pairs,
// one per container, against the pod directory and its generated file. Any
// container from somewhere else is an error: its project name collides with
// this pod's, and acting on it would act on another pod.
func composeContainersBelongTo(podDir, generatedPath string, labelPairs []string) error {
	wantDir := canonicalPath(podDir)
	wantFile := canonicalPath(generatedPath)
	for _, pair := range labelPairs {
		workingDir, configFiles, _ := strings.Cut(pair, "\t")
		owned := canonicalPath(workingDir) == wantDir
		if owned {
			owned = false
			for _, file := range strings.Split(configFiles, ",") {
				if canonicalPath(file) == wantFile {
					owned = true
				}
			}
		}
		if !owned {
			return fmt.Errorf("a container in this Compose project was created from %q (%s), not from %s; another pod uses the same project name", strings.TrimSpace(workingDir), strings.TrimSpace(configFiles), wantFile)
		}
	}
	return nil
}

func canonicalPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return filepath.Clean(path)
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
