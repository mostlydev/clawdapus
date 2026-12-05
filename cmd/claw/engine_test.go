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
