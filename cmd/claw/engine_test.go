package main

import (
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

// Every lifecycle command finds its pod through this resolver, so a pod
// recorded on another runtime is refused before Docker is asked about it.
func TestLifecycleCommandsRefuseAPodOnAnotherRuntime(t *testing.T) {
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
	if _, err := resolveComposeGeneratedPath(); err == nil || !strings.Contains(err.Error(), "cannot run pods in this version") {
		t.Fatalf("apple pod: got %v", err)
	}
}

func TestUpFollowsTheJournalAndRefusesASwitch(t *testing.T) {
	dir := t.TempDir()
	setRuntimeFlag(t, "")
	if kind, err := requireUpRuntime(dir); err != nil || kind != engine.Docker {
		t.Fatalf("fresh pod: got %q, %v", kind, err)
	}

	journalPod(t, dir, engine.Docker)
	setRuntimeFlag(t, "apple")
	if _, err := requireUpRuntime(dir); err == nil || !strings.Contains(err.Error(), "claw down") {
		t.Fatalf("switching a pod that is up: got %v", err)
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
