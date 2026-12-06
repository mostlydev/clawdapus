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
