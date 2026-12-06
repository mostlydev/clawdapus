package apple

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/buildkit/frontend/dockerfile/shell"
	"github.com/mostlydev/clawdapus/internal/pod"
)

func resourceID(podID, kind, name string) string {
	raw := podID + "-" + kind + "-" + name
	stem := strings.Trim(strings.ToLower(raw), "-")
	stem = strings.Map(func(ch rune) rune {
		if ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' {
			return ch
		}
		return '-'
	}, stem)
	if len(stem) > 48 {
		stem = strings.TrimRight(stem[:48], "-")
	}
	digest := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("claw-%s-%x", stem, digest[:4])
}

func compilePodService(svc pod.CompiledService, opts PlanOptions, networks, volumes map[string]string) (PlannedService, error) {
	s := PlannedService{
		Name: svc.Name, ID: resourceID(opts.State.PodID, "service", svc.Name),
		Image: svc.Image, source: svc, driverType: opts.DriverTypes[svc.Name], ReadOnly: svc.ReadOnly != nil && *svc.ReadOnly,
	}
	if svc.Image == "" || strings.HasPrefix(svc.Image, "-") || strings.ContainsAny(svc.Image, "$\t\n ") {
		return s, fmt.Errorf("Apple runtime requires a resolved image reference; run 'claw build --runtime apple' for build services")
	}
	for _, key := range slices.Sorted(maps.Keys(svc.Labels)) {
		if svc.Labels[key] == "" && key != "claw.pod" {
			return s, fmt.Errorf("Apple requires a nonempty value for label %q", key)
		}
	}

	raw := svc.ComposeFields()
	for _, key := range slices.Sorted(maps.Keys(svc.ExtraCompose())) {
		switch key {
		case "build", "command", "entrypoint", "init", "cap_add", "cap_drop", "mem_limit", "deploy":
			continue
		}
		return s, fmt.Errorf("Apple runtime does not support Compose field %q; use --runtime docker", key)
	}

	// Do not interpret opaque values left out of the typed projection as
	// an absent setting.
	if value, ok := raw["read_only"]; ok {
		if _, valid := value.(bool); !valid {
			return s, fmt.Errorf("Apple read_only must be a boolean")
		}
	}
	for _, key := range []string{"restart", "stop_grace_period", "working_dir", "user"} {
		if value, ok := raw[key]; ok {
			if str, valid := value.(string); !valid || strings.Contains(str, "$") {
				return s, fmt.Errorf("Apple %s requires a literal string", key)
			}
		}
	}
	if stop := svc.StopGracePeriod; stop != "" {
		duration, err := time.ParseDuration(stop)
		if err != nil || duration < 0 || duration > 24*time.Hour {
			return s, fmt.Errorf("invalid Apple stop_grace_period")
		}
	}
	for _, key := range []string{"ports", "volumes", "expose"} {
		if value, ok := raw[key]; ok && value != nil {
			switch value.(type) {
			case []any, []string:
			default:
				return s, fmt.Errorf("Apple %s must be a list", key)
			}
		}
	}
	for _, value := range svc.Expose {
		port, protocol, _ := strings.Cut(value, "/")
		if !validPort(port) || (protocol != "" && protocol != "tcp" && protocol != "udp") {
			return s, fmt.Errorf("Apple expose requires literal numeric ports")
		}
	}
	if _, err := parseRestart(svc.Restart); err != nil {
		return s, err
	}
	// Restart metadata is retained on source. The policy is intentionally
	// separate from command generation and reconciliation.
	if svc.User != "" {
		s.args = append(s.args, "--user", svc.User)
	}
	if svc.WorkingDir != "" {
		s.args = append(s.args, "--workdir", svc.WorkingDir)
	}
	if s.ReadOnly {
		s.args = append(s.args, "--read-only")
	}
	memory, err := resolveAppleServiceMemory(raw, s.driverType)
	if err != nil {
		return s, err
	}
	if memory != "" {
		s.Memory = memory
		s.args = append(s.args, "--memory", memory)
	}
	if value, ok := raw["init"]; ok {
		init, valid := value.(bool)
		if !valid {
			return s, fmt.Errorf("Apple init must be a boolean")
		}
		if init {
			s.args = append(s.args, "--init")
		}
	}
	for _, option := range []struct{ field, flag string }{{"cap_add", "--cap-add"}, {"cap_drop", "--cap-drop"}} {
		args, err := stringList(raw[option.field])
		if err != nil {
			return s, fmt.Errorf("%s: %w", option.field, err)
		}
		for _, capability := range args {
			if !capabilityName(capability) {
				return s, fmt.Errorf("invalid Apple capability name")
			}
			s.args = append(s.args, option.flag, capability)
		}
	}
	for _, network := range svc.Networks {
		if len(network.Options) != 0 {
			return s, fmt.Errorf("Apple runtime does not support options on network attachment %q", network.Name)
		}
		id, ok := networks[network.Name]
		if !ok {
			return s, fmt.Errorf("undefined Apple pod network %q", network.Name)
		}
		s.Networks = append(s.Networks, id)
	}
	if len(s.Networks) == 0 {
		if raw["networks"] != nil {
			return s, fmt.Errorf("Apple runtime does not support an explicit empty or opaque networks field")
		}
		s.Networks = []string{networks["default"]}
	}
	for _, network := range s.Networks {
		s.args = append(s.args, "--network", network)
	}
	for _, port := range svc.Ports {
		value, err := publishPort(port)
		if err != nil {
			return s, err
		}
		s.Ports = append(s.Ports, value)
		s.args = append(s.args, "--publish", value)
	}
	rawTmpfs := raw["tmpfs"]
	if str, ok := rawTmpfs.(string); ok {
		rawTmpfs = []string{str}
	}
	tmpfs, err := stringList(rawTmpfs)
	if err != nil {
		return s, fmt.Errorf("tmpfs: %w", err)
	}
	for _, mount := range tmpfs {
		flag, value, err := tmpfsArg(mount)
		if err != nil {
			return s, err
		}
		s.args = append(s.args, flag, value)
	}
	for _, mount := range svc.Mounts {
		flag, value, file, err := compilePodMount(mount, opts, volumes)
		if err != nil {
			return s, err
		}
		if file.source != "" {
			s.files = append(s.files, file)
			continue
		}
		s.args = append(s.args, flag, value)
	}
	if err := validateFileTargets(s.files, s.args); err != nil {
		return s, err
	}
	entrypoint, err := commandWords(raw["entrypoint"])
	if err != nil {
		return s, fmt.Errorf("entrypoint: %w", err)
	}
	command, err := commandWords(raw["command"])
	if err != nil {
		return s, fmt.Errorf("command: %w", err)
	}
	if raw["entrypoint"] != nil && len(entrypoint) == 0 {
		if len(command) == 0 {
			return s, fmt.Errorf("Apple runtime requires a command when clearing entrypoint")
		}
		entrypoint, command = command[:1], command[1:]
	}
	if len(entrypoint) > 0 {
		s.args = append(s.args, "--entrypoint", entrypoint[0])
		command = append(slices.Clone(entrypoint[1:]), command...)
	} else if raw["command"] != nil && len(command) == 0 {
		return s, fmt.Errorf("Apple runtime cannot suppress an image command without an explicit entrypoint")
	}
	s.source = svc
	if _, err := parseReadiness(s); err != nil {
		return s, err
	}
	s.command = command
	s.env = map[string]string{}
	environment := svc.RuntimeEnvironment()
	for _, key := range slices.Sorted(maps.Keys(environment)) {
		if !envName(key) {
			return s, fmt.Errorf("invalid environment variable name")
		}
		input := environment[key]
		value := input.Value
		if input.Inherit {
			var ok bool
			value, ok = opts.Environment[key]
			if !ok {
				continue
			}
		} else if !input.Literal {
			var err error
			value, err = expandPodEnv(value, opts.Environment)
			if err != nil {
				return s, fmt.Errorf("environment variable %s: %w", key, err)
			}
		}
		if strings.ContainsRune(value, 0) {
			return s, fmt.Errorf("environment variable %s contains a NUL", key)
		}
		s.env[key] = value
		s.args = append(s.args, "--env", key)
	}
	return s, nil
}

