package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mostlydev/clawdapus/internal/driver"
	_ "github.com/mostlydev/clawdapus/internal/driver/hermes"
	_ "github.com/mostlydev/clawdapus/internal/driver/nanobot"
	_ "github.com/mostlydev/clawdapus/internal/driver/openclaw"
	_ "github.com/mostlydev/clawdapus/internal/driver/picoclaw"
	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/engine/apple"
	"github.com/mostlydev/clawdapus/internal/pod"
)

// TestAllBuiltinDriversPlanCleanlyOnApple exercises real Materialize() output
// from every built-in driver (openclaw, hermes, nanobot, picoclaw) plus a
// cllama proxy through pod.Compile() and apple.PlanPod() so driver-generated
// healthchecks, mounts, tmpfs specs, and env layers stay Apple-compatible.
func TestAllBuiltinDriversPlanCleanlyOnApple(t *testing.T) {
	for _, tc := range []struct {
		clawType string
		env      map[string]string
		handles  map[string]*driver.HandleInfo
	}{
		{
			clawType: "openclaw",
			env:      map[string]string{"DISCORD_BOT_TOKEN": "synthetic-token", "DISCORD_BOT_ID": "12345"},
			handles:  map[string]*driver.HandleInfo{"discord": {ID: "12345", Username: "quickstart-bot"}},
		},
		{
			clawType: "hermes",
			env:      map[string]string{"DISCORD_BOT_TOKEN": "synthetic-token", "DISCORD_BOT_ID": "12345"},
			handles:  map[string]*driver.HandleInfo{"discord": {ID: "12345", Username: "hermes-bot"}},
		},
		{
			clawType: "nanobot",
			env:      map[string]string{"DISCORD_BOT_TOKEN": "synthetic-token", "DISCORD_BOT_ID": "12345"},
			handles:  map[string]*driver.HandleInfo{"discord": {ID: "12345", Username: "nanobot-bot"}},
		},
		{
			clawType: "picoclaw",
			env:      map[string]string{"TELEGRAM_BOT_TOKEN": "synthetic-token"},
			handles:  map[string]*driver.HandleInfo{"telegram": {ID: "12345", Username: "picoclaw-bot"}},
		},
	} {
		t.Run(tc.clawType, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			agentPath := filepath.Join(dir, "AGENTS.md")
			if err := os.WriteFile(agentPath, []byte("# Test agent\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runtimeDir := filepath.Join(dir, ".claw-runtime")
			svcRuntimeDir := filepath.Join(runtimeDir, "assistant")
			if err := os.MkdirAll(svcRuntimeDir, 0o777); err != nil {
				t.Fatal(err)
			}
			cllamaCtxDir := filepath.Join(runtimeDir, "context")
			cllamaAuthDir := filepath.Join(dir, ".claw-auth")
			for _, d := range []string{cllamaCtxDir, cllamaAuthDir} {
				if err := os.MkdirAll(d, 0o777); err != nil {
					t.Fatal(err)
				}
			}

			podYAML := `
x-claw:
  pod: driver-apple-plan
services:
  assistant:
    image: fake-` + tc.clawType + `:latest
    x-claw:
      agent: ./AGENTS.md
      cllama: passthrough
`
			p, err := pod.Parse(strings.NewReader(podYAML))
			if err != nil {
				t.Fatalf("parse pod: %v", err)
			}
			p.DisableClawdash = true

			rc := &driver.ResolvedClaw{
				ServiceName:   "assistant",
				ClawType:      tc.clawType,
				AgentHostPath: agentPath,
				Models:        map[string]string{"primary": "openrouter/anthropic/claude-sonnet-5"},
				Cllama:        []string{"passthrough"},
				CllamaToken:   "assistant:synthetic-secret",
				Handles:       tc.handles,
				Environment:   tc.env,
				Count:         1,
			}
			d, err := driver.Lookup(tc.clawType)
			if err != nil {
				t.Fatalf("lookup %s: %v", tc.clawType, err)
			}
			if err := d.Validate(rc); err != nil {
				t.Fatalf("validate %s: %v", tc.clawType, err)
			}
			res, err := d.Materialize(rc, driver.MaterializeOpts{
				RuntimeDir: svcRuntimeDir,
				StateDir:   filepath.Join(dir, ".claw-memory", "assistant"),
				PodName:    p.Name,
			})
			if err != nil {
				t.Fatalf("materialize %s: %v", tc.clawType, err)
			}

			proxies := []pod.CllamaProxyConfig{{
				ProxyType:      "passthrough",
				Image:          "ghcr.io/mostlydev/cllama:v0.18.0",
				ContextHostDir: cllamaCtxDir,
				AuthHostDir:    cllamaAuthDir,
				Environment:    map[string]string{"OPENROUTER_API_KEY": "synthetic-key"},
			}}
			compiled, err := pod.Compile(p, map[string]*driver.MaterializeResult{"assistant": res}, proxies...)
			if err != nil {
				t.Fatalf("compile %s: %v", tc.clawType, err)
			}

			podFile := filepath.Join(dir, "claw-pod.yml")
			state, err := engine.NewState(engine.Apple, p.Name, podFile)
			if err != nil {
				t.Fatalf("new state: %v", err)
			}

			// Mirror applyAppleCompiledPod's trusted file collection.
			trusted := map[string]bool{}
			for _, mount := range res.Mounts {
				src := filepath.Clean(mount.HostPath)
				if mount.ReadOnly &&
					(mount.ContainerPath == "/claw/AGENTS.md" || mount.ContainerPath == "/claw/CLAWDAPUS.md") &&
					strings.HasPrefix(src, svcRuntimeDir+string(filepath.Separator)) {
					trusted[src] = true
				}
			}

			plan, err := apple.PlanPod(compiled, apple.PlanOptions{
				State:                state,
				Environment:          tc.env,
				TrustedFiles:         trusted,
				DriverTypes:          map[string]string{"assistant": tc.clawType},
				AllowImplicitProxyVM: true,
			})
			if err != nil {
				t.Fatalf("PlanPod(%s) failed: %v", tc.clawType, err)
			}
			if len(plan.Services) != 2 {
				t.Fatalf("PlanPod(%s) services = %d, want 2 (cllama + assistant)", tc.clawType, len(plan.Services))
			}
		})
	}
}

func TestPrepareAppleOpenClawStatePermissions(t *testing.T) {
	dir := t.TempDir()
	rootState := filepath.Join(dir, "root-state")
	nonRootState := filepath.Join(dir, "nonroot-state")
	for _, p := range []string{rootState, nonRootState} {
		if err := os.MkdirAll(p, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o777); err != nil {
			t.Fatal(err)
		}
	}

	compiled := &pod.CompiledPod{
		Services: []pod.CompiledService{
			{Name: "assistant", BaseName: "assistant", User: ""},
			{Name: "nonroot", BaseName: "nonroot", User: "1000:1000"},
		},
	}
	results := map[string]*driver.MaterializeResult{
		"assistant": {Mounts: []driver.Mount{{HostPath: rootState, ContainerPath: "/root/.openclaw/state"}}},
		"nonroot":   {Mounts: []driver.Mount{{HostPath: nonRootState, ContainerPath: "/root/.openclaw/state"}}},
	}
	resolved := map[string]*driver.ResolvedClaw{
		"assistant": {ClawType: "openclaw"},
		"nonroot":   {ClawType: "openclaw"},
	}

	if err := prepareAppleOpenClawStatePermissions(compiled, results, resolved); err != nil {
		t.Fatalf("prepareAppleOpenClawStatePermissions: %v", err)
	}
	rootInfo, err := os.Stat(rootState)
	if err != nil {
		t.Fatal(err)
	}
	if got := rootInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("root openclaw state perm = %#o, want 0700", got)
	}
	nonRootInfo, err := os.Stat(nonRootState)
	if err != nil {
		t.Fatal(err)
	}
	if got := nonRootInfo.Mode().Perm(); got != 0o777 {
		t.Fatalf("non-root openclaw state perm = %#o, want 0777", got)
	}
}
