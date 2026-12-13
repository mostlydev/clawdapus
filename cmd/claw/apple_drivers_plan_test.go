package main

import (
	"context"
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
			wantMem := map[string]string{"openclaw": "4G", "hermes": "2G", "nanobot": "2G", "picoclaw": ""}[tc.clawType]
			for _, svc := range plan.Services {
				if svc.Name == "assistant" && svc.Memory != wantMem {
					t.Fatalf("PlanPod(%s) assistant Memory = %q, want %q", tc.clawType, svc.Memory, wantMem)
				}
			}
		})
	}
}

func TestPrepareAppleOpenClawStatePermissions(t *testing.T) {
	dir := t.TempDir()
	rootImgState := filepath.Join(dir, "root-img-state")
	emptyImgState := filepath.Join(dir, "empty-img-state")
	nonRootImgState := filepath.Join(dir, "nonroot-img-state")
	nonRootComposeState := filepath.Join(dir, "nonroot-compose-state")
	rootOverrideState := filepath.Join(dir, "root-override-state")
	for _, p := range []string{rootImgState, emptyImgState, nonRootImgState, nonRootComposeState, rootOverrideState} {
		if err := os.MkdirAll(p, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o777); err != nil {
			t.Fatal(err)
		}
	}

	compiled := &pod.CompiledPod{
		Services: []pod.CompiledService{
			{Name: "root-img", BaseName: "root-img", Image: "openclaw-root:latest", User: ""},
			{Name: "empty-img", BaseName: "empty-img", Image: "openclaw-empty:latest", User: ""},
			{Name: "nonroot-img", BaseName: "nonroot-img", Image: "openclaw-uid1000:latest", User: ""},
			{Name: "nonroot-compose", BaseName: "nonroot-compose", Image: "openclaw-root:latest", User: "1000:1000"},
			{Name: "root-override", BaseName: "root-override", Image: "openclaw-uid1000:latest", User: "0:1000"},
		},
	}
	results := map[string]*driver.MaterializeResult{
		"root-img":        {Mounts: []driver.Mount{{HostPath: rootImgState, ContainerPath: "/root/.openclaw/state"}}},
		"empty-img":       {Mounts: []driver.Mount{{HostPath: emptyImgState, ContainerPath: "/root/.openclaw/state"}}},
		"nonroot-img":     {Mounts: []driver.Mount{{HostPath: nonRootImgState, ContainerPath: "/root/.openclaw/state"}}},
		"nonroot-compose": {Mounts: []driver.Mount{{HostPath: nonRootComposeState, ContainerPath: "/root/.openclaw/state"}}},
		"root-override":   {Mounts: []driver.Mount{{HostPath: rootOverrideState, ContainerPath: "/root/.openclaw/state"}}},
	}
	resolved := map[string]*driver.ResolvedClaw{
		"root-img":        {ClawType: "openclaw"},
		"empty-img":       {ClawType: "openclaw"},
		"nonroot-img":     {ClawType: "openclaw"},
		"nonroot-compose": {ClawType: "openclaw"},
		"root-override":   {ClawType: "openclaw"},
	}
	images := &appleCompilerStore{
		inventory: map[string]engine.ImageInfo{
			"openclaw-root:latest":    {ID: "sha256:aaa", User: "root"},
			"openclaw-empty:latest":   {ID: "sha256:ccc", User: ""},
			"openclaw-uid1000:latest": {ID: "sha256:bbb", User: "1000:1000"},
		},
	}

	if err := prepareAppleOpenClawStatePermissions(context.Background(), compiled, results, resolved, images); err != nil {
		t.Fatalf("prepareAppleOpenClawStatePermissions: %v", err)
	}
	for name, tc := range map[string]struct {
		path string
		want os.FileMode
	}{
		"root image default":        {rootImgState, 0o700},
		"empty image user default":  {emptyImgState, 0o700},
		"non-root image default":    {nonRootImgState, 0o777},
		"explicit compose non-root": {nonRootComposeState, 0o777},
		"explicit compose root":     {rootOverrideState, 0o700},
	} {
		info, err := os.Stat(tc.path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := info.Mode().Perm(); got != tc.want {
			t.Fatalf("%s: state perm = %#o, want %#o", name, got, tc.want)
		}
	}
}
