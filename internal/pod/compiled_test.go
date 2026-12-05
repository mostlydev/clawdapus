package pod

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCompilePodTopologyAndRuntimeInputs(t *testing.T) {
	p, results, proxy := compiledPodFixture(t)
	plan, err := Compile(p, results, proxy)
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, service := range plan.Services {
		names = append(names, service.Name)
	}
	if want := []string{"api", "bot-0", "bot-1", "claw-api", "claw-wall", "clawdash", "cllama"}; !slices.Equal(names, want) {
		t.Fatalf("compiled services = %v, want %v", names, want)
	}
	bot := plan.Services[2]
	if bot.BaseName != "bot" || bot.Ordinal == nil || *bot.Ordinal != 1 || bot.CllamaProxy != "cllama" {
		t.Fatal("compiled bot is missing its base identity, ordinal or proxy")
	}
	if !slices.Equal(bot.ServiceSurfaces, []string{"api"}) || len(bot.DependsOn) != 1 ||
		bot.DependsOn[0].Name != "api" || bot.DependsOn[0].Options["condition"] != "service_started" {
		t.Fatal("compiled bot is missing its provider dependency")
	}
	if len(plan.Networks) != 3 || plan.Networks[1].Name != RunNetworkKey ||
		plan.Networks[1].Options["internal"] != true || len(plan.Volumes) != 2 {
		t.Fatal("compiled networks or named volumes differ")
	}
	if bot.ReadOnly == nil || !*bot.ReadOnly || bot.Restart != "on-failure" ||
		bot.StopGracePeriod != "7s" || !slices.Equal(bot.Tmpfs, []string{"/initial", "/tmp"}) {
		t.Fatal("compiled bot settings lost a driver default or user override")
	}
	if len(bot.Mounts) != 4 || bot.Mounts[0].Type != "volume" || bot.Mounts[0].Source != "app-state" ||
		bot.Mounts[1].Target != "/config" || bot.Mounts[1].ReadOnly ||
		bot.Mounts[2].Source != "/fixture/skill1" || bot.Mounts[2].Target != "/config/skill" || !bot.Mounts[2].ReadOnly {
		t.Fatal("compiled bot lost nested mounts or ordinal overlay")
	}
	if len(bot.Ports) != 2 || bot.Ports[0].HostIP != "::1" || bot.Ports[0].Published != "18080" ||
		bot.Ports[0].Target != "8080" || bot.Ports[1].Target != "53" || bot.Ports[1].Protocol != "udp" {
		t.Fatal("compiled bot lost published port settings")
	}
	if bot.Healthcheck == nil || !slices.Equal(bot.Healthcheck.Test, []string{"CMD", "/user-health"}) {
		t.Fatal("user healthcheck did not take precedence")
	}
	env := bot.RuntimeEnvironment()
	if !env["FROM_SHELL"].Inherit || env["EMPTY"] != (RuntimeEnvValue{}) ||
		env["ROUTE"].Value != "${ROUTE:-fallback}" || env["CLLAMA_TOKEN"].Value != "fixture-token-one" ||
		env["CLAW_SELF_HISTORY_TOKEN"].Value != env["CLLAMA_TOKEN"].Value || env["DRIVER_KEY"].Value != "fixture-driver-value" {
		t.Fatal("runtime environment lost input precedence or interpolation")
	}
	if plan.ExtraCompose()["x-example"] == nil || plan.Services[0].ExtraCompose()["command"] == nil {
		t.Fatal("Compose-only fields were discarded")
	}

	// Neither mutating the original inputs nor inspecting Compose fields
	// changes the compiled snapshot.
	p.Services["bot"].Claw.CllamaTokens["bot-1"] = "changed"
	bot.ComposeFields()["environment"].(map[string]interface{})["CLLAMA_TOKEN"] = "changed"
	if got := bot.RuntimeEnvironment()["CLLAMA_TOKEN"]; got.Value != "fixture-token-one" {
		t.Fatal("compiled environment was aliased to mutable inputs")
	}
}

func TestCompiledPlanSerializationOmitsRuntimeInputs(t *testing.T) {
	p, results, proxy := compiledPodFixture(t)
	plan, err := Compile(p, results, proxy)
	if err != nil {
		t.Fatal(err)
	}
	for _, encode := range []func(interface{}) ([]byte, error){json.Marshal, yaml.Marshal} {
		payload, err := encode(plan)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{
			"fixture-top-level-value", "fixture-user-value", "fixture-driver-value", "fixture-token-zero",
			"fixture-token-one", "fixture-proxy-value", "fixture-api-value", "fixture-wall-value", "${ROUTE:-fallback}",
		} {
			if bytes.Contains(payload, []byte(private)) {
				t.Fatal("serialization includes a runtime input or Compose passthrough value")
			}
		}
	}
}
