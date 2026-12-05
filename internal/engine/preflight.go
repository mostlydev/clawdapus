package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Check is one preflight result, in the shape `claw doctor` prints.
type Check struct {
	Name    string
	OK      bool
	Version string
	Detail  string
}

// AppleCLI is the Apple container runtime's command.
const AppleCLI = "container"

// minAppleMacOSMajor is the first macOS release whose container networking
// lets the containers of a pod reach each other.
const minAppleMacOSMajor = 26

// AppleHost is what the Apple preflight needs to know about the machine.
type AppleHost struct {
	Host
	MacOSVersion string // sw_vers -productVersion; empty when unknown
}

// PreflightApple checks that the Apple runtime can be used on this host. It
// never starts the container service and never falls back to another runtime:
// a failed check is reported with the command that fixes it.
func PreflightApple(ctx context.Context, run Runner, host AppleHost) []Check {
	checks := []Check{appleHostCheck(host)}
	if !checks[0].OK {
		return checks
	}
	cli := appleCLICheck(ctx, run)
	checks = append(checks, cli)
	if !cli.OK {
		return checks
	}
	return append(checks, appleServiceCheck(ctx, run))
}

func appleHostCheck(host AppleHost) Check {
	check := Check{Name: "host"}
	if host.OS != "darwin" || host.Arch != "arm64" {
		check.Detail = fmt.Sprintf("the apple runtime needs an Apple Silicon Mac (darwin/arm64); this host is %s/%s. Use --runtime docker", host.OS, host.Arch)
		return check
	}
	major, err := strconv.Atoi(strings.SplitN(strings.TrimSpace(host.MacOSVersion), ".", 2)[0])
	if err != nil {
		check.Detail = fmt.Sprintf("cannot read the macOS version (%q); the apple runtime needs macOS %d or later", host.MacOSVersion, minAppleMacOSMajor)
		return check
	}
	if major < minAppleMacOSMajor {
		check.Detail = fmt.Sprintf("macOS %s cannot network a pod's containers together; the apple runtime needs macOS %d or later. Use --runtime docker", host.MacOSVersion, minAppleMacOSMajor)
		return check
	}
	check.OK = true
	check.Version = "macOS " + strings.TrimSpace(host.MacOSVersion) + " arm64"
	return check
}

func appleCLICheck(ctx context.Context, run Runner) Check {
	check := Check{Name: AppleCLI}
	result, err := run.Run(ctx, AppleCLI, "system", "version", "--format", "json")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			check.Detail = "the `container` command is not installed. Install Apple's container runtime, or use --runtime docker"
		} else {
			check.Detail = fmt.Sprintf("cannot run `container system version`: %v", err)
		}
		return check
	}
	if result.ExitCode != 0 {
		check.Detail = "`container system version` failed: " + firstLine(result.Stderr, result.Stdout)
		return check
	}
	var components []struct {
		AppName string `json:"appName"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(result.Stdout, &components); err != nil {
		check.Detail = fmt.Sprintf("cannot read `container system version` output: %v", err)
		return check
	}
	for _, component := range components {
		if component.AppName == AppleCLI && component.Version != "" {
			check.OK = true
			check.Version = component.Version
			return check
		}
	}
	check.Detail = "`container system version` did not report the CLI version"
	return check
}

func appleServiceCheck(ctx context.Context, run Runner) Check {
	check := Check{Name: "service"}
	result, err := run.Run(ctx, AppleCLI, "system", "status", "--format", "json")
	if err != nil {
		check.Detail = fmt.Sprintf("cannot run `container system status`: %v", err)
		return check
	}
	var status struct {
		Status  string `json:"status"`
		Version string `json:"apiServerVersion"`
	}
	if err := json.Unmarshal(result.Stdout, &status); err != nil {
		check.Detail = "cannot read `container system status` output: " + firstLine(result.Stderr, result.Stdout)
		return check
	}
	if status.Status != "running" {
		check.Detail = fmt.Sprintf("the Apple container service is not running (status %q). Start it with `container system start`, or use --runtime docker", status.Status)
		return check
	}
	check.OK = true
	check.Version = "running"
	if status.Version != "" {
		check.Version = "running " + status.Version
	}
	return check
}

// FirstFailure returns the first failed check as an error, or nil.
func FirstFailure(kind Kind, checks []Check) error {
	for _, check := range checks {
		if !check.OK {
			return fmt.Errorf("runtime %q is not usable: %s", kind, check.Detail)
		}
	}
	return nil
}

func firstLine(outputs ...[]byte) string {
	for _, output := range outputs {
		if text := strings.TrimSpace(string(output)); text != "" {
			return strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
		}
	}
	return "no output"
}
