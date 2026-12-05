package pod

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/mostlydev/clawdapus/internal/driver"
	"gopkg.in/yaml.v3"
)

type CllamaProxyConfig struct {
	ProxyType             string            // e.g. "passthrough", "policy"
	Image                 string            // e.g. ghcr.io/mostlydev/cllama:latest
	ContextHostDir        string            // host path for shared context dir
	AuthHostDir           string            // host path for provider auth state
	SessionHistoryHostDir string            // host path for session history dir (optional)
	GovernanceHostDir     string            // host path for governance override dir (optional, read-only in proxy)
	RevocationHostDir     string            // host path for the proxy-owned durable revocation ledger (rw)
	DashboardPort         string            // host port published to proxy UI :8081 (default "8181")
	DashboardBind         string            // host publication IP; empty preserves Docker default
	Environment           map[string]string // proxy-only env (e.g. CLAW_POD, provider keys)
	PodName               string
}

type ClawdashConfig struct {
	Image              string            // e.g. ghcr.io/mostlydev/clawdash:latest
	Addr               string            // e.g. :8082
	HostBind           string            // host publication IP, separate from container Addr
	ManifestHostPath   string            // host path to pod-manifest.json
	DockerSockHostPath string            // host path to docker socket
	CllamaCostsURL     string            // external costs URL for operator browser
	Environment        map[string]string // extra env vars (e.g. schedule client auth)
	PodName            string
}

type ClawAPIConfig struct {
	Image              string // e.g. ghcr.io/mostlydev/claw-api:latest
	Addr               string // e.g. :8080
	ManifestHostPath   string // host path to pod-manifest.json
	ScheduleHostPath   string // host path to schedule.json
	PrincipalsHostPath string // host path to principals.json
	DockerSockHostPath string // host path to docker socket
	GovernanceHostPath string // host path to .claw-governance/ dir (write plane override files)
	ContextHostDir     string // host path to .claw-runtime/context/
	CllamaAPIURL       string // internal cllama UI/API URL for context snapshots
	CllamaAPIToken     string // CLLAMA_UI_TOKEN for internal cllama snapshot calls
	PodName            string
	Environment        map[string]string // extra env vars (e.g. CLAW_ALERT_* thresholds)
}

// EmitCompose compiles a pod and renders the existing Docker Compose artifact.
func EmitCompose(p *Pod, results map[string]*driver.MaterializeResult, proxies ...CllamaProxyConfig) (string, error) {
	plan, err := Compile(p, results, proxies...)
	if err != nil {
		return "", err
	}
	return EmitComposeFromCompiled(plan)
}

// EmitComposeFromCompiled renders the Compose representation, including its
// original passthrough syntax and environment interpolation.
func EmitComposeFromCompiled(plan *CompiledPod) (string, error) {
	root := plan.ComposeFields()
	services := make(map[string]interface{}, len(plan.Services))
	for _, service := range plan.Services {
		services[service.Name] = service.ComposeFields()
	}
	root["services"] = services
	data, err := yaml.Marshal(root)
	if err != nil {
		return "", fmt.Errorf("emit compose: %w", err)
	}
	return string(data), nil
}

// RunNetworkKey is the compose network key for the per-run worker network.
const RunNetworkKey = "claw-runs"

func sortedServiceNames(services map[string]*Service) []string {
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func mcpStdioEnv(block *MCPStdioBlock) (map[string]string, error) {
	if block == nil {
		return nil, nil
	}
	args, err := json.Marshal(block.Args)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"CLAW_MCP_STDIO_COMMAND": block.Command,
		"CLAW_MCP_STDIO_ARGS":    string(args),
	}, nil
}

