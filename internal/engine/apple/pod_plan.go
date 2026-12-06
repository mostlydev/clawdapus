package apple

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/pod"
)

const PodArtifactName = "pod.generated.json"

type PlanOptions struct {
	State                engine.State
	Environment          map[string]string
	TrustedFiles         map[string]bool
	Dependencies         map[string][]string
	DriverTypes          map[string]string
	AllowImplicitProxyVM bool
}

// PodPlan is validated before contacting the Apple runtime. Only the public
// topology is serialized. Commands, environment, mount sources and runtime
// inputs remain available only in memory.
type PodPlan struct {
	PodID            string           `json:"pod_id"`
	Services         []PlannedService `json:"services"`
	Networks         []NamedResource  `json:"networks"`
	Volumes          []NamedResource  `json:"volumes,omitempty"`
	SkippedDashboard bool             `json:"skipped_dashboard,omitempty"`

	state        engine.State
	allowProxyVM bool
}

type NamedResource struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

type PlannedService struct {
	Name         string   `json:"name"`
	ID           string   `json:"id"`
	Image        string   `json:"image"`
	Dependencies []string `json:"depends_on,omitempty"`
	Networks     []string `json:"networks"`
	Ports        []string `json:"ports,omitempty"`
	Memory       string   `json:"memory,omitempty"`
	ReadOnly     bool     `json:"read_only,omitempty"`

	source      pod.CompiledService
	args        []string
	command     []string
	env         map[string]string
	files       []fileMount
	driverType  string
	waitHealthy bool
}