func capabilityName(s string) bool {
	return s != "" && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ_0123456789") == ""
}

func stringList(raw any) ([]string, error) {
	switch value := raw.(type) {
	case nil:
		return nil, nil
	case []string:
		return slices.Clone(value), nil
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			str, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("expected a list of strings")
			}
			out = append(out, str)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected a list of strings")
	}
}

func commandWords(raw any) ([]string, error) {
	// Compose command and entrypoint strings are tokenized, not executed by a
	// shell. Variables bound from host inputs belong in environment instead.
	var words []string
	var err error
	if str, ok := raw.(string); ok {
		lex := shell.NewLex('\\')
		lex.SkipUnsetEnv = true
		words, err = lex.ProcessWordsWithMap(str, nil)
	} else {
		words, err = stringList(raw)
	}
	if err != nil {
		return nil, fmt.Errorf("invalid command syntax")
	}
	for i, word := range words {
		unescaped, err := unescapeComposeLiteral(word)
		if err != nil {
			return nil, fmt.Errorf("use environment variables and escape guest dollars as $$")
		}
		words[i] = unescaped
	}
	return words, nil
}

func publishPort(port pod.CompiledPort) (string, error) {
	for key := range port.Options {
		switch key {
		case "target", "published", "host_ip", "protocol":
		default:
			return "", fmt.Errorf("unsupported Apple port option %q", key)
		}
	}
	if port.Protocol != "" && port.Protocol != "tcp" {
		return "", fmt.Errorf("Apple pod publication currently requires TCP for readiness verification")
	}
	if strings.Contains(port.Short, "$") || !validPort(port.Target) || !validPort(port.Published) {
		return "", fmt.Errorf("Apple pod ports require explicit numeric host and container ports")
	}
	if port.HostIP == "" {
		return port.Published + ":" + port.Target, nil
	}
	if ip := net.ParseIP(port.HostIP); ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("Apple pod publication requires an IPv4 host address")
	}
	return port.HostIP + ":" + port.Published + ":" + port.Target, nil
}

