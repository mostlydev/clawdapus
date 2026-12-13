package apple

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mostlydev/clawdapus/internal/engine"
)

func (r PodRuntime) DownPod(ctx context.Context, ref engine.PodRef, streams engine.Streams) error {
	lock, release, err := r.podLock(ctx, ref)
	if err != nil {
		return err
	}
	defer release()
	dir, err := podArtifactDir(ref)
	if err != nil {
		return err
	}
	state, err := loadPodState(ref)
	if err != nil {
		return err
	}
	invCtx, cancelInv := context.WithTimeout(ctx, appleCleanupStepTimeout)
	observed, err := r.inventory(invCtx, false)
	cancelInv()
	if err != nil {
		return err
	}
	generations := []*engine.Generation{state.Pending, state.Committed}
	for _, gen := range generations {
		if err := observed.check(*state, gen); err != nil {
			return err
		}
	}
	// An owned name with an unexpected generation is not proof of an
	// admitted workload. Do not remove anything if the journal cannot explain it.
	for id, item := range observed.containers {
		if belongsTo(item.Configuration.Labels, *state) &&
			!containsGenerationContainer(state.Pending, item) && !containsGenerationContainer(state.Committed, item) {
			return fmt.Errorf("Apple container %q has an unrecorded generation; refusing teardown", id)
		}
	}

	for _, gen := range generations {
		if err := stopWatcher(ctx, dir, gen); err != nil {
			return err
		}
	}
	removed := map[string]bool{}
	for _, gen := range generations {
		if gen == nil {
			continue
		}
		for i := len(gen.Containers) - 1; i >= 0; i-- {
			id := gen.Containers[i].ID
			if item, exists := observed.containers[id]; exists && !removed[id] && containsGenerationContainer(gen, item) {
				if err := r.removeOwnedContainer(ctx, *state, item, streams); err != nil {
					return err
				}
				removed[id] = true
			}
		}
	}
	for _, gen := range generations {
		if gen == nil {
			continue
		}
		for _, name := range gen.Networks {
			if err := r.removeNetwork(ctx, *state, name); err != nil {
				return err
			}
		}
		if err := removeGenerationDir(dir, gen.ID); err != nil {
			return err
		}
	}
	if err := removeArtifact(filepath.Join(dir, PodArtifactName)); err != nil {
		return err
	}
	return lock.Remove()
}

func (r PodRuntime) removeNetwork(ctx context.Context, state engine.State, name string) error {
	listCtx, cancelList := context.WithTimeout(ctx, appleCleanupStepTimeout)
	networks, err := r.networks(listCtx)
	cancelList()
	if err != nil {
		return err
	}
	obj, exists := networks[name]
	if !exists {
		return nil
	}
	if !belongsTo(obj.Configuration.Labels, state) {
		return fmt.Errorf("refusing to remove unowned Apple network %q", name)
	}
	delCtx, cancelDel := context.WithTimeout(ctx, appleCleanupStepTimeout)
	_, err = r.checked(delCtx, PodCommand{Args: []string{"network", "delete", name}})
	cancelDel()
	if err != nil {
		return err
	}
	verifyCtx, cancelVerify := context.WithTimeout(ctx, appleCleanupStepTimeout)
	networks, err = r.networks(verifyCtx)
	cancelVerify()
	if err != nil {
		return err
	}
	if _, found := networks[name]; found {
		return fmt.Errorf("Apple network %q is still present after deletion", name)
	}
	return nil
}

// Runtime materialization can replace .claw-runtime on a subsequent up.
// Generation bind sources must live outside that replaceable tree.
func generationDir(dir, id string, create bool) (string, error) {
	if !validGenerationID(id) {
		return "", fmt.Errorf("invalid Apple generation identity")
	}
	base := filepath.Join(dir, ".claw-apple")
	if create {
		if err := os.Mkdir(base, 0o700); err != nil && !os.IsExist(err) {
			return "", err
		}
	}
	info, err := os.Lstat(base)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("Apple generation directory must be a private, non-symlink directory")
	}
	path := filepath.Join(base, "gen-"+id)
	if create {
		if err := os.Mkdir(path, 0o700); err != nil {
			return "", err
		}
	}
	return path, nil
}

func removeGenerationDir(dir, id string) error {
	path, err := generationDir(dir, id, false)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dir, ".claw-apple"))
	return nil
}

func writeArtifact(path string, content []byte) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".apple-artifact-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(content); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	fd, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer fd.Close()
	return fd.Sync()
}
