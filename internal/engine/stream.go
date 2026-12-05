package engine

import (
	"context"
	"errors"
	"io"
	"os/exec"
)

// streamTailBytes is how much of each output stream a streamed command keeps
// for its Result. The end of the output is where a CLI reports its failure.
const streamTailBytes = 64 << 10

// StreamRunner is a Runner that can also pass a command's output through as
// it arrives, for pulls and builds that run for minutes.
//
// The Result holds the last part of each stream, and follows Run's rule: a
// command that ran and exited non-zero returns a nil error.
type StreamRunner interface {
	Runner
	RunStreams(ctx context.Context, streams Streams, name string, args ...string) (Result, error)
}

func (r ExecRunner) RunStreams(ctx context.Context, streams Streams, name string, args ...string) (Result, error) {
	var stdout, stderr tail
	cmd := r.Command(ctx, name, args...)
	cmd.Stdin = streams.Stdin
	cmd.Stdout = teeTo(&stdout, streams.Stdout)
	cmd.Stderr = teeTo(&stderr, streams.Stderr)
	err := cmd.Run()
	result := Result{Stdout: stdout.buf, Stderr: stderr.buf}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result, nil
	}
	return result, err
}

func teeTo(kept *tail, through io.Writer) io.Writer {
	if through == nil {
		return kept
	}
	return io.MultiWriter(through, kept)
}

// tail keeps the last streamTailBytes written to it.
type tail struct{ buf []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if extra := len(t.buf) - streamTailBytes; extra > 0 {
		t.buf = append(t.buf[:0], t.buf[extra:]...)
	}
	return len(p), nil
}