var dnsName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func PlanPod(compiled *pod.CompiledPod, opts PlanOptions) (*PodPlan, error) {
	if compiled == nil || opts.State.Runtime != engine.Apple || opts.State.PodID == "" || !filepath.IsAbs(opts.State.PodPath) {
		return nil, fmt.Errorf("Apple pod planning requires a compiled pod and its Apple runtime identity")
	}
	if opts.State.PodPath != filepath.Clean(opts.State.PodPath) ||
		opts.State.PodID != engine.PodID(compiled.Name, opts.State.PodPath) || opts.State.PodName != compiled.Name {
		return nil, fmt.Errorf("compiled pod does not match its Apple runtime identity")
	}
	for _, key := range slices.Sorted(maps.Keys(compiled.ExtraCompose())) {
		if key != "name" {
			return nil, fmt.Errorf("Apple runtime does not support top-level Compose field %q", key)
		}
	}

	p := &PodPlan{PodID: opts.State.PodID, state: opts.State, allowProxyVM: opts.AllowImplicitProxyVM}
	networks := map[string]string{}
	for _, resource := range compiled.Networks {
		for _, field := range slices.Sorted(maps.Keys(resource.Options)) {
			switch field {
			case "driver":
				if resource.Options[field] == "bridge" {
					continue
				}
			case "internal", "external":
				if resource.Options[field] == false {
					continue
				}
			}
			return nil, fmt.Errorf("Apple runtime does not support network %q option %q", resource.Name, field)
		}
		networks[resource.Name] = resourceID(p.PodID, "network", resource.Name)
	}

	volumes := map[string]string{}
	for _, resource := range compiled.Volumes {
		for _, field := range slices.Sorted(maps.Keys(resource.Options)) {
			if field == "driver" && resource.Options[field] == "local" {
				continue
			}
			if field == "external" && resource.Options[field] == false {
				continue
			}
			return nil, fmt.Errorf("Apple runtime does not support volume %q option %q", resource.Name, field)
		}
		volumes[resource.Name] = resourceID(p.PodID, "volume", resource.Name)
	}
	for _, name := range slices.Sorted(maps.Keys(volumes)) {
		p.Volumes = append(p.Volumes, NamedResource{Name: name, ID: volumes[name]})
	}

	services := map[string]PlannedService{}
	byBase := map[string][]string{}
	for _, svc := range compiled.Services {
		if svc.Name == "clawdash" && svc.Labels["claw.role"] == "dashboard" {
			p.SkippedDashboard = true
			continue
		}
		if svc.Name == "claw-api" || svc.Labels["claw.role"] == "governance-api" {
			return nil, fmt.Errorf("Apple runtime does not support claw-api or scheduled invocations; use --runtime docker")
		}
		if !dnsName.MatchString(svc.Name) {
			return nil, fmt.Errorf("Apple service %q must be a lowercase DNS name", svc.Name)
		}
		if _, duplicate := services[svc.Name]; duplicate {
			return nil, fmt.Errorf("duplicate Apple service %q", svc.Name)
		}
		if len(svc.Networks) == 0 && networks["default"] == "" {
			networks["default"] = resourceID(p.PodID, "network", "default")
		}
		service, err := compilePodService(svc, opts, networks, volumes)
		if err != nil {
			return nil, fmt.Errorf("service %q: %w", svc.Name, err)
		}
		services[svc.Name] = service
		byBase[svc.BaseName] = append(byBase[svc.BaseName], svc.Name)
	}
	if len(services) == 0 {
		return nil, fmt.Errorf("Apple pod has no runnable services")
	}
	for _, name := range slices.Sorted(maps.Keys(networks)) {
		p.Networks = append(p.Networks, NamedResource{Name: name, ID: networks[name]})
	}

	healthTargets := make(map[string]bool)
	for _, name := range slices.Sorted(maps.Keys(services)) {
		service := services[name]
		var dependencies []string
		for _, explicit := range service.source.DependsOn {
			if condition := explicit.Options["condition"]; condition != nil && condition != "service_started" && condition != "service_healthy" {
				return nil, fmt.Errorf("service %q: Apple runtime does not support depends_on condition %q", name, condition)
			}
			if len(explicit.Options) > 0 && (len(explicit.Options) != 1 || explicit.Options["condition"] == nil) {
				return nil, fmt.Errorf("service %q: Apple runtime does not support additional depends_on options", name)
			}
			if explicit.Options["condition"] == "service_healthy" {
				dep, err := resolveDependency(explicit.Name, services, byBase)
				if err != nil {
					return nil, err
				}
				cfg, err := parseReadiness(services[dep])
				if err != nil || len(cfg.command) == 0 {
					return nil, fmt.Errorf("Apple service %q depends on %q being healthy, but that service has no enabled healthcheck", name, dep)
				}
				healthTargets[dep] = true
			}
			dependencies = append(dependencies, explicit.Name)
		}
		targets := append(slices.Clone(service.source.ServiceSurfaces), opts.Dependencies[name]...)
		if service.source.CllamaProxy != "" {
			targets = append(targets, service.source.CllamaProxy)
		}
		for _, target := range targets {
			dep, err := resolveDependency(target, services, byBase)
			if err != nil {
				return nil, fmt.Errorf("service %q: %w", name, err)
			}
			if !sharesNetwork(service.Networks, services[dep].Networks) {
				return nil, fmt.Errorf("service %q and target %q do not share an Apple pod network", name, dep)
			}
			dependencies = append(dependencies, dep)
		}
		for i, target := range dependencies {
			dep, err := resolveDependency(target, services, byBase)
			if err != nil {
				return nil, fmt.Errorf("service %q: %w", name, err)
			}
			dependencies[i] = dep
		}
		slices.Sort(dependencies)
		service.Dependencies = slices.Compact(dependencies)
		services[name] = service
	}
	for name := range healthTargets {
		service := services[name]
		service.waitHealthy = true
		services[name] = service
	}

	ordered, err := orderServices(services)
	if err != nil {
		return nil, err
	}
	p.Services = ordered
	return p, nil
}

func resolveDependency(name string, services map[string]PlannedService, byBase map[string][]string) (string, error) {
	if _, ok := services[name]; ok {
		return name, nil
	}
	ordinals := byBase[name]
	if len(ordinals) == 1 {
		return ordinals[0], nil
	}
	if len(ordinals) > 1 {
		return "", fmt.Errorf("target %q has multiple ordinals; name a specific service", name)
	}
	return "", fmt.Errorf("unknown Apple service dependency %q", name)
}

func sharesNetwork(left, right []string) bool {
	for _, network := range left {
		if slices.Contains(right, network) {
			return true
		}
	}
	return false
}

func orderServices(services map[string]PlannedService) ([]PlannedService, error) {
	marks := map[string]uint8{}
	ordered := make([]PlannedService, 0, len(services))
	var visit func(string, []string) error
	visit = func(name string, parents []string) error {
		switch marks[name] {
		case 1:
			return fmt.Errorf("Apple pod dependency cycle: %s", strings.Join(append(parents, name), " -> "))
		case 2:
			return nil
		}
		marks[name] = 1
		service := services[name]
		for _, dep := range service.Dependencies {
			if err := visit(dep, append(parents, name)); err != nil {
				return err
			}
		}
		marks[name] = 2
		ordered = append(ordered, service)
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(services)) {
		if err := visit(name, nil); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}
