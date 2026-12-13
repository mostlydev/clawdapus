package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mostlydev/clawdapus/internal/engine"
	engineapple "github.com/mostlydev/clawdapus/internal/engine/apple"
)

// fakeImageStore records image operations in place of a runtime.
type fakeImageStore struct {
	calls  []string
	builds []engine.ImageBuildOptions
	labels map[string]string
	closed bool
}

func (f *fakeImageStore) ImageExists(_ context.Context, ref string) bool {
	f.calls = append(f.calls, "exists "+ref)
	return ref == "present:latest"
}

func (f *fakeImageStore) ImageInspect(_ context.Context, ref string) (engine.ImageInfo, error) {
	f.calls = append(f.calls, "inspect "+ref)
	return engine.ImageInfo{ID: "sha256:abc", Labels: f.labels}, nil
}

func (f *fakeImageStore) ImagePull(_ context.Context, ref string, _ engine.Streams) error {
	f.calls = append(f.calls, "pull "+ref)
	return nil
}

func (f *fakeImageStore) ImageBuild(_ context.Context, opts engine.ImageBuildOptions) error {
	f.calls = append(f.calls, "build "+opts.Tag)
	opts.Streams = engine.Streams{}
	f.builds = append(f.builds, opts)
	return nil
}

func (f *fakeImageStore) ImageTag(_ context.Context, source, target string, _ engine.Streams) error {
	f.calls = append(f.calls, "tag "+source+" "+target)
	return nil
}

func (f *fakeImageStore) ImageRemove(_ context.Context, ref string) error {
	f.calls = append(f.calls, "remove "+ref)
	return nil
}

func (f *fakeImageStore) ExtractFileFromImage(context.Context, string, string) ([]byte, error) {
	return nil, os.ErrNotExist
}

func (f *fakeImageStore) Close() error {
	f.closed = true
	return nil
}

func TestUseAppleImagesRoutesImageOperationsAndRestoresThem(t *testing.T) {
	store := &fakeImageStore{labels: map[string]string{"claw.type": "openclaw", "claw.agent.file": "AGENTS.md"}}
	prevPull := reflect.ValueOf(pullImage).Pointer()
	prevExists := reflect.ValueOf(imageExistsLocally).Pointer()
	prevBuildTagged := reflect.ValueOf(dockerBuildTaggedImage).Pointer()

	restore := useAppleImages(store)

	if imageExistsLocally("absent:latest") || !imageExistsLocally("present:latest") {
		t.Fatal("imageExistsLocally did not ask the Apple store")
	}
	if err := pullImage("ghcr.io/example/app:v1"); err != nil {
		t.Fatal(err)
	}
	info, err := inspectClawImage("present:latest")
	if err != nil || info.ClawType != "openclaw" {
		t.Fatalf("inspectClawImage = %+v, %v", info, err)
	}
	t.Setenv("CLAW_TEST_INHERITED", "x")
	args := map[string]buildArgValue{"B": {Value: "2"}, "A": {Passthrough: true}}
	if err := dockerBuildTaggedImage("svc:dev", "/pod/Dockerfile", "/pod", args, " runtime "); err != nil {
		t.Fatal(err)
	}
	if err := buildGeneratedImage("/pod/agent/Dockerfile.generated", "agent:dev", ""); err != nil {
		t.Fatal(err)
	}

	wantCalls := []string{"exists absent:latest", "exists present:latest", "pull ghcr.io/example/app:v1", "inspect present:latest", "build svc:dev", "build agent:dev"}
	if !reflect.DeepEqual(store.calls, wantCalls) {
		t.Fatalf("calls = %v\nwant    %v", store.calls, wantCalls)
	}
	wantBuilds := []engine.ImageBuildOptions{
		{Tag: "svc:dev", Dockerfile: "/pod/Dockerfile", ContextDir: "/pod", Target: "runtime",
			BuildArgs: []engine.BuildArg{{Name: "A", Inherit: true}, {Name: "B", Value: "2"}}},
		{Tag: "agent:dev", Dockerfile: "/pod/agent/Dockerfile.generated", ContextDir: "/pod/agent"},
	}
	if !reflect.DeepEqual(store.builds, wantBuilds) {
		t.Fatalf("builds = %+v\nwant     %+v", store.builds, wantBuilds)
	}

	restore()
	if reflect.ValueOf(pullImage).Pointer() != prevPull ||
		reflect.ValueOf(imageExistsLocally).Pointer() != prevExists ||
		reflect.ValueOf(dockerBuildTaggedImage).Pointer() != prevBuildTagged {
		t.Fatal("restore did not put the Docker operations back")
	}
}

func TestUseImageRuntimeLeavesDockerAlone(t *testing.T) {
	t.Setenv(engine.EnvVar, "")
	prevFlag := runtimeFlag
	runtimeFlag = "docker"
	t.Cleanup(func() { runtimeFlag = prevFlag })
	prevNew := newAppleImages
	newAppleImages = func() appleImages {
		t.Fatal("the Apple image store was opened for a Docker command")
		return nil
	}
	t.Cleanup(func() { newAppleImages = prevNew })

	prevPull := reflect.ValueOf(pullImage).Pointer()
	kind, release, err := useImageRuntime("")
	if err != nil || kind != engine.Docker {
		t.Fatalf("got %q, %v", kind, err)
	}
	release()
	if reflect.ValueOf(pullImage).Pointer() != prevPull {
		t.Fatal("Docker image operations were replaced")
	}
}

