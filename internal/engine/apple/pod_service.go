package apple

import (
	"crypto/sha256"
	"fmt"
	"maps"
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
		case "build", "command", "entrypoint", "init", "cap_add", "cap_drop":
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
		if strings.Contains(strings.ReplaceAll(word, "$$", ""), "$") || strings.ContainsRune(word, 0) {
			return nil, fmt.Errorf("use environment variables and escape guest dollars as $$")
		}
		words[i] = strings.ReplaceAll(word, "$$", "$")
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
