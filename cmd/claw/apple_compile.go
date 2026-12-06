package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mostlydev/clawdapus/internal/cllama"
	"github.com/mostlydev/clawdapus/internal/describe"
	"github.com/mostlydev/clawdapus/internal/driver"
	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/engine/apple"
	"github.com/mostlydev/clawdapus/internal/inspect"
	"github.com/mostlydev/clawdapus/internal/pod"
	"github.com/mostlydev/clawdapus/internal/runtime"
)

// Image lookups used by the shared compiler, scoped to one invocation.
// Docker defaults retain the old injectable paths; Apple never swaps them.
type podCompilerImages struct {
	exists     func(string) bool
	inspect    func(string) (*inspect.ClawInfo, error)
	descriptor func(string, string) (*describe.ServiceDescriptor, error)
	skill      func(string, string) ([]byte, error)
}

func compilerImages(overrides []podCompilerImages) podCompilerImages {
	if len(overrides) != 0 {
		return overrides[0]
	}
	return podCompilerImages{imageExistsLocally, inspectClawImage, loadDescriptorFromImage, extractServiceSkillFromImage}
}

type appleCompilerStore struct {
	backend   engine.ImageBackend
	inventory map[string]engine.ImageInfo
}

func (s *appleCompilerStore) image(ctx context.Context, ref string) (engine.ImageInfo, error) {
	if info, ok := s.inventory[ref]; ok {
		return info, nil
	}
	info, err := s.backend.ImageInspect(ctx, ref)
	if err != nil {
		return info, err
	}
	if info.ID == "" {
		return info, fmt.Errorf("Apple store returned no image identity for %q", ref)
	}
	s.inventory[ref] = info
	return info, nil
}

func (s *appleCompilerStore) recheck(ctx context.Context, ref string) error {
	pinned, err := s.image(ctx, ref)
	if err != nil {
		return err
	}
	now, err := s.backend.ImageInspect(ctx, ref)
	if err != nil {
		return err
	}
	if now.ID != pinned.ID {
		return fmt.Errorf("Apple image %q changed during pod compilation; retry with a stable tag", ref)
	}
	return nil
}

func (s *appleCompilerStore) functions(ctx context.Context) podCompilerImages {
	return podCompilerImages{
		exists: func(ref string) bool { _, err := s.image(ctx, ref); return err == nil },
		inspect: func(ref string) (*inspect.ClawInfo, error) {
			info, err := s.image(ctx, ref)
			if err != nil {
				return nil, err
			}
			return inspect.ParseLabels(info.Labels), nil
		},
		descriptor: func(ref, file string) (*describe.ServiceDescriptor, error) {
			if err := s.recheck(ctx, ref); err != nil {
				return nil, err
			}
			value, err := describe.LoadFromRuntimeImage(ctx, s.backend, ref, file)
			if identityErr := s.recheck(ctx, ref); identityErr != nil {
				return nil, identityErr
			}
			return value, err
		},
		skill: func(ref, file string) ([]byte, error) {
			if err := s.recheck(ctx, ref); err != nil {
				return nil, err
			}
			value, err := runtime.ExtractServiceSkillFrom(ctx, s.backend, ref, file)
			if identityErr := s.recheck(ctx, ref); identityErr != nil {
				return nil, identityErr
			}
			return value, err
		},
	}
}

