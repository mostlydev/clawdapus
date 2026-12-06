package pod

import (
	"maps"
	"slices"
	"strings"
)

// CompiledPod is the plan after pod and driver settings have been merged.
// Runtime inputs and raw Compose fields are excluded from generic serialization.
type CompiledPod struct {
	Name     string             `json:"name" yaml:"name"`
	Services []CompiledService  `json:"services" yaml:"services"`
	Networks []CompiledResource `json:"networks,omitempty" yaml:"networks,omitempty"`
	Volumes  []CompiledResource `json:"volumes,omitempty" yaml:"volumes,omitempty"`

	compose map[string]interface{}
}

type CompiledService struct {
	Name            string               `json:"name" yaml:"name"`
	BaseName        string               `json:"service" yaml:"service"`
	CllamaProxy     string               `json:"cllama_proxy,omitempty" yaml:"cllama_proxy,omitempty"`
	Ordinal         *int                 `json:"ordinal,omitempty" yaml:"ordinal,omitempty"`
	ServiceSurfaces []string             `json:"service_surfaces,omitempty" yaml:"service_surfaces,omitempty"`
	Networks        []CompiledResource   `json:"networks,omitempty" yaml:"networks,omitempty"`
	DependsOn       []CompiledResource   `json:"depends_on,omitempty" yaml:"depends_on,omitempty"`
	Image           string               `json:"-" yaml:"-"`
	User            string               `json:"-" yaml:"-"`
	WorkingDir      string               `json:"-" yaml:"-"`
	Labels          map[string]string    `json:"-" yaml:"-"`
	Mounts          []CompiledMount      `json:"-" yaml:"-"`
	Ports           []CompiledPort       `json:"-" yaml:"-"`
	Expose          []string             `json:"-" yaml:"-"`
	Tmpfs           []string             `json:"-" yaml:"-"`
	Healthcheck     *CompiledHealthcheck `json:"-" yaml:"-"`
	ReadOnly        *bool                `json:"-" yaml:"-"`
	Restart         string               `json:"-" yaml:"-"`
	StopGracePeriod string               `json:"-" yaml:"-"`

	compose            map[string]interface{}
	environment        interface{}
	hasEnvironment     bool
	literalEnvironment map[string]bool
}

// CompiledResource represents a named network, named volume, network attachment,
// or service dependency. Options retains explicit options such as network
// aliases and dependency conditions.
type CompiledResource struct {
	Name    string                 `json:"name" yaml:"name"`
	Options map[string]interface{} `json:"-" yaml:"-"`
}

type CompiledMount struct {
	Type     string
	Source   string
	Target   string
	ReadOnly bool

	// Options retains long-form values. Short retains Compose's short syntax,
	// including interpolation which another backend must resolve or reject.
	Options map[string]interface{}
	Short   string
}

type CompiledPort struct {
	Target    string
	Published string
	HostIP    string
	Protocol  string
	Options   map[string]interface{}
	Short     string
}

type CompiledHealthcheck struct {
	Test        []string
	Interval    string
	Timeout     string
	StartPeriod string
	Retries     *int
	Disabled    bool
	Options     map[string]interface{}
}

// RuntimeEnvValue is an effective environment entry. Inherit distinguishes an
// explicit Compose pass-through from a literal empty value. Value can include
// Compose interpolation and must not be logged or written to a public plan.
type RuntimeEnvValue struct {
	Value   string `json:"-" yaml:"-"`
	Inherit bool
	Literal bool
}

func (s CompiledService) RuntimeEnvironment() map[string]RuntimeEnvValue {
	values, _ := parseEnvironmentValues(s.environment)
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]RuntimeEnvValue, len(values))
	for key, value := range values {
		out[key] = RuntimeEnvValue{Value: value.Value, Inherit: value.Passthrough, Literal: s.literalEnvironment[key]}
	}
	return out
}

// ComposeFields returns a copy of the exact service fields used by Compose.
// Callers evaluating support in another runtime can check the complete input,
// including options that do not have a typed projection. Values may be secret.
func (s CompiledService) ComposeFields() map[string]interface{} {
	fields := deepCopyMap(s.compose)
	if s.hasEnvironment {
		fields["environment"] = deepCopyValue(s.environment)
	}
	return fields
}

// ComposeFields returns the exact pod-level fields other than services.
// These fields can include Compose extensions and must be treated as inputs.
func (p CompiledPod) ComposeFields() map[string]interface{} {
	return deepCopyMap(p.compose)
}

// ExtraCompose returns service fields without a typed plan field. Backends must
// still validate any runtime-specific options on recognized fields.
func (s CompiledService) ExtraCompose() map[string]interface{} {
	fields := deepCopyMap(s.compose)
	for _, key := range []string{
		"depends_on", "expose", "healthcheck", "image", "labels", "networks",
		"ports", "read_only", "restart", "stop_grace_period", "tmpfs", "user",
		"volumes", "working_dir",
	} {
		delete(fields, key)
	}
	return fields
}

func (p CompiledPod) ExtraCompose() map[string]interface{} {
	fields := deepCopyMap(p.compose)
	delete(fields, "networks")
	delete(fields, "volumes")
	return fields
}

