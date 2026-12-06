package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var appleSilicon = Host{OS: "darwin", Arch: "arm64"}

func TestSelectPrecedence(t *testing.T) {
	cases := []struct {
		name, flag, env string
		host            Host
		want            Selection
	}{
		{"nothing set on apple silicon", "", "", appleSilicon, Selection{Kind: Apple, Source: SourceDefault}},
		{"nothing set on linux", "", "", Host{OS: "linux", Arch: "arm64"}, Selection{Kind: Docker, Source: SourceDefault}},
		{"env overrides default", "", "docker", appleSilicon, Selection{Kind: Docker, Source: SourceEnv, Explicit: true}},
		{"flag beats env", "docker", "apple", appleSilicon, Selection{Kind: Docker, Source: SourceFlag, Explicit: true}},
		{"auto flag beats env and is not explicit", "auto", "docker", appleSilicon, Selection{Kind: Apple, Source: SourceFlag}},
		{"case and space", "", " Apple ", Host{OS: "linux", Arch: "amd64"}, Selection{Kind: Apple, Source: SourceEnv, Explicit: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Select(tc.flag, tc.env, tc.host)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSelectRejectsUnknownRuntime(t *testing.T) {
	_, err := Select("podman", "", appleSilicon)
	if err == nil || !strings.Contains(err.Error(), `"podman"`) || !strings.Contains(err.Error(), "--runtime") {
		t.Fatalf("got %v", err)
	}
}

// Apple Silicon Macs default to Apple containers; all other hosts default to Docker.
func TestHostDefaultByPlatform(t *testing.T) {
	if got := HostDefault(appleSilicon); got != Apple {
		t.Fatalf("apple silicon: default %q, want %q", got, Apple)
	}
	for _, host := range []Host{
		{OS: "darwin", Arch: "amd64"},
		{OS: "linux", Arch: "arm64"},
		{OS: "linux", Arch: "amd64"},
		{OS: "windows", Arch: "amd64"},
	} {
		if got := HostDefault(host); got != Docker {
			t.Fatalf("%+v: default %q, want %q", host, got, Docker)
		}
	}
}

// replay answers runtime CLI calls from recorded output.
type replay map[string]Result

func (r replay) Run(_ context.Context, name string, args ...string) (Result, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	result, ok := r[key]
	if !ok {
		return Result{}, &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	return result, nil
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "apple-1.0.0", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

const (
	versionCall = "container system version --format json"
	statusCall  = "container system status --format json"
)

func TestPreflightApple(t *testing.T) {
	mac := AppleHost{Host: appleSilicon, MacOSVersion: "27.2.1"}
	version := Result{Stdout: fixture(t, "system-version.json")}
	stopped := Result{Stdout: fixture(t, "system-status-unregistered.json")}
	running := Result{Stdout: []byte(`{"apiServerVersion":"1.0.0","status":"running"}`)}

	cases := []struct {
		name       string
		host       AppleHost
		run        replay
		wantChecks int
		wantErr    string // empty: every check passes
	}{
		{"ready", mac, replay{versionCall: version, statusCall: running}, 3, ""},
		{"service stopped", mac, replay{versionCall: version, statusCall: stopped}, 3, "container system start"},
		{"cli missing", mac, replay{}, 2, "not installed"},
		{"linux host", AppleHost{Host: Host{OS: "linux", Arch: "arm64"}}, replay{}, 1, "Apple Silicon"},
		{"intel mac", AppleHost{Host: Host{OS: "darwin", Arch: "amd64"}, MacOSVersion: "27.2.1"}, replay{}, 1, "Apple Silicon"},
		{"macOS 15", AppleHost{Host: appleSilicon, MacOSVersion: "15.6"}, replay{}, 1, "macOS 26 or later"},
		{"unknown macOS", AppleHost{Host: appleSilicon}, replay{}, 1, "cannot read the macOS version"},
		{"status not json", mac, replay{versionCall: version, statusCall: {Stdout: []byte("apiserver is not running")}}, 3, "cannot read"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checks := PreflightApple(context.Background(), tc.run, tc.host)
			if len(checks) != tc.wantChecks {
				t.Fatalf("got %d checks: %+v", len(checks), checks)
			}
			err := FirstFailure(Apple, checks)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %v, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// A failed preflight never suggests a silent fallback: it names the fix or
// the explicit override.
func TestPreflightAppleStoppedServiceNamesBothRemedies(t *testing.T) {
	checks := PreflightApple(context.Background(), replay{
		versionCall: {Stdout: fixture(t, "system-version.json")},
		statusCall:  {Stdout: fixture(t, "system-status-unregistered.json")},
	}, AppleHost{Host: appleSilicon, MacOSVersion: "27.2.1"})
	err := FirstFailure(Apple, checks)
	for _, want := range []string{"container system start", "--runtime docker", `"unregistered"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want it to mention %q", err, want)
		}
	}
}

func TestExecRunnerReportsExitCodeWithoutError(t *testing.T) {
	result, err := ExecRunner{}.Run(context.Background(), "sh", "-c", "echo out; echo err >&2; exit 3")
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 3 || string(result.Stdout) != "out\n" || string(result.Stderr) != "err\n" {
		t.Fatalf("got %+v", result)
	}
	if _, err := (ExecRunner{}).Run(context.Background(), "claw-no-such-binary"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}