func validPort(s string) bool {
	value, err := strconv.ParseUint(s, 10, 16)
	return err == nil && value != 0
}

// defaultAppleDriverMemory returns the Apple VM memory size for managed runner
// types whose working set exceeds Apple container's 1 GiB VM default.
// OpenClaw (Node.js 24 + gateway + plugins) idles around 1.1 GiB on Linux and
// wedges a 1 GiB VM under memory pressure; Python-based runners (Hermes,
// Nanobot) also need headroom above 1 GiB for tool subprocesses.
func defaultAppleDriverMemory(driverType string) string {
	switch driverType {
	case "openclaw":
		return "4G"
	case "hermes", "nanobot":
		return "2G"
	default:
		return ""
	}
}

func resolveAppleServiceMemory(raw map[string]any, driverType string) (string, error) {
	var memLimit string
	if value, ok := raw["mem_limit"]; ok && value != nil {
		parsed, err := parseComposeMemory(value)
		if err != nil {
			return "", fmt.Errorf("Apple mem_limit: %w", err)
		}
		memLimit = parsed
	}
	deployLimit, err := parseDeployMemoryLimit(raw["deploy"])
	if err != nil {
		return "", err
	}
	if memLimit != "" && deployLimit != "" && memLimit != deployLimit {
		return "", fmt.Errorf("Apple service declares conflicting mem_limit (%s) and deploy.resources.limits.memory (%s)", memLimit, deployLimit)
	}
	if memLimit != "" {
		return memLimit, nil
	}
	if deployLimit != "" {
		return deployLimit, nil
	}
	return defaultAppleDriverMemory(driverType), nil
}