func validateAppleUp(p *pod.Pod) error {
	if !composeUpDetach {
		return fmt.Errorf("Apple runtime requires detached mode; run 'claw up -d'")
	}
	if composeUpFix {
		return fmt.Errorf("'claw up --fix' is not supported for Apple pods; run 'claw pull --runtime apple' and 'claw build --runtime apple' explicitly")
	}
	if p.Master != "" || len(p.Principals) != 0 || hasPodInvokeEntries(p) {
		return fmt.Errorf("Apple pods do not support claw-api, principals or scheduled invocations; use --runtime docker")
	}
	if len(p.ModelFamilies) != 0 {
		return fmt.Errorf("model-family resolution is not implemented on Apple pods; pin concrete model slots or use --runtime docker")
	}
	if podHasMCPStdioServices(p) {
		return fmt.Errorf("stdio MCP sidecars are not supported with Apple pods; use --runtime docker")
	}
	for name, svc := range p.Services {
		if svc.IsPerRun() {
			return fmt.Errorf("service %q uses claw runs, which does not support Apple pods; use --runtime docker", name)
		}
		if svc != nil && svc.Claw != nil && svc.Claw.ClawAPIMode != "" {
			return fmt.Errorf("service %q uses claw-api, which does not support Apple pods; use --runtime docker", name)
		}
	}
	return nil
}

func applyAppleCompiledPod(ctx context.Context, state engine.State, lock *engine.PodLock, compiled *pod.CompiledPod, results map[string]*driver.MaterializeResult, resolved map[string]*driver.ResolvedClaw, drivers map[string]driver.Driver, proxies []pod.CllamaProxyConfig, tools map[string][]describe.ToolSpec, memory map[string]*resolvedMemorySubscription, runtimeEnv map[string]string, images *appleCompilerStore, allowVM bool) (bool, error) {
	trusted := map[string]bool{}
	runtimeDir := filepath.Join(filepath.Dir(state.PodPath), ".claw-runtime")
	// Driver-materialized contracts are generated under this tree. Only
	// explicitly non-secret document targets are admitted for file staging.
	for service, result := range results {
		svcDir := filepath.Join(runtimeDir, service)
		for _, mount := range result.Mounts {
			src := filepath.Clean(mount.HostPath)
			if !mount.ReadOnly {
				continue
			}
			if (mount.ContainerPath == "/claw/AGENTS.md" || mount.ContainerPath == "/claw/CLAWDAPUS.md") &&
				strings.HasPrefix(src, svcDir+string(filepath.Separator)) {
				trusted[src] = true
			}
		}
		// The compiler only stages materialized skill files under the
		// service runtime tree, not arbitrary user or credential paths.
		if rc := resolved[service]; rc != nil {
			for _, skill := range rc.Skills {
				src := filepath.Clean(skill.HostPath)
				if strings.HasPrefix(src, svcDir+string(filepath.Separator)) {
					trusted[src] = true
				}
			}
		}
	}

	driverTypes := map[string]string{}
	for name, rc := range resolved {
		for _, expanded := range expandedServiceNames(name, rc.Count) {
			driverTypes[expanded] = rc.ClawType
		}
	}
	deps := map[string][]string{}
	for _, proxy := range proxies {
		name := cllama.ProxyServiceName(proxy.ProxyType)
		for consumer, rc := range resolved {
			if len(rc.Cllama) == 0 {
				continue
			}
			for _, feed := range rc.Feeds {
				if feed.Source != "" {
					deps[name] = append(deps[name], feed.Source)
				}
			}
			for _, tool := range tools[consumer] {
				deps[name] = append(deps[name], tool.Service)
			}
			if entry := memory[consumer]; entry != nil {
				deps[name] = append(deps[name], entry.Service)
			}
		}
	}
	if err := prepareAppleOpenClawStatePermissions(ctx, compiled, results, resolved, images); err != nil {
		return false, err
	}
	plan, err := apple.PlanPod(compiled, apple.PlanOptions{State: state, Environment: runtimeEnv, TrustedFiles: trusted, Dependencies: deps, DriverTypes: driverTypes, AllowImplicitProxyVM: allowVM})
	if err != nil {
		return false, err
	}

	runtime := apple.PodRuntime{Plan: plan, Lock: lock, StartWatcher: launchAppleWatch}
	runtime.ResolveImages = func(ctx context.Context, ref string) (apple.ResolvedPodImage, error) {
		info, err := images.image(ctx, ref)
		if err != nil {
			return apple.ResolvedPodImage{}, fmt.Errorf("inspect %q in Apple store (run 'claw pull --runtime apple' or 'claw build --runtime apple'): %w", ref, err)
		}
		// The backend compares ID from the created container to this ID before start.
		return apple.ResolvedPodImage{Reference: ref, ID: info.ID}, nil
	}
	runtime.Verify = func(_ context.Context, service, id string) error {
		for name, d := range drivers {
			rc := resolved[name]
			for _, expanded := range expandedServiceNames(name, rc.Count) {
				if expanded == service {
					return d.PostApply(rc, driver.PostApplyOpts{ContainerID: id, Runtime: runtime})
				}
			}
		}
		return nil
	}
	ref := engine.PodRef{ArtifactPath: filepath.Join(filepath.Dir(state.PodPath), apple.PodArtifactName)}
	err = runtime.ApplyPod(ctx, ref, engine.ApplyOptions{Detached: true, Streams: cliOutput()})
	if err == nil {
		return true, nil
	}
	// Preserve the previous runtime tree after the transaction began; the
	// journal can show old surviving containers still holding its binds.
	journal, checkErr := engine.LoadState(filepath.Dir(state.PodPath))
	if checkErr != nil {
		return true, err
	}
	return journal != nil && journal.Pending != nil, err
}