func TestUseImageRuntimeFollowsThePodJournal(t *testing.T) {
	t.Setenv(engine.EnvVar, "")
	prevFlag := runtimeFlag
	t.Cleanup(func() { runtimeFlag = prevFlag })

	podDir := t.TempDir()
	podFile := filepath.Join(podDir, "claw-pod.yml")
	if err := os.WriteFile(podFile, []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := recordPodRuntime(engine.Docker, "demo", podFile, podDir); err != nil {
		t.Fatal(err)
	}

	// A pod that is up on Docker keeps its images there: asking for Apple
	// is refused instead of building into a store the pod will not read.
	runtimeFlag = "apple"
	if _, _, err := useImageRuntime(podDir); err == nil || !strings.Contains(err.Error(), `is up on runtime "docker"`) {
		t.Fatalf("got %v, want a refusal naming the pod's runtime", err)
	}

	runtimeFlag = ""
	kind, release, err := useImageRuntime(podDir)
	if err != nil || kind != engine.Docker {
		t.Fatalf("got %q, %v", kind, err)
	}
	release()
}

type recordingRunner struct {
	calls  []string
	result engine.Result
}

func (r *recordingRunner) RunPodCommand(_ context.Context, request engineapple.PodCommand) (engine.Result, error) {
	r.calls = append(r.calls, "container "+strings.Join(request.Args, " "))
	return r.result, nil
}

func TestAppleBuildRuntimeRunsAOneOffContainer(t *testing.T) {
	runner := &recordingRunner{result: engine.Result{Stdout: []byte("1.2.3\n")}}
	runtime := appleBuildRuntime{PodRuntime: engineapple.PodRuntime{Runner: runner}}
	result, err := runtime.RunContainer(context.Background(), engine.RunOptions{Image: "runner:tmp", Args: []string{"runner", "--version"}, Remove: true})
	if err != nil || string(result.Stdout) != "1.2.3\n" {
		t.Fatalf("got %q, %v", result.Stdout, err)
	}
	if want := []string{"container run --progress none --platform linux/arm64 --rm runner:tmp runner --version"}; !reflect.DeepEqual(runner.calls, want) {
		t.Fatalf("calls = %v, want %v", runner.calls, want)
	}

	runner.result = engine.Result{ExitCode: 127, Stderr: []byte("no such command\n")}
	if _, err := runtime.RunContainer(context.Background(), engine.RunOptions{Image: "runner:tmp"}); err == nil || !strings.Contains(err.Error(), "127") {
		t.Fatalf("a failed probe must be an error, got %v", err)
	}
}

func TestApplePullSkipsDockerSocketInfraImages(t *testing.T) {
	appleCore := filterInfraSpecsForRuntime(coreInfraImageSpecs(), engine.Apple)
	var appleComponents []string
	for _, spec := range appleCore {
		appleComponents = append(appleComponents, spec.Component)
	}
	wantApple := []string{infraComponentClawWall, infraComponentCllama}
	if !reflect.DeepEqual(appleComponents, wantApple) {
		t.Fatalf("apple core infra = %v, want %v", appleComponents, wantApple)
	}

	dockerCore := filterInfraSpecsForRuntime(coreInfraImageSpecs(), engine.Docker)
	if len(dockerCore) != len(coreInfraImageSpecs()) {
		t.Fatalf("docker core infra changed: got %d, want %d", len(dockerCore), len(coreInfraImageSpecs()))
	}

	// End-to-end pod pull on Apple skips clawdash while pulling cllama + service image.
	dir := t.TempDir()
	podFile := filepath.Join(dir, "claw-pod.yml")
	podYAML := `
x-claw:
  pod: demo
services:
  bot:
    image: ghcr.io/example/bot:latest
    x-claw:
      cllama: passthrough
`
	if err := os.WriteFile(podFile, []byte(podYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	store := &fakeImageStore{}
	prevNew := newAppleImages
	newAppleImages = func() appleImages { return store }
	t.Cleanup(func() { newAppleImages = prevNew })
	setApplePreflight(t, []engine.Check{{Name: "apple", OK: true}})
	setRuntimeFlag(t, "apple")

	if err := runPullTarget(pullTarget{PodFile: podFile, HasPod: true}, pullOptions{NoRunners: true}); err != nil {
		t.Fatalf("runPullTarget on apple: %v", err)
	}
	calls := strings.Join(store.calls, "\n")
	if strings.Contains(calls, "clawdash") || strings.Contains(calls, "claw-api") {
		t.Fatalf("apple pull should skip Docker-socket infra images, got %v", store.calls)
	}
	if !strings.Contains(calls, "pull "+preferredInfraImageRef(infraComponentCllama)) {
		t.Fatalf("apple pull should pull cllama, got %v", store.calls)
	}
	if !strings.Contains(calls, "pull ghcr.io/example/bot:latest") {
		t.Fatalf("apple pull should pull pod service image, got %v", store.calls)
	}
}