func parseDeployMemoryLimit(raw any) (string, error) {
	if raw == nil {
		return "", nil
	}
	deployMap, ok := raw.(map[string]any)
	if !ok {
		return "", fmt.Errorf("Apple deploy must be a mapping")
	}
	for _, key := range slices.Sorted(maps.Keys(deployMap)) {
		if key != "resources" {
			return "", fmt.Errorf("Apple runtime does not support Compose field \"deploy.%s\"; use --runtime docker", key)
		}
	}
	resourcesRaw := deployMap["resources"]
	if resourcesRaw == nil {
		return "", nil
	}
	resourcesMap, ok := resourcesRaw.(map[string]any)
	if !ok {
		return "", fmt.Errorf("Apple deploy.resources must be a mapping")
	}
	for _, key := range slices.Sorted(maps.Keys(resourcesMap)) {
		if key != "limits" {
			return "", fmt.Errorf("Apple runtime does not support Compose field \"deploy.resources.%s\"; use --runtime docker", key)
		}
	}
	limitsRaw := resourcesMap["limits"]
	if limitsRaw == nil {
		return "", nil
	}
	limitsMap, ok := limitsRaw.(map[string]any)
	if !ok {
		return "", fmt.Errorf("Apple deploy.resources.limits must be a mapping")
	}
	for _, key := range slices.Sorted(maps.Keys(limitsMap)) {
		if key != "memory" {
			return "", fmt.Errorf("Apple runtime does not support Compose field \"deploy.resources.limits.%s\"; use --runtime docker", key)
		}
	}
	memRaw, ok := limitsMap["memory"]
	if !ok || memRaw == nil {
		return "", nil
	}
	parsed, err := parseComposeMemory(memRaw)
	if err != nil {
		return "", fmt.Errorf("Apple deploy.resources.limits.memory: %w", err)
	}
	return parsed, nil
}

func parseComposeMemory(raw any) (string, error) {
	const (
		kib = 1024.0
		mib = 1024.0 * kib
		gib = 1024.0 * mib
		tib = 1024.0 * gib
		pib = 1024.0 * tib
	)
	var bytes float64
	switch v := raw.(type) {
	case int:
		bytes = float64(v)
	case int64:
		bytes = float64(v)
	case uint64:
		bytes = float64(v)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return "", fmt.Errorf("requires a whole byte count or memory size string (e.g. 2g, 2048m)")
		}
		bytes = v
	case string:
		s := strings.TrimSpace(v)
		if s == "" || strings.Contains(s, "$") {
			return "", fmt.Errorf("requires a literal memory size (e.g. 2g, 2048m)")
		}
		idx := 0
		for idx < len(s) && ((s[idx] >= '0' && s[idx] <= '9') || s[idx] == '.') {
			idx++
		}
		if idx == 0 {
			return "", fmt.Errorf("invalid memory size %q", v)
		}
		num, err := strconv.ParseFloat(s[:idx], 64)
		if err != nil || math.IsNaN(num) || math.IsInf(num, 0) {
			return "", fmt.Errorf("invalid memory size %q", v)
		}
		unit := strings.ToLower(strings.TrimSpace(s[idx:]))
		var mult float64
		switch unit {
		case "", "b":
			mult = 1
		case "k", "kb", "ki", "kib":
			mult = kib
		case "m", "mb", "mi", "mib":
			mult = mib
		case "g", "gb", "gi", "gib":
			mult = gib
		case "t", "tb", "ti", "tib":
			mult = tib
		default:
			return "", fmt.Errorf("unsupported memory unit in %q", v)
		}
		bytes = num * mult
	default:
		return "", fmt.Errorf("requires a literal memory size (e.g. 2g, 2048m)")
	}
	if bytes <= 0 || math.IsNaN(bytes) || math.IsInf(bytes, 0) || bytes > pib {
		return "", fmt.Errorf("memory size must be positive and within Apple VM limits")
	}
	if bytes < mib {
		return "", fmt.Errorf("Apple containers require at least 1 MiB of memory")
	}
	miBytes := int64(math.Ceil(bytes / mib))
	if miBytes%1024 == 0 {
		return fmt.Sprintf("%dG", miBytes/1024), nil
	}
	return fmt.Sprintf("%dM", miBytes), nil
}