// prepareAppleOpenClawStatePermissions sets mode 0700 on OpenClaw's durable
// /root/.openclaw/state host directories for Apple pods whose effective user
// (Compose user: override, or the image's default Config.User) is root.
// Apple virtiofs rejects chmod on a bind-mount root with EPERM while allowing
// chmod on child files; OpenClaw's applyPrivateModeSync tolerates that EPERM
// only when the mounted state directory already has restrictive 0700 mode.
// Non-root OpenClaw images (whether configured via Compose user: or image USER)
// keep 0777 so Apple virtiofs 0:0 binds remain accessible, and Docker pods are
// unaffected because openclaw Materialize keeps 0777.
func prepareAppleOpenClawStatePermissions(ctx context.Context, compiled *pod.CompiledPod, results map[string]*driver.MaterializeResult, resolved map[string]*driver.ResolvedClaw, images *appleCompilerStore) error {
	if compiled == nil {
		return nil
	}
	svcByBase := map[string]pod.CompiledService{}
	for _, svc := range compiled.Services {
		if _, exists := svcByBase[svc.BaseName]; !exists {
			svcByBase[svc.BaseName] = svc
		}
	}
	for service, result := range results {
		rc := resolved[service]
		if rc == nil || rc.ClawType != "openclaw" || result == nil {
			continue
		}
		compiledSvc, ok := svcByBase[service]
		if !ok {
			continue
		}
		effectiveUser := strings.TrimSpace(compiledSvc.User)
		if effectiveUser == "" {
			if images == nil || compiledSvc.Image == "" {
				continue
			}
			info, err := images.image(ctx, compiledSvc.Image)
			if err != nil {
				return fmt.Errorf("service %q: inspect Apple OpenClaw image user: %w", service, err)
			}
			effectiveUser = strings.TrimSpace(info.User)
		}
		if !isAppleDefaultRootUser(effectiveUser) {
			continue
		}
		for _, mount := range result.Mounts {
			if mount.ContainerPath != "/root/.openclaw/state" {
				continue
			}
			if mount.HostPath != "" {
				if err := os.Chmod(mount.HostPath, 0o700); err != nil {
					return fmt.Errorf("service %q: set Apple OpenClaw state permissions: %w", service, err)
				}
			}
			for _, hostPath := range mount.HostPathByService {
				if hostPath == "" {
					continue
				}
				if err := os.Chmod(hostPath, 0o700); err != nil {
					return fmt.Errorf("service %q: set Apple OpenClaw state permissions: %w", service, err)
				}
			}
		}
	}
	return nil
}

func isAppleDefaultRootUser(user string) bool {
	u := strings.TrimSpace(user)
	if u == "" {
		return true
	}
	uid, _, _ := strings.Cut(u, ":")
	uid = strings.TrimSpace(uid)
	return uid == "root" || uid == "0"
}