func compileService(name, baseName string, raw map[string]interface{}) CompiledService {
	fields := deepCopyMap(raw)
	environment, hasEnvironment := fields["environment"]
	delete(fields, "environment")
	labels, _ := mergedLabels(fields["labels"], nil)
	expose, _ := parseExpose(fields["expose"])
	var readOnly *bool
	if value, ok := fields["read_only"].(bool); ok {
		readOnly = &value
	}
	return CompiledService{
		Name:            name,
		BaseName:        baseName,
		Image:           optionString(fields["image"]),
		User:            optionString(fields["user"]),
		WorkingDir:      optionString(fields["working_dir"]),
		Labels:          labels,
		Mounts:          compileMounts(fields["volumes"]),
		Ports:           compilePorts(fields["ports"]),
		Expose:          expose,
		Tmpfs:           optionStrings(fields["tmpfs"]),
		Networks:        compileResources(fields["networks"]),
		DependsOn:       compileResources(fields["depends_on"]),
		Healthcheck:     compileHealthcheck(fields["healthcheck"]),
		ReadOnly:        readOnly,
		Restart:         optionString(fields["restart"]),
		StopGracePeriod: optionString(fields["stop_grace_period"]),
		compose:         fields,
		environment:     environment,
		hasEnvironment:  hasEnvironment,
	}
}

// Options that have no portable typed form remain available to the Compose
// renderer and to the selected backend for validation.
func compileResources(raw interface{}) []CompiledResource {
	var out []CompiledResource
	if fields, ok := raw.(map[string]interface{}); ok {
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			options, _ := fields[name].(map[string]interface{})
			if options != nil {
				options = deepCopyMap(options)
			}
			out = append(out, CompiledResource{Name: name, Options: options})
		}
		return out
	}
	for _, name := range optionStrings(raw) {
		out = append(out, CompiledResource{Name: name})
	}
	return out
}

func compileMounts(raw interface{}) []CompiledMount {
	entries, _ := interfaceSlice(raw)
	out := make([]CompiledMount, 0, len(entries))
	for _, entry := range entries {
		var mount CompiledMount
		switch value := entry.(type) {
		case string:
			mount.Short = value
			parts := strings.Split(value, ":")
			if len(parts) <= 3 && !strings.Contains(value, "$") {
				mount.Target = parts[0]
				mount.Type = "volume"
				if len(parts) >= 2 {
					mount.Source, mount.Target = parts[0], parts[1]
					if strings.HasPrefix(mount.Source, ".") || strings.HasPrefix(mount.Source, "/") {
						mount.Type = "bind"
					}
				}
				if len(parts) == 3 {
					mount.ReadOnly = slices.Contains(strings.Split(parts[2], ","), "ro")
				}
			}
		case map[string]interface{}:
			mount.Options = deepCopyMap(value)
			mount.Type = optionString(value["type"])
			mount.Source = optionString(value["source"])
			mount.Target = optionString(value["target"])
			mount.ReadOnly, _ = value["read_only"].(bool)
		}
		out = append(out, mount)
	}
	return out
}

func compilePorts(raw interface{}) []CompiledPort {
	entries, _ := interfaceSlice(raw)
	out := make([]CompiledPort, 0, len(entries))
	for _, entry := range entries {
		var port CompiledPort
		if fields, ok := entry.(map[string]interface{}); ok {
			port.Options = deepCopyMap(fields)
			port.Target = optionString(fields["target"])
			port.Published = optionString(fields["published"])
			port.HostIP = optionString(fields["host_ip"])
			port.Protocol = optionString(fields["protocol"])
		} else {
			port.Short = optionString(entry)
			if !strings.Contains(port.Short, "$") {
				spec, protocol, _ := strings.Cut(port.Short, "/")
				port.Protocol = protocol
				port.Target = containerPortFromString(spec)
				if i := strings.LastIndexByte(spec, ':'); i >= 0 {
					port.Published = spec[:i]
					if j := strings.LastIndexByte(port.Published, ':'); j >= 0 {
						port.HostIP, port.Published = strings.Trim(port.Published[:j], "[]"), port.Published[j+1:]
					}
				}
			}
		}
		out = append(out, port)
	}
	return out
}

func compileHealthcheck(raw interface{}) *CompiledHealthcheck {
	fields, ok := raw.(map[string]interface{})
	if !ok {
		return nil
	}
	health := &CompiledHealthcheck{
		Options:     deepCopyMap(fields),
		Test:        optionStrings(fields["test"]),
		Interval:    optionString(fields["interval"]),
		Timeout:     optionString(fields["timeout"]),
		StartPeriod: optionString(fields["start_period"]),
	}
	if command, ok := fields["test"].(string); ok {
		health.Test = []string{"CMD-SHELL", command}
	}
	health.Disabled, _ = fields["disable"].(bool)
	if len(health.Test) > 0 && health.Test[0] == "NONE" {
		health.Disabled = true
	}
	if retries, ok := fields["retries"].(int); ok {
		health.Retries = &retries
	}
	return health
}

func optionString(raw interface{}) string {
	s, _ := scalarToString(raw)
	return s
}

func optionStrings(raw interface{}) []string {
	if s, ok := raw.(string); ok {
		return []string{s}
	}
	entries, _ := interfaceSlice(raw)
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if s, ok := entry.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
