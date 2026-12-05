// Package docker implements the Clawdapus backend using Docker Compose for
// pod lifecycle and the Docker SDK for the existing inspection and exec paths.
package docker

import (
	"context"
	"errors"
	"os/exec"
	"strings"

	"github.com/mostlydev/clawdapus/internal/engine"
)

type Backend struct {
	// StreamCommand overrides streamed commands for CLI tests.
	StreamCommand   func(...string) error
	cliImageInspect bool
}

var _ engine.Backend = Backend{}

func (b Backend) compose(ctx context.Context, pod engine.PodRef, streams engine.Streams, args ...string) error {
	args = composeArgs(pod, args...)
	return b.run(ctx, streams, args...)
}

func (b Backend) run(ctx context.Context, streams engine.Streams, args ...string) error {
	if b.StreamCommand != nil {
		return b.StreamCommand(args...)
	}
	return RunCLI(ctx, streams, args...)
}

func composeArgs(pod engine.PodRef, args ...string) []string {
	return append([]string{"compose", "-f", pod.ArtifactPath}, args...)
}

func (b Backend) ApplyPod(ctx context.Context, pod engine.PodRef, opts engine.ApplyOptions) error {
	args := []string{"up"}
	if opts.Detached {
		args = append(args, "-d")
	}
	if opts.ForceRecreate {
		args = append(args, "--force-recreate")
	}
	return b.compose(ctx, pod, opts.Streams, append(args, opts.Services...)...)
}

func (b Backend) DownPod(ctx context.Context, pod engine.PodRef, streams engine.Streams) error {
	return b.compose(ctx, pod, streams, "down")
}

func (b Backend) ListPodContainers(ctx context.Context, pod engine.PodRef, opts engine.ContainerListOptions) ([]string, error) {
	args := []string{"ps"}
	if opts.All {
		args = append(args, "-a")
	}
	args = append(args, "-q")
	out, err := OutputCLI(ctx, composeArgs(pod, append(args, opts.Services...)...)...)
	return strings.Fields(string(out)), err
}

// ShowPodStatus delegates Docker's human-readable status table to Compose.
func ShowPodStatus(ctx context.Context, pod engine.PodRef, streams engine.Streams) error {
	return RunCLI(ctx, streams, composeArgs(pod, "ps")...)
}

func (b Backend) Logs(ctx context.Context, pod engine.PodRef, opts engine.LogOptions) error {
	args := []string{"logs"}
	if opts.Follow {
		args = append(args, "-f")
	}
	return b.compose(ctx, pod, opts.Streams, append(args, opts.Services...)...)
}

func (b Backend) StopAndVerifyGone(ctx context.Context, pod engine.PodRef, service string, streams engine.Streams) error {
	// Compose's synchronous rm returns an error if stop or removal fails.
	return b.compose(ctx, pod, streams, "rm", "--stop", "--force", service)
}

func (b Backend) RunContainer(ctx context.Context, opts engine.RunOptions) (engine.Result, error) {
	args := []string{"run"}
	if opts.Remove {
		args = append(args, "--rm")
	}
	if opts.Name != "" {
		args = append(args, "--name", opts.Name)
	}
	if opts.Streams.Stdin != nil {
		args = append(args, "-i")
	}
	args = append(append(args, opts.Image), opts.Args...)
	var out []byte
	var err error
	if opts.Streams.Stdin == nil && opts.Streams.Stdout == nil && opts.Streams.Stderr == nil {
		out, err = OutputCLI(ctx, args...)
	} else {
		err = RunCLI(ctx, opts.Streams, args...)
	}
	result := engine.Result{Stdout: out}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode, result.Stderr = exitErr.ExitCode(), exitErr.Stderr
	}
	return result, err
}

// Command retains Docker-only CLI operations, such as Compose passthrough and
// the pinned-image one-offs whose callers manage flags and process attributes.
func Command(ctx context.Context, args ...string) *exec.Cmd {
	return (engine.ExecRunner{}).Command(ctx, "docker", args...)
}

func RunCLI(ctx context.Context, streams engine.Streams, args ...string) error {
	cmd := Command(ctx, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = streams.Stdin, streams.Stdout, streams.Stderr
	return cmd.Run()
}

func OutputCLI(ctx context.Context, args ...string) ([]byte, error) {
	return Command(ctx, args...).Output()
}
