package apple

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mostlydev/clawdapus/internal/pod"
)

type fileMount struct {
	source string
	target string
}

func compilePodMount(m pod.CompiledMount, opts PlanOptions, volumes map[string]string) (flag, value string, file fileMount, err error) {
	if strings.Contains(m.Short, "$") {
		return "", "", file, fmt.Errorf("Apple mounts require literal sources and targets")
	}
	if m.Short != "" {
		parts := strings.Split(m.Short, ":")
		if len(parts) != 2 && len(parts) != 3 {
			return "", "", file, fmt.Errorf("Apple mounts require a named volume or an explicit bind source")
		}
		m.Source, m.Target = parts[0], parts[1]
		if strings.HasPrefix(m.Source, "~/") {
			m.Type = "bind"
		}
		if len(parts) == 3 && parts[2] != "ro" && parts[2] != "rw" {
			return "", "", file, fmt.Errorf("unsupported Apple mount access mode")
		}
	}
	for key, option := range m.Options {
		switch key {
		case "type", "source", "target":
			if _, ok := option.(string); ok {
				continue
			}
		case "read_only":
			if _, ok := option.(bool); ok {
				continue
			}
		case "bind":
			if settings, ok := option.(map[string]any); ok && len(settings) == 1 && settings["create_host_path"] == false {
				continue
			}
		}
		return "", "", file, fmt.Errorf("unsupported Apple mount option %q", key)
	}
	if !safeMountPath(m.Target) || strings.ContainsAny(m.Source, "$,\x00") {
		return "", "", file, fmt.Errorf("invalid or unresolved Apple mount path")
	}
	mode := ""
	if m.ReadOnly {
		mode = ",readonly"
	}
	switch m.Type {
	case "volume":
		id, ok := volumes[m.Source]
		if !ok {
			return "", "", file, fmt.Errorf("undefined Apple pod volume %q", m.Source)
		}
		return "--mount", "type=volume,source=" + id + ",target=" + m.Target + mode, file, nil
	case "bind":
		source := m.Source
		if strings.HasPrefix(source, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", "", file, err
			}
			source = filepath.Join(home, source[2:])
		}
		if !filepath.IsAbs(source) {
			source = filepath.Join(filepath.Dir(opts.State.PodPath), source)
		}
		source = filepath.Clean(source)
		info, err := os.Lstat(source)
		if err != nil {
			return "", "", file, fmt.Errorf("inspect bind source: %w", err)
		}
		switch {
		case info.IsDir():
			return "--mount", "type=bind,source=" + source + ",target=" + m.Target + mode, file, nil
		case info.Mode().IsRegular() && opts.TrustedFiles[source] && m.ReadOnly:
			if strings.ContainsAny(source+m.Target, ":") {
				return "", "", file, fmt.Errorf("Apple single-file bind paths cannot contain a colon")
			}
			return "", "", fileMount{source: source, target: m.Target}, nil
		default:
			return "", "", file, fmt.Errorf("Apple single-file binds require a compiler-owned read-only regular file; use a directory bind for other inputs")
		}
	default:
		return "", "", file, fmt.Errorf("unsupported Apple mount type %q", m.Type)
	}
}

func safeMountPath(s string) bool {
	return s != "/" && path.IsAbs(s) && path.Clean(s) == s && !strings.ContainsAny(s, "$,:\x00")
}

func tmpfsArg(mount string) (flag, value string, err error) {
	name, raw, hasOptions := strings.Cut(mount, ":")
	if !safeMountPath(name) {
		return "", "", fmt.Errorf("invalid Apple tmpfs target")
	}
	if !hasOptions {
		return "--tmpfs", name, nil
	}

	value = "type=tmpfs,target=" + name
	for _, option := range strings.Split(raw, ",") {
		// The runtime already mounts tmpfs as uid:gid 0:0.
		if option == "uid=0" || option == "gid=0" {
			continue
		}
		key, val, _ := strings.Cut(option, "=")
		if key != "mode" {
			return "", "", fmt.Errorf("unsupported Apple tmpfs option %q", key)
		}
		if _, err := strconv.ParseUint(val, 8, 12); err != nil {
			return "", "", fmt.Errorf("invalid Apple tmpfs mode")
		}
		value += ",mode=" + val
	}
	return "--mount", value, nil
}

const maxStagedFileBytes = 4 << 20

func stageFile(dir string, mount fileMount) (string, error) {
	before, err := os.Lstat(mount.source)
	if err != nil {
		return "", err
	}
	if !before.Mode().IsRegular() {
		return "", fmt.Errorf("compiler-owned mount must remain a regular file")
	}
	input, err := os.Open(mount.source)
	if err != nil {
		return "", err
	}
	defer input.Close()
	opened, err := input.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(before, opened) || opened.Size() > maxStagedFileBytes {
		return "", fmt.Errorf("compiler-owned mount changed or exceeds the Apple staging size limit")
	}
	fileDir, err := os.MkdirTemp(dir, "file-")
	if err != nil {
		return "", err
	}
	out := filepath.Join(fileDir, "source")
	dest, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if err != nil {
		return "", err
	}
	n, copyErr := io.Copy(dest, io.LimitReader(input, maxStagedFileBytes+1))
	closeErr := dest.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if n > maxStagedFileBytes {
		return "", fmt.Errorf("compiler-owned mount exceeds the Apple staging size limit")
	}
	// Make the source readable to a non-root guest while the enclosing
	// temporary directory remains private on the host.
	if err := os.Chmod(out, 0o444); err != nil {
		return "", err
	}
	return out, nil
}

// Apple creates missing mount points inside the parent bind. A read-only
// parent refuses this, and a writable bind would modify the host source.
// Validate the mount point without mutating that source.
func validateFileTargets(files []fileMount, args []string) error {
	seen := map[string]bool{"/etc/hosts": true}
	for _, file := range files {
		if seen[file.target] {
			return fmt.Errorf("duplicate or reserved Apple single-file mount target %q", file.target)
		}
		seen[file.target] = true
	}
	for target := range seen {
		var covering string
		var source string
		var kind string
		for i := 0; i+1 < len(args); i++ {
			if args[i] != "--mount" {
				continue
			}
			fields := strings.Split(args[i+1], ",")
			opts := map[string]string{}
			for _, field := range fields {
				key, value, found := strings.Cut(field, "=")
				if found {
					opts[key] = value
				}
			}
			parent := opts["target"]
			if parent == target {
				return fmt.Errorf("Apple mount target %q overlaps a reserved or staged file", target)
			}
			if parent != "" && strings.HasPrefix(target, parent+"/") && len(parent) > len(covering) {
				covering, source, kind = parent, opts["source"], opts["type"]
			}
			i++
		}
		if covering == "" || kind == "tmpfs" {
			continue
		}
		if kind != "bind" {
			return fmt.Errorf("Apple staged file %q cannot be nested under a named volume", target)
		}
		path := filepath.Join(source, strings.TrimPrefix(target, covering+"/"))
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return fmt.Errorf("Apple nested file mount %q requires an existing regular mount point in the parent directory", target)
		}
		root, err := filepath.EvalSymlinks(source)
		if err != nil || resolved != filepath.Join(root, strings.TrimPrefix(target, covering+"/")) {
			return fmt.Errorf("Apple nested file mount %q does not allow a symlink in its parent tree", target)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("Apple nested file mount %q requires an existing regular mount point in the parent directory", target)
		}
	}
	return nil
}
