package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mostlydev/clawdapus/internal/build"
	"github.com/mostlydev/clawdapus/internal/clawfile"
	"github.com/mostlydev/clawdapus/internal/driver"
	"github.com/mostlydev/clawdapus/internal/engine"
	engineapple "github.com/mostlydev/clawdapus/internal/engine/apple"
	"github.com/mostlydev/clawdapus/internal/inspect"
)

// pullImage fetches one image into the runtime the command works on.
var pullImage = pullDockerImage

// newAppleImages opens the Apple runtime's image store.
var newAppleImages = func() appleImages { return engineapple.NewImageBackend() }

type appleImages interface {
	engine.ImageBackend
	Close() error
}

// appleBuildRuntime adds the one-off run `claw pull` uses to ask a freshly
// built runner base for its version.
type appleBuildRuntime struct {
	engine.ImageBackend
	run engine.Runner
}

func (r appleBuildRuntime) RunContainer(ctx context.Context, opts engine.RunOptions) (engine.Result, error) {
	args := []string{"run"}
	if opts.Remove {
		args = append(args, "--rm")
	}
	args = append(args, opts.Image)
	result, err := r.run.Run(ctx, engine.AppleCLI, append(args, opts.Args...)...)
	if err == nil && result.ExitCode != 0 {
		err = fmt.Errorf("container run exited with status %d: %s", result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	return result, err
}

// useImageRuntime resolves the runtime whose image store a pull, build or
// inspect works on, and points the image operations at it. podDir is the pod
// directory when the command has one: a pod that is up keeps its images on
// the runtime it runs on. The returned function releases the runtime.
func useImageRuntime(podDir string) (engine.Kind, func(), error) {
	sel, err := selectedRuntime()
	if err != nil {
		return "", nil, err
	}
	kind := sel.Kind
	if podDir != "" {
		if kind, err = engine.ResolveUp(podDir, sel, podOwnershipProbe(podDir)); err != nil {
			return "", nil, err
		}
	}
	if kind != engine.Apple {
		return kind, func() {}, nil
	}
	if err := engine.FirstFailure(kind, applePreflight(context.Background())); err != nil {
		return "", nil, err
	}
	images := newAppleImages()
	restore := useAppleImages(images)
	return kind, func() {
		restore()
		_ = images.Close()
	}, nil
}

// useAppleImages swaps every image operation the pull, build and inspect
// commands reach for its Apple counterpart, and returns the way back.
func useAppleImages(images engine.ImageBackend) func() {
	ctx := context.Background()
	builder := build.NewBuilder(appleBuildRuntime{ImageBackend: images, run: engine.ExecRunner{}})

	prevInspect, prevExists, prevGenerate, prevBuildGenerated := inspectClawImage, imageExistsLocally, generateClawDockerfile, buildGeneratedImage
	prevProvenance, prevBuildTagged, prevRefresh, prevPull := resolveLocalRunnerProvenance, dockerBuildTaggedImage, refreshRunnerBase, pullImage

	inspectClawImage = func(ref string) (*inspect.ClawInfo, error) { return inspect.InspectFrom(ctx, images, ref) }
	imageExistsLocally = builder.ImageExistsLocally
	generateClawDockerfile = builder.Generate
	buildGeneratedImage = func(generatedPath, tag, contextDir string) error {
		if strings.TrimSpace(contextDir) == "" {
			contextDir = filepath.Dir(generatedPath)
		}
		return images.ImageBuild(ctx, engine.ImageBuildOptions{Tag: tag, Dockerfile: generatedPath, ContextDir: contextDir, Streams: cliOutput()})
	}
	resolveLocalRunnerProvenance = func(name string, d driver.RunnerBaseProvider) (*clawfile.RunnerProvenance, error) {
		return builder.ResolveLocalRunnerProvenance(name, d)
	}
	refreshRunnerBase = builder.RefreshRunnerBase
	pullImage = func(ref string) error { return images.ImagePull(ctx, ref, cliOutput()) }
	dockerBuildTaggedImage = func(imageRef, dockerfilePath, contextDir string, args map[string]buildArgValue, target string) error {
		return images.ImageBuild(ctx, taggedImageBuildOptions(imageRef, dockerfilePath, contextDir, args, target))
	}

	return func() {
		inspectClawImage, imageExistsLocally, generateClawDockerfile, buildGeneratedImage = prevInspect, prevExists, prevGenerate, prevBuildGenerated
		resolveLocalRunnerProvenance, dockerBuildTaggedImage, refreshRunnerBase, pullImage = prevProvenance, prevBuildTagged, prevRefresh, prevPull
	}
}

func taggedImageBuildOptions(imageRef, dockerfilePath, contextDir string, args map[string]buildArgValue, target string) engine.ImageBuildOptions {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	opts := engine.ImageBuildOptions{
		Tag: imageRef, Dockerfile: dockerfilePath, ContextDir: contextDir,
		Target: strings.TrimSpace(target), Streams: cliOutput(),
	}
	for _, key := range keys {
		arg := args[key]
		opts.BuildArgs = append(opts.BuildArgs, engine.BuildArg{Name: key, Value: arg.Value, Inherit: arg.Passthrough})
	}
	return opts
}
