package engine

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRunStreamsPassesOutputThroughAndKeepsTheTail(t *testing.T) {
	var out, errOut bytes.Buffer
	result, err := ExecRunner{}.RunStreams(context.Background(), Streams{Stdout: &out, Stderr: &errOut},
		"sh", "-c", "echo shown; echo problem >&2; exit 3")
	if err != nil {
		t.Fatalf("a non-zero exit is not an error: %v", err)
	}
	if result.ExitCode != 3 {
		t.Fatalf("exit code = %d, want 3", result.ExitCode)
	}
	if out.String() != "shown\n" || errOut.String() != "problem\n" {
		t.Fatalf("streams got %q and %q", out.String(), errOut.String())
	}
	if string(result.Stdout) != "shown\n" || string(result.Stderr) != "problem\n" {
		t.Fatalf("result kept %q and %q", result.Stdout, result.Stderr)
	}
}

func TestRunStreamsWithoutWritersStillCaptures(t *testing.T) {
	result, err := ExecRunner{}.RunStreams(context.Background(), Streams{}, "sh", "-c", "echo quiet")
	if err != nil || string(result.Stdout) != "quiet\n" {
		t.Fatalf("got %q, %v", result.Stdout, err)
	}
}

func TestRunStreamsReportsACommandThatCannotRun(t *testing.T) {
	if _, err := (ExecRunner{}).RunStreams(context.Background(), Streams{}, "claw-no-such-command"); err == nil {
		t.Fatal("want an error for a missing command")
	}
}

func TestTailKeepsOnlyTheEnd(t *testing.T) {
	var kept tail
	kept.Write([]byte(strings.Repeat("a", streamTailBytes)))
	kept.Write([]byte("end"))
	if len(kept.buf) != streamTailBytes || !bytes.HasSuffix(kept.buf, []byte("aend")) {
		t.Fatalf("tail holds %d bytes ending %q", len(kept.buf), kept.buf[len(kept.buf)-4:])
	}
}
