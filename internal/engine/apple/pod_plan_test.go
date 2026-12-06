package apple

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/pod"
)

func testPlan(t *testing.T, yml string, opts PlanOptions) (*PodPlan, engine.PodRef, error) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := pod.Parse(strings.NewReader(yml))
	if err != nil {
		t.Fatal(err)
	}
	ir, err := pod.Compile(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	opts.State, err = engine.NewState(engine.Apple, ir.Name, filepath.Join(dir, "claw-pod.yml"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanPod(ir, opts)
	return plan, engine.PodRef{ArtifactPath: filepath.Join(dir, PodArtifactName)}, err
}

const twoServices = `
x-claw:
  pod: fixture
services:
  client:
    image: fake:client
    depends_on: [server]
    entrypoint: [sh, -c]
    command: ['echo "$$INPUT"']
    environment:
      INPUT: "${FIXTURE:?input missing}"
      INHERIT:
  server:
    image: fake:server
    command: 'echo "two words"'
`

func TestPodPlanOrderAndPrivateInputs(t *testing.T) {
	plan, _, err := testPlan(t, twoServices, PlanOptions{Environment: map[string]string{"FIXTURE": "test-private-value", "INHERIT": "literal-$value"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Services) != 2 || plan.Services[0].Name != "server" || plan.Services[1].Name != "client" {
		t.Fatal("wrong service order")
	}
	first, last := plan.Services[0], plan.Services[1]
	if !reflect.DeepEqual(first.command, []string{"echo", "two words"}) || !reflect.DeepEqual(last.command, []string{"-c", `echo "$INPUT"`}) {
		t.Fatalf("command argv changed: %q, %q", first.command, last.command)
	}
	if last.env["INPUT"] != "test-private-value" || last.env["INHERIT"] != "literal-$value" {
		t.Fatal("environment lost")
	}
	json, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, sentinel := range []string{"test-private-value", "literal-$value", "$INPUT", "claw-pod.yml"} {
		if strings.Contains(string(json), sentinel) || strings.Contains(strings.Join(last.args, " "), sentinel) {
			t.Fatalf("private input %q leaked into artifact or argv", sentinel)
		}
	}
}

func TestPodPlanFailsClosed(t *testing.T) {
	for _, tc := range []struct{ name, input, reason string }{
		{"cycle", strings.Replace(twoServices, "command: 'echo", "depends_on: [client]\n    command: 'echo", 1), "cycle"},
		{"privileged", strings.Replace(twoServices, "image: fake:client", "image: fake:client\n    privileged: true", 1), "privileged"},
		{"bad-health", strings.Replace(twoServices, "image: fake:client", "image: fake:client\n    healthcheck: {test: [CMD, ping], retries: '3'}", 1), "retries"},
		{"opaque-port", strings.Replace(twoServices, "image: fake:client", "image: fake:client\n    ports: ['${PORT}:8080']", 1), "ports"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := testPlan(t, tc.input, PlanOptions{Environment: map[string]string{"FIXTURE": "value"}})
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("want %s, got %v", tc.reason, err)
			}
		})
	}
}

func TestValidateNestedAppleMount(t *testing.T) {
	dir := t.TempDir()
	args := []string{"--read-only", "--mount", "type=bind,source=" + dir + ",target=/fixture,readonly"}
	files := []fileMount{{source: "ignored", target: "/fixture/contract"}}
	if err := validateFileTargets(files, args); err == nil || !strings.Contains(err.Error(), "existing regular") {
		t.Fatalf("missing target was accepted: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "contract"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateFileTargets(files, args); err != nil {
		t.Fatal(err)
	}
	files[0].target = "/etc/hosts"
	if err := validateFileTargets(files, args); err == nil {
		t.Fatal("accepted a shadow mount over hosts")
	}
}

func TestParseReadinessAcceptsComposeSafeShellSyntaxAndRejectsInterpolation(t *testing.T) {
	openclawProbe := `response="$(curl -fsS --max-time 2 http://localhost:18789/readyz 2>/dev/null)" || exec openclaw health --json >/dev/null 2>&1; printf '%s' "$$response" | jq -e 'has("ready")' >/dev/null 2>&1 || exec openclaw health --json >/dev/null 2>&1; printf '%s' "$$response" | jq -e '.ready == true' >/dev/null 2>&1`
	yml := `
x-claw:
  pod: openclaw-probe
services:
  assistant:
    image: fake:openclaw
    healthcheck:
      test:
        - CMD-SHELL
        - ` + "'" + strings.ReplaceAll(openclawProbe, "'", "''") + "'" + `
      interval: 30s
      timeout: 10s
      retries: 3
      start_period: 120s
`
	plan, _, err := testPlan(t, yml, PlanOptions{})
	if err != nil {
		t.Fatalf("PlanPod rejected OpenClaw healthcheck: %v", err)
	}
	cfg, err := parseReadiness(plan.Services[0])
	if err != nil {
		t.Fatalf("parseReadiness failed: %v", err)
	}
	wantScript := strings.ReplaceAll(openclawProbe, "$$", "$")
	wantCmd := []string{"/bin/sh", "-c", wantScript}
	if !reflect.DeepEqual(cfg.command, wantCmd) {
		t.Fatalf("command = %#v\nwant      %#v", cfg.command, wantCmd)
	}

	// Non-variable shell dollars ($?, $1, $(...)) are Compose-safe; $VAR and ${VAR} must fail.
	for _, tc := range []struct {
		name  string
		input string
		want  string
		ok    bool
	}{
		{"subshell", `echo "$(date)"`, `echo "$(date)"`, true},
		{"exit-status", `test $? -eq 0`, `test $? -eq 0`, true},
		{"positional", `awk '{print $1}'`, `awk '{print $1}'`, true},
		{"escaped-var", `echo "$$PORT"`, `echo "$PORT"`, true},
		{"escaped-then-literal-end", `echo "$$$"`, `echo "$$"`, true},
		{"unescaped-var", `echo "$PORT"`, "", false},
		{"unescaped-brace", `echo "${PORT}"`, "", false},
		{"escaped-plus-unescaped-var", `echo "$$$PORT"`, "", false},
		{"nul-byte", "echo \x00", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := unescapeComposeLiteral(tc.input)
			if tc.ok {
				if err != nil || got != tc.want {
					t.Fatalf("got (%q, %v), want (%q, nil)", got, err, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error for %q, got %q", tc.input, got)
			}
		})
	}
}

func TestPodPlanMemoryDefaultsAndOverrides(t *testing.T) {
	base := `
x-claw:
  pod: mem-fixture
services:
  app:
    image: fake:app
`
	hasMemoryArg := func(args []string, want string) bool {
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "--memory" {
				return args[i+1] == want
			}
		}
		return want == ""
	}

	for _, tc := range []struct {
		name       string
		yml        string
		driverType string
		wantMemory string
	}{
		{"openclaw-default", base, "openclaw", "4G"},
		{"hermes-default", base, "hermes", "2G"},
		{"nanobot-default", base, "nanobot", "2G"},
		{"picoclaw-default", base, "picoclaw", ""},
		{"plain-service-default", base, "", ""},
		{"mem-limit-overrides-driver", base + "    mem_limit: 2048m\n", "openclaw", "2G"},
		{"mem-limit-fractional-gib", base + "    mem_limit: 1.5g\n", "", "1536M"},
		{"mem-limit-bytes", base + "    mem_limit: 2147483648\n", "", "2G"},
		{"deploy-limit-overrides-driver", base + "    deploy:\n      resources:\n        limits:\n          memory: 3g\n", "openclaw", "3G"},
		{"matching-mem-limit-and-deploy", base + "    mem_limit: 2g\n    deploy:\n      resources:\n        limits:\n          memory: 2048m\n", "openclaw", "2G"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, _, err := testPlan(t, tc.yml, PlanOptions{DriverTypes: map[string]string{"app": tc.driverType}})
			if err != nil {
				t.Fatalf("PlanPod failed: %v", err)
			}
			svc := plan.Services[0]
			if svc.Memory != tc.wantMemory {
				t.Fatalf("Memory = %q, want %q", svc.Memory, tc.wantMemory)
			}
			if !hasMemoryArg(svc.args, tc.wantMemory) {
				t.Fatalf("args %v missing expected --memory %q", svc.args, tc.wantMemory)
			}
			rawJSON, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantMemory != "" && !strings.Contains(string(rawJSON), `"memory":"`+tc.wantMemory+`"`) {
				t.Fatalf("plan JSON missing memory %q: %s", tc.wantMemory, rawJSON)
			}
		})
	}

	for _, tc := range []struct {
		name   string
		yml    string
		reason string
	}{
		{"conflicting-limits", base + "    mem_limit: 2g\n    deploy:\n      resources:\n        limits:\n          memory: 3g\n", "conflicting"},
		{"unsupported-deploy-replicas", base + "    deploy:\n      replicas: 2\n", "deploy.replicas"},
		{"unsupported-deploy-reservations", base + "    deploy:\n      resources:\n        reservations:\n          memory: 1g\n", "deploy.resources.reservations"},
		{"unsupported-deploy-cpus", base + "    deploy:\n      resources:\n        limits:\n          cpus: '2.0'\n", "deploy.resources.limits.cpus"},
		{"zero-memory", base + "    mem_limit: 0\n", "positive"},
		{"negative-memory", base + "    mem_limit: -1g\n", "invalid"},
		{"sub-mib-memory", base + "    mem_limit: 512k\n", "at least 1 MiB"},
		{"interpolated-memory", base + "    mem_limit: '${MEM_LIMIT}'\n", "literal memory size"},
		{"unknown-unit", base + "    mem_limit: 2z\n", "unsupported memory unit"},
	} {
		t.Run("reject-"+tc.name, func(t *testing.T) {
			_, _, err := testPlan(t, tc.yml, PlanOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("expected error containing %q, got %v", tc.reason, err)
			}
		})
	}
}
