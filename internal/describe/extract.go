package describe

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mostlydev/clawdapus/internal/engine"
	enginedocker "github.com/mostlydev/clawdapus/internal/engine/docker"
)

func LoadFromFile(path string) (*ServiceDescriptor, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read descriptor %q: %w", path, err)
	}
	return Parse(data)
}

func LoadFromImage(imageRef, descriptorPath string) (*ServiceDescriptor, error) {
	return LoadFromRuntimeImage(context.Background(), enginedocker.Backend{}, imageRef, descriptorPath)
}

func LoadFromRuntimeImage(ctx context.Context, runtime engine.ImageBackend, imageRef, descriptorPath string) (*ServiceDescriptor, error) {
	data, err := runtime.ExtractFileFromImage(ctx, imageRef, descriptorPath)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

func ResolveBuildContextDir(baseDir string, raw interface{}) (string, error) {
	if raw == nil {
		return "", nil
	}

	contextDir := "."
	switch v := raw.(type) {
	case string:
		contextDir = strings.TrimSpace(v)
	case map[string]interface{}:
		if rawContext, ok := v["context"]; ok {
			contextDir = strings.TrimSpace(fmt.Sprint(rawContext))
		}
	default:
		return "", fmt.Errorf("unsupported build value type %T", raw)
	}

	if contextDir == "" {
		contextDir = "."
	}
	if !filepath.IsAbs(contextDir) {
		contextDir = filepath.Join(baseDir, contextDir)
	}
	resolved, err := filepath.Abs(contextDir)
	if err != nil {
		return "", fmt.Errorf("resolve build context %q: %w", contextDir, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("stat build context %q: %w", resolved, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("build context %q is not a directory", resolved)
	}
	return resolved, nil
}

func LoadFromBuildContext(baseDir string, buildRaw interface{}, descriptorPath string) (*ServiceDescriptor, string, error) {
	contextDir, err := ResolveBuildContextDir(baseDir, buildRaw)
	if err != nil || contextDir == "" {
		return nil, "", err
	}

	for _, candidate := range buildContextCandidates(contextDir, descriptorPath) {
		if _, err := os.Stat(candidate); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, "", fmt.Errorf("stat descriptor %q: %w", candidate, err)
		}
		descriptor, err := LoadFromFile(candidate)
		if err != nil {
			return nil, "", err
		}
		return descriptor, candidate, nil
	}

	return nil, "", nil
}

func ResolveBuildContextFile(baseDir string, buildRaw interface{}, containerPath string) (string, error) {
	contextDir, err := ResolveBuildContextDir(baseDir, buildRaw)
	if err != nil || contextDir == "" {
		return "", err
	}

	for _, candidate := range buildContextCandidates(contextDir, containerPath) {
		if _, err := os.Stat(candidate); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", fmt.Errorf("stat build-context file %q: %w", candidate, err)
		}
		return candidate, nil
	}

	return "", nil
}

func buildContextCandidates(contextDir, requestedPath string) []string {
	requestedPath = strings.TrimSpace(requestedPath)
	if requestedPath == "" {
		requestedPath = DefaultDescriptorFile
	}

	trimmed := strings.TrimPrefix(requestedPath, "/")
	candidates := []string{filepath.Join(contextDir, filepath.FromSlash(trimmed))}

	if trimmed == "" || trimmed == "." {
		candidates = []string{filepath.Join(contextDir, DefaultDescriptorFile)}
	}

	seen := make(map[string]struct{}, len(candidates))
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		candidate = filepath.Clean(candidate)
		if _, exists := seen[candidate]; exists {
			continue
		}
		seen[candidate] = struct{}{}
		out = append(out, candidate)
	}
	return out
}
