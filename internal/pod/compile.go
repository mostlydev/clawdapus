package pod

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mostlydev/clawdapus/internal/cllama"
	"github.com/mostlydev/clawdapus/internal/driver"
)

// Compile resolves the pod topology and driver materialization into one plan.
func Compile(p *Pod, results map[string]*driver.MaterializeResult, proxies ...CllamaProxyConfig) (*CompiledPod, error) {
	root := deepCopyMap(p.Compose)
	delete(root, "services")
	services := make(map[string]CompiledService)
	addedVolumes := make(map[string]interface{})

	// Track whether any claw service exists to conditionally add network
	hasClaw := false

	// Collect service surface targets — non-claw services that need claw-internal network
	serviceSurfaceTargets := make(map[string]struct{})
	for _, svc := range p.Services {
		if svc.Claw == nil {
			continue
		}
		for _, surface := range svc.Claw.Surfaces {
			if surface.Scheme == "service" {
				serviceSurfaceTargets[strings.TrimSpace(surface.Target)] = struct{}{}
			}
		}
	}

	// Compute pod-wide CLAW_HANDLE_* env vars from all claw service handles.
	// These are injected into every service (claw and non-claw) at lowest priority.
	handleEnvs := computeHandleEnvs(p.Services)

	// Sort service names for deterministic output
	serviceNames := sortedServiceNames(p.Services)

	for _, name := range serviceNames {
		svc := p.Services[name]
		if svc.IsPerRun() {
			// Per-run templates are compiled by claw up and instantiated as
			// separate Compose projects by the run supervisor.
			continue
		}
		isClaw := svc.Claw != nil
		result := results[name]
		explicitResult := result != nil
		if result == nil {
			// Fail-closed defaults apply only to Claw-managed services.
			if svc.IsMCPStdioSidecar() {
				result = &driver.MaterializeResult{
					Restart: "on-failure",
				}
			} else if isClaw {
				result = &driver.MaterializeResult{
					ReadOnly: true,
					Restart:  "on-failure",
				}
			} else {
				result = &driver.MaterializeResult{}
			}
		}

		if isClaw {
			hasClaw = true
		}

		count := 1
		if svc.Claw != nil && svc.Claw.Count > 0 {
			count = svc.Claw.Count
		}
		if count > 1 {
			if _, hasContainerName := svc.Compose["container_name"]; hasContainerName {
				return nil, fmt.Errorf("service %q: x-claw.count > 1 is incompatible with compose container_name", name)
			}
		}

		// Collect volume surfaces for this service
		var volumeMounts []interface{}
		if svc.Claw != nil {
			for _, surface := range svc.Claw.Surfaces {
				surfaceURI := surface.Scheme + "://" + surface.Target

				switch surface.Scheme {
				case "volume":
					accessMode, err := surfaceAccessMode(surface)
					if err != nil {
						return nil, fmt.Errorf("service %q: %w", name, err)
					}
					volName := strings.TrimSpace(surface.Target)
					if volName == "" {
						return nil, fmt.Errorf("service %q: volume surface %q is missing target", name, surfaceURI)
					}
					addedVolumes[volName] = nil // top-level volume declaration
					volumeMounts = append(volumeMounts, fmt.Sprintf("%s:/mnt/%s:%s", volName, volName, accessMode))

				case "host":
					accessMode, err := surfaceAccessMode(surface)
					if err != nil {
						return nil, fmt.Errorf("service %q: %w", name, err)
					}
					hostPath := strings.TrimSpace(surface.Target)
					if hostPath == "" {
						return nil, fmt.Errorf("service %q: host surface %q is missing path", name, surfaceURI)
					}
					if !strings.HasPrefix(hostPath, "/") {
						return nil, fmt.Errorf("service %q: host surface %q must use an absolute host path", name, surfaceURI)
					}
					volumeMounts = append(volumeMounts, fmt.Sprintf("%s:%s:%s", hostPath, hostPath, accessMode))

				case "service", "channel", "egress":
					if surface.Scheme == "service" {
						target := strings.TrimSpace(surface.Target)
						if target == "" {
							return nil, fmt.Errorf("service %q: service surface %q has empty target", name, surfaceURI)
						}
						if _, ok := p.Services[target]; !ok && !(p.ClawAPI != nil && target == "claw-api") {
							return nil, fmt.Errorf("service %q: service surface %q targets unknown service %q", name, surfaceURI, target)
						}
					}

					if strings.TrimSpace(surface.AccessMode) != "" {
						return nil, fmt.Errorf("service %q: surface %q does not support access mode %q", name, surfaceURI, surface.AccessMode)
					}
					// Topology only; no compose mounts.

				default:
					return nil, fmt.Errorf("service %q: unsupported surface scheme %q in %q", name, surface.Scheme, surfaceURI)
				}
			}
		}

		// Expand count into ordinal-named services
		for ordinal := 0; ordinal < count; ordinal++ {
			serviceName := name
			if count > 1 {
				serviceName = fmt.Sprintf("%s-%d", name, ordinal)
			}

			serviceOut := deepCopyMap(svc.Compose)
			if svc.Image != "" {
				serviceOut["image"] = svc.Image
			}

			serviceLabels := map[string]string{
				"claw.pod":     p.Name,
				"claw.service": name,
			}
			if count > 1 {
				serviceLabels["claw.ordinal"] = fmt.Sprintf("%d", ordinal)
			}
			labels, err := mergedLabels(serviceOut["labels"], serviceLabels)
			if err != nil {
				return nil, fmt.Errorf("service %q: labels: %w", serviceName, err)
			}
			if len(labels) > 0 {
				serviceOut["labels"] = labels
			}

			attachClawInternal := isClaw
			if isClaw {
				hasClaw = true
			} else if _, isTarget := serviceSurfaceTargets[name]; isTarget {
				attachClawInternal = true
			}
			if attachClawInternal {
				networks, err := mergedNetworks(serviceOut["networks"], "claw-internal")
				if err != nil {
					return nil, fmt.Errorf("service %q: networks: %w", serviceName, err)
				}
				serviceOut["networks"] = networks
			}

			// Tmpfs
			if len(result.Tmpfs) > 0 {
				tmpfs, err := appendedSequence(serviceOut["tmpfs"], stringsToInterfaces(result.Tmpfs))
				if err != nil {
					return nil, fmt.Errorf("service %q: tmpfs: %w", serviceName, err)
				}
				serviceOut["tmpfs"] = tmpfs
			}
			if trimmed := strings.TrimSpace(result.User); trimmed != "" {
				if _, exists := serviceOut["user"]; !exists {
					serviceOut["user"] = trimmed
				}
			}

			// Mounts from driver
			var mounts []interface{}
			for _, m := range result.Mounts {
				hostPath := m.HostPath
				if len(m.HostPathByService) > 0 {
					selected, ok := m.HostPathByService[serviceName]
					if !ok {
						selected, ok = m.HostPathByService[name]
					}
					if !ok || strings.TrimSpace(selected) == "" {
						return nil, fmt.Errorf("service %q: no host path for mount %q", serviceName, m.ContainerPath)
					}
					hostPath = selected
				}
				mode := "rw"
				if m.ReadOnly {
					mode = "ro"
				}
				mounts = append(mounts, fmt.Sprintf("%s:%s:%s", hostPath, m.ContainerPath, mode))
			}
			mounts = append(mounts, volumeMounts...)
			if len(mounts) > 0 {
				volumes, err := appendedSequence(serviceOut["volumes"], mounts)
				if err != nil {
					return nil, fmt.Errorf("service %q: volumes: %w", serviceName, err)
				}
				serviceOut["volumes"] = volumes
			}

			baseEnv, err := parseEnvironmentValues(serviceOut["environment"])
			if err != nil {
				return nil, fmt.Errorf("service %q: environment: %w", serviceName, err)
			}
			serviceEnv := make(map[string]string)
			for key, value := range svc.Environment {
				if _, exists := baseEnv[key]; exists {
					continue
				}
				serviceEnv[key] = value
			}
			if svc.IsMCPStdioSidecar() {
				mcpEnv, err := mcpStdioEnv(svc.Claw.MCPStdio)
				if err != nil {
					return nil, fmt.Errorf("service %q: mcp-stdio environment: %w", serviceName, err)
				}
				for key, value := range mcpEnv {
					if _, exists := baseEnv[key]; exists {
						continue
					}
					serviceEnv[key] = value
				}
			}

			// Environment: preserved compose env (lowest) < handle envs < service env fallback < driver env (highest).
			env, err := mergedEnvironment(serviceOut["environment"], handleEnvs, serviceEnv, result.Environment)
			if err != nil {
				return nil, fmt.Errorf("service %q: environment: %w", serviceName, err)
			}
			selectedToken := ""
			if isClaw && svc.Claw != nil && len(svc.Claw.CllamaTokens) > 0 {
				if tok, ok := svc.Claw.CllamaTokens[serviceName]; ok && strings.TrimSpace(tok) != "" {
					selectedToken = tok
				} else if tok, ok := svc.Claw.CllamaTokens[name]; ok && strings.TrimSpace(tok) != "" {
					selectedToken = tok
				}
				if selectedToken != "" {
					if env == nil {
						env = make(map[string]interface{})
					}
					env["CLLAMA_TOKEN"] = selectedToken
					if len(svc.Claw.Cllama) > 0 {
						env["CLAW_SELF_HISTORY_URL"] = fmt.Sprintf("http://%s:8080/history", cllama.ProxyServiceName(svc.Claw.Cllama[0]))
						env["CLAW_SELF_HISTORY_TOKEN"] = selectedToken
					}
				}
			}
			if len(env) > 0 {
				serviceOut["environment"] = env
			}

			if explicitResult || (isClaw && !svc.IsMCPStdioSidecar()) {
				serviceOut["read_only"] = result.ReadOnly
			}
			if result.Restart != "" {
				serviceOut["restart"] = result.Restart
			}

			if _, explicit := serviceOut["stop_grace_period"]; !explicit && result.StopGracePeriod != "" {
				serviceOut["stop_grace_period"] = result.StopGracePeriod
			}

			// Healthcheck: user-defined healthcheck from claw-pod.yml takes precedence
			// over the driver default. serviceOut already contains the user's compose
			// keys (deep-copied in the parser), so we only apply the driver healthcheck
			// when no user override is present.
			if _, hasUserHealthcheck := serviceOut["healthcheck"]; !hasUserHealthcheck && result.Healthcheck != nil {
				healthcheck := map[string]interface{}{
					"test":     result.Healthcheck.Test,
					"interval": result.Healthcheck.Interval,
					"timeout":  result.Healthcheck.Timeout,
					"retries":  result.Healthcheck.Retries,
				}
				if result.Healthcheck.StartPeriod != "" {
					healthcheck["start_period"] = result.Healthcheck.StartPeriod
				}
				serviceOut["healthcheck"] = healthcheck
			}

			service := compileService(serviceName, name, serviceOut)
			service.literalEnvironment = make(map[string]bool)
			for _, layer := range []map[string]string{handleEnvs, serviceEnv, result.Environment} {
				for key := range layer {
					service.literalEnvironment[key] = true
				}
			}
			if selectedToken != "" {
				for _, key := range []string{"CLLAMA_TOKEN", "CLAW_SELF_HISTORY_TOKEN", "CLAW_SELF_HISTORY_URL"} {
					if _, ok := env[key]; ok {
						service.literalEnvironment[key] = true
					}
				}
			}
			if count > 1 {
				service.Ordinal = &ordinal
			}
			if svc.Claw != nil {
				if len(svc.Claw.Cllama) > 0 {
					service.CllamaProxy = cllama.ProxyServiceName(svc.Claw.Cllama[0])
				}
				for _, surface := range svc.Claw.Surfaces {
					if surface.Scheme == "service" {
						service.ServiceSurfaces = append(service.ServiceSurfaces, strings.TrimSpace(surface.Target))
					}
				}
			}
			services[serviceName] = service
		}
	}

	for _, proxy := range proxies {
		if strings.TrimSpace(proxy.ProxyType) == "" {
			return nil, fmt.Errorf("proxy type must not be empty")
		}
		if strings.TrimSpace(proxy.Image) == "" {
			return nil, fmt.Errorf("proxy image must not be empty")
		}
		if strings.TrimSpace(proxy.ContextHostDir) == "" {
			return nil, fmt.Errorf("proxy %q context host dir must not be empty", proxy.ProxyType)
		}
		if strings.TrimSpace(proxy.AuthHostDir) == "" {
			return nil, fmt.Errorf("proxy %q auth host dir must not be empty", proxy.ProxyType)
		}

		hasClaw = true
		serviceName := cllama.ProxyServiceName(proxy.ProxyType)
		dashboardPort := hostPortOrDefault(proxy.DashboardPort, "8181")
		publication, err := dashboardPortMapping(proxy.DashboardBind, dashboardPort, "8081")
		if err != nil {
			return nil, err
		}
		env := map[string]string{
			"CLAW_CONTEXT_ROOT": "/claw/context",
			"CLAW_AUTH_DIR":     "/claw/auth",
		}
		for k, v := range proxy.Environment {
			env[k] = v
		}
		if proxy.SessionHistoryHostDir != "" {
			env["CLAW_SESSION_HISTORY_DIR"] = "/claw/session-history"
		}
		if proxy.GovernanceHostDir != "" {
			env["CLAW_GOVERNANCE_DIR"] = "/claw/governance"
		}
		if proxy.RevocationHostDir != "" {
			env["CLAW_REVOCATION_DIR"] = "/claw/revocations"
		}

		volumes := []string{
			fmt.Sprintf("%s:/claw/context:ro", proxy.ContextHostDir),
			fmt.Sprintf("%s:/claw/auth:rw", proxy.AuthHostDir),
		}
		if proxy.SessionHistoryHostDir != "" {
			volumes = append(volumes, fmt.Sprintf("%s:/claw/session-history:rw", proxy.SessionHistoryHostDir))
		}
		if proxy.GovernanceHostDir != "" {
			volumes = append(volumes, fmt.Sprintf("%s:/claw/governance:ro", proxy.GovernanceHostDir))
		}
		if proxy.RevocationHostDir != "" {
			volumes = append(volumes, fmt.Sprintf("%s:/claw/revocations:rw", proxy.RevocationHostDir))
		}
		proxyNetworks := []string{"claw-internal"}
		if p.RunNetwork != "" {
			proxyNetworks = append(proxyNetworks, RunNetworkKey)
		}

		services[serviceName] = compileService(serviceName, serviceName, map[string]interface{}{
			"image":       proxy.Image,
			"ports":       []string{publication}, // operator dashboard
			"volumes":     volumes,
			"environment": env,
			"restart":     "on-failure",
			"healthcheck": map[string]interface{}{
				"test":     []string{"CMD", cllama.ProxyHealthcheckBinary(proxy.ProxyType), "-healthcheck"},
				"interval": "15s",
				"timeout":  "5s",
				"retries":  3,
			},
			"labels": map[string]string{
				"claw.pod":        proxy.PodName,
				"claw.role":       "proxy",
				"claw.proxy.type": proxy.ProxyType,
				"claw.service":    serviceName,
			},
			"networks": proxyNetworks,
		})
	}

	if p.ClawAPI != nil {
		if strings.TrimSpace(p.ClawAPI.Image) == "" {
			return nil, fmt.Errorf("claw-api image must not be empty")
		}
		if strings.TrimSpace(p.ClawAPI.ManifestHostPath) == "" {
			return nil, fmt.Errorf("claw-api manifest host path must not be empty")
		}
		if strings.TrimSpace(p.ClawAPI.PrincipalsHostPath) == "" {
			return nil, fmt.Errorf("claw-api principals host path must not be empty")
		}

		hasClaw = true
		addr := strings.TrimSpace(p.ClawAPI.Addr)
		if addr == "" {
			addr = ":8080"
		}
		port := clawAPIPort(addr)
		socketPath := strings.TrimSpace(p.ClawAPI.DockerSockHostPath)
		if socketPath == "" {
			socketPath = "/var/run/docker.sock"
		}

		clawAPIVolumes := []string{
			fmt.Sprintf("%s:/claw/pod-manifest.json:ro", p.ClawAPI.ManifestHostPath),
			fmt.Sprintf("%s:/claw/principals.json:ro", p.ClawAPI.PrincipalsHostPath),
			fmt.Sprintf("%s:/var/run/docker.sock:ro", socketPath),
		}
		if strings.TrimSpace(p.ClawAPI.ContextHostDir) != "" {
			clawAPIVolumes = append(clawAPIVolumes, fmt.Sprintf("%s:/claw/context:ro", p.ClawAPI.ContextHostDir))
		}
		if strings.TrimSpace(p.ClawAPI.ScheduleHostPath) != "" {
			clawAPIVolumes = append(clawAPIVolumes, fmt.Sprintf("%s:/claw/schedule.json:ro", p.ClawAPI.ScheduleHostPath))
		}
		if p.ClawAPI.GovernanceHostPath != "" {
			clawAPIVolumes = append(clawAPIVolumes, fmt.Sprintf("%s:/claw-governance:rw", p.ClawAPI.GovernanceHostPath))
		}
		services["claw-api"] = compileService("claw-api", "claw-api", map[string]interface{}{
			"image":       p.ClawAPI.Image,
			"read_only":   true, // rootfs read-only; governance bind mount is separately writable
			"tmpfs":       []string{"/tmp"},
			"expose":      []string{port},
			"volumes":     clawAPIVolumes,
			"environment": clawAPIEnvironment(p.ClawAPI, addr),
			"restart":     "on-failure",
			"healthcheck": map[string]interface{}{
				"test":     []string{"CMD", "/claw-api", "-healthcheck"},
				"interval": "15s",
				"timeout":  "5s",
				"retries":  3,
			},
			"labels": map[string]string{
				"claw.pod":     p.ClawAPI.PodName,
				"claw.role":    "governance-api",
				"claw.service": "claw-api",
			},
			"networks": []string{"claw-internal"},
		})
	}

	if hasClaw && p.Clawdash != nil && !p.DisableClawdash {
		if strings.TrimSpace(p.Clawdash.Image) == "" {
			return nil, fmt.Errorf("clawdash image must not be empty")
		}
		if strings.TrimSpace(p.Clawdash.ManifestHostPath) == "" {
			return nil, fmt.Errorf("clawdash manifest host path must not be empty")
		}

		addr, err := ClawdashListenAddress(p.Clawdash.Addr)
		if err != nil {
			return nil, err
		}
		port := clawdashPort(addr)
		publication, err := dashboardPortMapping(p.Clawdash.HostBind, port, port)
		if err != nil {
			return nil, err
		}
		socketPath := strings.TrimSpace(p.Clawdash.DockerSockHostPath)
		if socketPath == "" {
			socketPath = "/var/run/docker.sock"
		}

		env := map[string]string{
			"CLAWDASH_ADDR":     addr,
			"CLAWDASH_MANIFEST": "/claw/pod-manifest.json",
			"CLAW_POD":          p.Clawdash.PodName,
		}
		if strings.TrimSpace(p.Clawdash.CllamaCostsURL) != "" {
			env["CLAWDASH_CLLAMA_COSTS_URL"] = p.Clawdash.CllamaCostsURL
		}
		for key, value := range p.Clawdash.Environment {
			env[key] = value
		}

		services["clawdash"] = compileService("clawdash", "clawdash", map[string]interface{}{
			"image":     p.Clawdash.Image,
			"ports":     []string{publication},
			"read_only": true,
			"tmpfs":     []string{"/tmp"},
			"volumes": []string{
				fmt.Sprintf("%s:/claw/pod-manifest.json:ro", p.Clawdash.ManifestHostPath),
				fmt.Sprintf("%s:/var/run/docker.sock:ro", socketPath),
			},
			"environment": env,
			"restart":     "on-failure",
			"healthcheck": map[string]interface{}{
				"test":     []string{"CMD", "/clawdash", "-healthcheck"},
				"interval": "15s",
				"timeout":  "5s",
				"retries":  3,
			},
			"labels": map[string]string{
				"claw.pod":     p.Clawdash.PodName,
				"claw.role":    "dashboard",
				"claw.service": "clawdash",
			},
			"networks": []string{"claw-internal"},
		})
	}

	if len(addedVolumes) > 0 {
		volumes, err := mergedNamedMap(root["volumes"], addedVolumes)
		if err != nil {
			return nil, fmt.Errorf("emit compose: volumes: %w", err)
		}
		root["volumes"] = volumes
	}

	// Add claw-internal network if any claw services exist.
	// Not internal: claw agents need internet access for LLM APIs, Discord, Slack, etc.
	// Service isolation is still achieved — only explicitly-attached containers can
	// communicate on this network.
	if hasClaw {
		networks, err := mergedNamedMap(root["networks"], map[string]interface{}{
			"claw-internal": map[string]interface{}{},
		})
		if err != nil {
			return nil, fmt.Errorf("emit compose: networks: %w", err)
		}
		root["networks"] = networks
	}
	if p.RunNetwork != "" {
		// Internal: per-run workers reach only cllama, never tool services,
		// other claws, or the internet directly.
		networks, err := mergedNamedMap(root["networks"], map[string]interface{}{
			RunNetworkKey: map[string]interface{}{
				"name":     p.RunNetwork,
				"internal": true,
				"labels":   map[string]string{"claw.pod": p.Name, "claw.role": "run-network"},
			},
		})
		if err != nil {
			return nil, fmt.Errorf("emit compose: networks: %w", err)
		}
		root["networks"] = networks
	}

	plan := &CompiledPod{
		Name:     p.Name,
		Networks: compileResources(root["networks"]),
		Volumes:  compileResources(root["volumes"]),
		compose:  root,
	}
	for _, name := range slices.Sorted(maps.Keys(services)) {
		service := services[name]
		if service.literalEnvironment == nil {
			service.literalEnvironment = make(map[string]bool)
			for key := range service.RuntimeEnvironment() {
				service.literalEnvironment[key] = true
			}
		}
		plan.Services = append(plan.Services, service)
	}
	return plan, nil
}
