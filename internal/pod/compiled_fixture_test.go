package pod

import (
	"os"
	"strings"
	"testing"

	"github.com/mostlydev/clawdapus/internal/driver"
)

func compiledPodFixture(t *testing.T) (*Pod, map[string]*driver.MaterializeResult, CllamaProxyConfig) {
	t.Helper()
	p, err := Parse(strings.NewReader(`
x-claw:
  pod: compiled-fixture
x-example:
  opaque: fixture-top-level-value
networks:
  provider-net:
    driver: bridge
volumes:
  app-state:
    driver: local
services:
  api:
    image: api:fixture
    command: ["serve", "${LISTEN:-127.0.0.1}"]
    networks:
      provider-net:
        aliases: [model-api]
  bot:
    image: bot:fixture
    x-claw:
      count: 2
      surfaces: [service://api, volume://documents]
    depends_on:
      api:
        condition: service_started
    environment:
      - FROM_SHELL
      - EMPTY=
      - ROUTE=${ROUTE:-fallback}
      - USER_KEY=fixture-user-value
    labels:
      provider.mode: test
    healthcheck:
      test: ["CMD", "/user-health"]
      interval: 3s
    stop_grace_period: 7s
    tmpfs: [/initial]
    ports:
      - "[::1]:18080:8080/tcp"
      - target: 53
        published: "1053"
        protocol: udp
    volumes:
      - type: volume
        source: app-state
        target: /app
`))
	if err != nil {
		t.Fatal(err)
	}
	// The caller inserts claw-wall as an ordinary service before compilation.
	p.Services["claw-wall"] = &Service{
		Image:       "wall:fixture",
		Environment: map[string]string{"CLAW_WALL_TOKENS": "fixture-wall-value"},
		Compose: map[string]interface{}{
			"networks": []string{"claw-internal"},
			"labels":   map[string]string{"claw.role": "conversation-wall"},
		},
	}
	p.Services["bot"].Claw.Cllama = []string{"passthrough"}
	p.Services["bot"].Claw.CllamaTokens = map[string]string{
		"bot-0": "fixture-token-zero",
		"bot-1": "fixture-token-one",
	}
	p.RunNetwork = "run-fixture"
	p.ClawAPI = &ClawAPIConfig{
		Image: "api-sidecar:fixture", PodName: p.Name,
		ManifestHostPath: "/fixture/manifest", PrincipalsHostPath: "/fixture/principals",
		CllamaAPIToken: "fixture-api-value",
	}
	p.Clawdash = &ClawdashConfig{
		Image: "dash:fixture", PodName: p.Name, Addr: ":8082", HostBind: "127.0.0.1",
		ManifestHostPath: "/fixture/manifest",
	}
	results := map[string]*driver.MaterializeResult{
		"bot": {
			ReadOnly: true, Restart: "on-failure", StopGracePeriod: "5s",
			Environment: map[string]string{"DRIVER_KEY": "fixture-driver-value"},
			Tmpfs:       []string{"/tmp"},
			Healthcheck: &driver.Healthcheck{Test: []string{"CMD", "/driver-health"}},
			Mounts: []driver.Mount{
				{HostPath: "/fixture/config", ContainerPath: "/config"},
				{HostPathByService: map[string]string{"bot-0": "/fixture/skill0", "bot-1": "/fixture/skill1"},
					ContainerPath: "/config/skill", ReadOnly: true},
			},
		},
	}
	proxy := CllamaProxyConfig{
		ProxyType: "passthrough", Image: "proxy:fixture", PodName: p.Name,
		ContextHostDir: "/fixture/context", AuthHostDir: "/fixture/auth",
		Environment: map[string]string{"PROVIDER_KEY": "fixture-proxy-value"},
	}
	return p, results, proxy
}

func TestCompiledComposeFixtureParity(t *testing.T) {
	p, results, proxy := compiledPodFixture(t)
	got, err := EmitCompose(p, results, proxy)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/compiled-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatal("Compose output differs from the pre-extraction fixture")
	}
}
