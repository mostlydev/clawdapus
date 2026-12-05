package engine

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
)

// Result is the outcome of one runtime CLI call.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Runner captures runtime CLI output so tests can replay it without an
// installed runtime.
//
// A command that ran and exited non-zero returns its Result and a nil error.
// The error is for a command that could not be run at all.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (Result, error)
}

// ExecRunner runs commands on this machine.
type ExecRunner struct{}

// Command prepares a CLI process for streaming and for callers that must
// retain exec.Cmd's exit-error or process-attribute behavior.
func (ExecRunner) Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

func (r ExecRunner) Run(ctx context.Context, name string, args ...string) (Result, error) {
	var stdout, stderr bytes.Buffer
	cmd := r.Command(ctx, name, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	result := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result, nil
	}
	return result, err
}
