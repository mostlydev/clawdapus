package apple

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
)

// PodCommand carries arguments separately from the environment values inherited
// by the Apple CLI. Env values must never be added to Args or diagnostics.
type PodCommand struct {
	Args    []string
	Env     map[string]string
	Streams engine.Streams
}

// PodRunner is the process boundary for lifecycle commands. Image operations
// use their own runner so pod and image orchestration can be tested separately.
type PodRunner interface {
	RunPodCommand(context.Context, PodCommand) (engine.Result, error)
}

type PodRuntime struct {
	Runner PodRunner
	Lock   *engine.PodLock
	Plan   *PodPlan
	// ResolveImages validates and pins the plan's images in the selected
	// store before the lifecycle makes any runtime changes.
	ResolveImages func(context.Context, string) (ResolvedPodImage, error)
	// Verify is the driver post-apply check for a newly started service.
	Verify       func(context.Context, string, string) error
	StartWatcher WatchLauncher
}

// ResolvedPodImage names the local image and the identity expected in the
// created container. The runtime checks that identity before executing it.
type ResolvedPodImage struct {
	Reference string
	ID        string
}

type execPodRunner struct{}

func (execPodRunner) RunPodCommand(ctx context.Context, request PodCommand) (engine.Result, error) {
	var stdout, stderr bytes.Buffer
	cmd := (engine.ExecRunner{}).Command(ctx, "container", request.Args...)

	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin = request.Streams.Stdin
	cmd.Stdout, cmd.Stderr = request.Streams.Stdout, request.Streams.Stderr
	if cmd.Stdout == nil {
		cmd.Stdout = &stdout
	}
	if cmd.Stderr == nil {
		cmd.Stderr = &stderr
	}
	if len(request.Env) > 0 {
		cmd.Env = os.Environ()
		for key, value := range request.Env {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	err := cmd.Run()
	result := engine.Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result, nil
	}
	return result, err
}

func (r PodRuntime) invoke(ctx context.Context, request PodCommand) (engine.Result, error) {
	runner := r.Runner
	if runner == nil {
		runner = execPodRunner{}
	}
	result, err := runner.RunPodCommand(ctx, request)
	if ctx.Err() != nil {
		return engine.Result{ExitCode: -1}, ctx.Err()
	}
	return result, err
}

func (r PodRuntime) checked(ctx context.Context, request PodCommand) (engine.Result, error) {
	result, err := r.invoke(ctx, request)
	if err != nil {
		return engine.Result{}, fmt.Errorf("container %s: %w", request.Args[0], err)
	}
	if result.ExitCode != 0 {
		// The CLI can repeat user values (including process arguments) in its
		// error output. Keep unattended lifecycle errors free of those values.
		return engine.Result{}, fmt.Errorf("container %s exited with code %d", request.Args[0], result.ExitCode)
	}
	return result, nil
}

type appleContainer struct {
	Configuration struct {
		ID    string `json:"id"`
		Image struct {
			Descriptor struct {
				Digest string `json:"digest"`
			} `json:"descriptor"`
		} `json:"image"`
		Labels map[string]string `json:"labels"`
	} `json:"configuration"`
	Status struct {
		State       string            `json:"state"`
		StartedDate time.Time         `json:"startedDate"`
		Networks    []appleAttachment `json:"networks"`
	} `json:"status"`
}

type appleAttachment struct {
	Network     string `json:"network"`
	IPv4Address string `json:"ipv4Address"`
}

func (c appleContainer) info() engine.ContainerInfo {
	info := engine.ContainerInfo{ID: c.Configuration.ID, Labels: c.Configuration.Labels}
	if c.Status.State != "" {
		info.State = &engine.ContainerState{
			Status: c.Status.State, Running: c.Status.State == "running",
		}
	}
	return info
}

func (a appleAttachment) ip() (netip.Addr, error) {
	prefix, err := netip.ParsePrefix(a.IPv4Address)
	if err != nil || !prefix.Addr().Is4() || prefix.Addr().IsUnspecified() || prefix.Addr().IsLoopback() {
		return netip.Addr{}, fmt.Errorf("no usable IPv4 address on network %q", a.Network)
	}
	return prefix.Addr(), nil
}

func (r PodRuntime) list(ctx context.Context) ([]appleContainer, error) {
	out, err := r.checked(ctx, PodCommand{Args: []string{"list", "--all", "--format", "json"}})
	if err != nil {
		return nil, err
	}
	var items []appleContainer
	if err := json.Unmarshal(out.Stdout, &items); err != nil {
		return nil, fmt.Errorf("decode Apple container list: %w", err)
	}
	return items, nil
}

func (r PodRuntime) inspect(ctx context.Context, id string) (appleContainer, error) {
	if !validContainerID(id) {
		return appleContainer{}, fmt.Errorf("invalid Apple container ID %q", id)
	}
	out, err := r.checked(ctx, PodCommand{Args: []string{"inspect", id}})
	if err != nil {
		return appleContainer{}, err
	}
	var items []appleContainer
	if err := json.Unmarshal(out.Stdout, &items); err != nil {
		return appleContainer{}, fmt.Errorf("decode Apple container inspect: %w", err)
	}
	if len(items) != 1 || items[0].Configuration.ID != id {
		return appleContainer{}, fmt.Errorf("unexpected Apple container inspect result for %q", id)
	}
	return items[0], nil
}

func (r PodRuntime) InspectContainer(ctx context.Context, id string) (engine.ContainerInfo, error) {
	item, err := r.inspect(ctx, id)
	if err != nil {
		return engine.ContainerInfo{}, err
	}
	info := item.info()
	observeWatchHealth(item, &info)
	return info, nil
}

func (r PodRuntime) OpenContainers() (engine.ContainerSession, error) { return r, nil }

func (r PodRuntime) Close() error { return nil }

func (r PodRuntime) Exec(ctx context.Context, id string, args []string) (string, string, int, error) {
	if !validContainerID(id) || len(args) == 0 {
		return "", "", -1, fmt.Errorf("Apple container exec requires a container ID and command")
	}
	result, err := r.invoke(ctx, PodCommand{Args: append([]string{"exec", id}, args...)})
	if err != nil {
		return "", "", -1, err
	}
	return string(result.Stdout), string(result.Stderr), result.ExitCode, nil
}

func (r PodRuntime) RunContainer(ctx context.Context, opts engine.RunOptions) (engine.Result, error) {
	if opts.Image == "" || strings.HasPrefix(opts.Image, "-") {
		return engine.Result{}, fmt.Errorf("Apple container run requires an image")
	}
	args := []string{"run", "--progress", "none", "--platform", "linux/arm64"}
	if opts.Remove {
		args = append(args, "--rm")
	}
	if opts.Name != "" {
		if !validContainerID(opts.Name) {
			return engine.Result{}, fmt.Errorf("invalid Apple container ID %q", opts.Name)
		}
		args = append(args, "--name", opts.Name)
	}
	if opts.Streams.Stdin != nil {
		args = append(args, "-i")
	}
	request := PodCommand{Args: append(append(args, opts.Image), opts.Args...), Streams: opts.Streams}
	result, err := r.invoke(ctx, request)
	if err == nil && result.ExitCode != 0 {
		err = fmt.Errorf("container run exited with code %d", result.ExitCode)
	}
	return result, err
}

func validContainerID(id string) bool {
	return id != "" && !strings.HasPrefix(id, "-") && strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.") == ""
}

const (
	managedLabel    = "claw.managed-by"
	podIDLabel      = "claw.pod-id"
	podPathLabel    = "claw.pod-path"
	serviceLabel    = "claw.apple-service"
	generationLabel = "claw.generation"
	specHashLabel   = "claw.spec-hash"
	stopTimeLabel   = "claw.apple-stop-seconds"
)

func belongsTo(labels map[string]string, state engine.State) bool {
	return labels[managedLabel] == "clawdapus" && labels[podIDLabel] == state.PodID &&
		labels[podPathLabel] == state.PodPath
}

func podLabels(state engine.State) map[string]string {
	labels := map[string]string{
		managedLabel: "clawdapus", podIDLabel: state.PodID, podPathLabel: state.PodPath,
	}
	// An ordinary Compose pod need not have an x-claw display name.
	// Apple rejects --label key=, while ownership never depends on it.
	if state.PodName != "" {
		labels["claw.pod"] = state.PodName
	}
	return labels
}

func (r PodRuntime) observedPodContainers(ctx context.Context, state engine.State, opts engine.ContainerListOptions) ([]appleContainer, error) {
	items, err := r.list(ctx)
	if err != nil {
		return nil, err
	}
	var found []appleContainer
	for _, item := range items {
		labels := item.Configuration.Labels
		if !belongsTo(labels, state) || (!opts.All && item.Status.State != "running") {
			continue
		}
		if len(opts.Services) != 0 && !slices.Contains(opts.Services, labels[serviceLabel]) {
			continue
		}
		found = append(found, item)
	}
	sort.Slice(found, func(i, j int) bool {
		return found[i].Configuration.ID < found[j].Configuration.ID
	})
	return found, nil
}
