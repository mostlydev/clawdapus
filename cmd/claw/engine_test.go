package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mostlydev/clawdapus/internal/engine"
)

func journalPod(t *testing.T, dir string, kind engine.Kind) {
	t.Helper()
	if err := recordPodRuntime(kind, "desk", filepath.Join(dir, "claw-pod.yml"), dir); err != nil {
		t.Fatal(err)
	}
}

func setRuntimeFlag(t *testing.T, value string) {
	t.Helper()
	previous := runtimeFlag
	runtimeFlag = value
	t.Cleanup(func() { runtimeFlag = previous })
	t.Setenv(engine.EnvVar, "")
}

// Docker-only commands refuse an Apple pod before asking Docker about it.
func TestComposeResolverRefusesAPodOnAnotherRuntime(t *testing.T) {
	dir := t.TempDir()
	podFile := filepath.Join(dir, "claw-pod.yml")
	for _, name := range []string{"claw-pod.yml", "compose.generated.yml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("services: {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	previous := composePodFile
	composePodFile = podFile
	t.Cleanup(func() { composePodFile = previous })

	setRuntimeFlag(t, "")
	journalPod(t, dir, engine.Docker)
	if _, err := resolveComposeGeneratedPath(); err != nil {
		t.Fatalf("docker pod, no override: %v", err)
	}

	setRuntimeFlag(t, "apple")
	if _, err := resolveComposeGeneratedPath(); err == nil || !strings.Contains(err.Error(), `brought up on runtime "docker"`) {
		t.Fatalf("docker pod, apple override: got %v", err)
	}

	setRuntimeFlag(t, "")
	journalPod(t, dir, engine.Apple)
	if _, err := resolveComposeGeneratedPath(); err == nil || !strings.Contains(err.Error(), "requires a Docker Compose pod") {
		t.Fatalf("apple pod: got %v", err)
	}
}

func setCurrentHost(t *testing.T, host engine.Host) {
	t.Helper()
	previous := currentHost
	currentHost = func() engine.Host { return host }
	t.Cleanup(func() { currentHost = previous })
}

func setApplePreflight(t *testing.T, checks []engine.Check) {
	t.Helper()
	previous := applePreflight
	applePreflight = func(context.Context) []engine.Check { return checks }
	t.Cleanup(func() { applePreflight = previous })
}

func TestUpFollowsTheJournalAndRefusesASwitch(t *testing.T) {
	setCurrentHost(t, engine.Host{OS: "linux", Arch: "amd64"})
	dir := t.TempDir()
	setRuntimeFlag(t, "")
	if kind, err := requireUpRuntime(dir); err != nil || kind != engine.Docker {
		t.Fatalf("fresh pod on linux: got %q, %v", kind, err)
	}

	journalPod(t, dir, engine.Docker)
	setRuntimeFlag(t, "apple")
	if _, err := requireUpRuntime(dir); err == nil || !strings.Contains(err.Error(), "claw down") {
		t.Fatalf("switching a pod that is up: got %v", err)
	}
}

func TestUpDefaultsToAppleOnAppleSiliconWithoutSilentFallback(t *testing.T) {
	setCurrentHost(t, engine.Host{OS: "darwin", Arch: "arm64"})
	dir := t.TempDir()

	// Ready Apple host defaults to Apple with no flag or env set.
	setRuntimeFlag(t, "")
	setApplePreflight(t, []engine.Check{{Name: "apple", OK: true}})
	if kind, err := requireUpRuntime(dir); err != nil || kind != engine.Apple {
		t.Fatalf("fresh pod on apple silicon: got %q, %v", kind, err)
	}

	// Explicit --runtime docker overrides the Apple Silicon default.
	setRuntimeFlag(t, "docker")
	if kind, err := requireUpRuntime(dir); err != nil || kind != engine.Docker {
		t.Fatalf("explicit docker override on apple silicon: got %q, %v", kind, err)
	}

	// Stopped or missing Apple service fails closed with no fallback to Docker.
	setRuntimeFlag(t, "")
	setApplePreflight(t, []engine.Check{{
		Name:   "container service",
		OK:     false,
		Detail: `status is "unregistered"; run 'container system start' or pass --runtime docker`,
	}})
	if _, err := requireUpRuntime(dir); err == nil || !strings.Contains(err.Error(), "container system start") || !strings.Contains(err.Error(), "--runtime docker") {
		t.Fatalf("failed preflight should fail closed without fallback, got %v", err)
	}

	// Running Apple pod refuses switching to Docker until claw down.
	setApplePreflight(t, []engine.Check{{Name: "apple", OK: true}})
	journalPod(t, dir, engine.Apple)
	setRuntimeFlag(t, "docker")
	if _, err := requireUpRuntime(dir); err == nil || !strings.Contains(err.Error(), "claw down") {
		t.Fatalf("switching an active apple pod to docker: got %v", err)
	}
}

func TestAppleDefaultRefusesActiveLegacyDockerPod(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, engine.ComposeArtifactName), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sel, err := engine.Select("", "", engine.Host{OS: "darwin", Arch: "arm64"})
	if err != nil || sel.Kind != engine.Apple {
		t.Fatalf("expected apple silicon default, got %+v, %v", sel, err)
	}
	_, err = engine.ResolveUp(dir, sel, func(kind engine.Kind) (bool, error) {
		return kind == engine.Docker, nil
	})
	if err == nil || !strings.Contains(err.Error(), "claw down --runtime docker") {
		t.Fatalf("expected legacy docker pod refusal, got %v", err)
	}
}

func TestRuntimeEnvironmentVariableIsHonoured(t *testing.T) {
	setRuntimeFlag(t, "")
	t.Setenv(engine.EnvVar, "apple")
	sel, err := selectedRuntime()
	if err != nil || sel.Kind != engine.Apple || !sel.Explicit || sel.Source != engine.SourceEnv {
		t.Fatalf("got %+v, %v", sel, err)
	}
}

// Compose finds containers by project name, which two pod directories can
// share. Recovery from an unreadable journal must not adopt the other pod.
func TestComposeContainersBelongToThisPodOnly(t *testing.T) {
	podA, podB := t.TempDir(), t.TempDir()
	genA := filepath.Join(podA, "compose.generated.yml")
	genB := filepath.Join(podB, "compose.generated.yml")
	for _, path := range []string{genA, genB} {
		if err := os.WriteFile(path, []byte("services: {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fromA := podA + "\t" + genA

	if err := composeContainersBelongTo(podA, genA, []string{fromA, fromA}); err != nil {
		t.Fatalf("own containers: %v", err)
	}
	if err := composeContainersBelongTo(podB, genB, []string{fromA}); err == nil || !strings.Contains(err.Error(), "another pod uses the same project name") {
		t.Fatalf("another pod's container: got %v", err)
	}
	if err := composeContainersBelongTo(podA, genA, []string{fromA, podB + "\t" + genB}); err == nil {
		t.Fatal("one foreign container among own ones must be refused")
	}
	if err := composeContainersBelongTo(podA, genA, []string{podA + "\t" + filepath.Join(podA, "other.yml")}); err == nil {
		t.Fatal("same directory, different compose file must be refused")
	}
	if err := composeContainersBelongTo(podA, genA, []string{"\t"}); err == nil {
		t.Fatal("a container without Compose labels must be refused")
	}
	if err := composeContainersBelongTo(podA, genA, []string{podA + "\t" + filepath.Join(podA, "base.yml") + "," + genA}); err != nil {
		t.Fatalf("generated file among several config files: %v", err)
	}

	// The pod directory reached through a symlink is the same pod.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(podA, link); err != nil {
		t.Fatal(err)
	}
	if err := composeContainersBelongTo(link, filepath.Join(link, "compose.generated.yml"), []string{fromA}); err != nil {
		t.Fatalf("symlinked pod directory: %v", err)
	}
}