// computeHandleEnvs collects handles from all claw services and builds the
// pod-wide CLAW_HANDLE_<SERVICE>_<PLATFORM>_* env var map.
func computeHandleEnvs(services map[string]*Service) map[string]string {
	envs := make(map[string]string)

	// Sort service names for determinism
	names := make([]string, 0, len(services))
	for n := range services {
		names = append(names, n)
	}
	sort.Strings(names)

	for _, name := range names {
		svc := services[name]
		if svc.Claw == nil || len(svc.Claw.Handles) == 0 {
			continue
		}

		svcKey := strings.ToUpper(strings.ReplaceAll(name, "-", "_"))

		// Sort platforms for determinism
		platforms := make([]string, 0, len(svc.Claw.Handles))
		for p := range svc.Claw.Handles {
			platforms = append(platforms, p)
		}
		sort.Strings(platforms)

		for _, platform := range platforms {
			info := svc.Claw.Handles[platform]
			if info == nil {
				continue
			}
			pfx := "CLAW_HANDLE_" + svcKey + "_" + strings.ToUpper(platform)

			envs[pfx+"_ID"] = info.ID

			if info.Username != "" {
				envs[pfx+"_USERNAME"] = info.Username
			}

			if len(info.Guilds) > 0 {
				ids := make([]string, 0, len(info.Guilds))
				for _, g := range info.Guilds {
					ids = append(ids, g.ID)
				}
				envs[pfx+"_GUILDS"] = strings.Join(ids, ",")
			}

			if jsonBytes, err := json.Marshal(info); err == nil {
				envs[pfx+"_JSON"] = string(jsonBytes)
			}
		}
	}

	return envs
}

func surfaceAccessMode(surface driver.ResolvedSurface) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(surface.AccessMode))
	switch mode {
	case "", "read-write", "rw":
		return "rw", nil
	case "read-only", "ro":
		return "ro", nil
	default:
		return "", fmt.Errorf("surface %s://%s has unsupported access mode %q", surface.Scheme, surface.Target, surface.AccessMode)
	}
}

// ClawdashHostPort returns the numeric host port derived from the given
// CLAWDASH_ADDR-style value (e.g. ":8082" or "0.0.0.0:9000"). It falls back
// to the default port when the value cannot be parsed.
func ClawdashHostPort(addr string) string {
	return clawdashPort(addr)
}

func clawdashPort(addr string) string {
	port := strings.TrimSpace(addr)
	if strings.HasPrefix(addr, ":") {
		port = strings.TrimPrefix(addr, ":")
	}
	if strings.Count(addr, ":") > 0 {
		_, parsedPort, err := net.SplitHostPort(addr)
		if err == nil && strings.TrimSpace(parsedPort) != "" {
			port = parsedPort
		}
	}
	value, err := strconv.Atoi(strings.TrimSpace(port))
	if err != nil || value < 1 || value > 65535 {
		return "8082"
	}
	return strconv.Itoa(value)
}

func clawAPIPort(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "8080"
	}
	if strings.HasPrefix(addr, ":") {
		return strings.TrimPrefix(addr, ":")
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil || strings.TrimSpace(port) == "" {
		return "8080"
	}
	return port
}

func hostPortOrDefault(port, fallback string) string {
	value, err := strconv.Atoi(strings.TrimSpace(port))
	if err != nil || value < 1 || value > 65535 {
		value, err = strconv.Atoi(strings.TrimSpace(fallback))
		if err != nil || value < 1 || value > 65535 {
			return "8181"
		}
	}
	return strconv.Itoa(value)
}

func clawAPIEnvironment(cfg *ClawAPIConfig, addr string) map[string]string {
	env := map[string]string{
		"CLAW_API_ADDR":       addr,
		"CLAW_API_MANIFEST":   "/claw/pod-manifest.json",
		"CLAW_API_PRINCIPALS": "/claw/principals.json",
		"CLAW_GOVERNANCE_DIR": "/claw-governance",
		"CLAW_POD":            cfg.PodName,
	}
	if strings.TrimSpace(cfg.ScheduleHostPath) != "" {
		env["CLAW_API_SCHEDULE_MANIFEST"] = "/claw/schedule.json"
	}
	if strings.TrimSpace(cfg.ContextHostDir) != "" {
		env["CLAW_CONTEXT_ROOT"] = "/claw/context"
	}
	if strings.TrimSpace(cfg.CllamaAPIURL) != "" {
		env["CLAW_CLLAMA_API_URL"] = strings.TrimSpace(cfg.CllamaAPIURL)
	}
	if strings.TrimSpace(cfg.CllamaAPIToken) != "" {
		env["CLAW_CLLAMA_API_TOKEN"] = strings.TrimSpace(cfg.CllamaAPIToken)
	}
	for k, v := range cfg.Environment {
		env[k] = v
	}
	return env
}
