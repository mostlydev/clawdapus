package main

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/engine/apple"
	"github.com/spf13/cobra"
)

var composeDownCmd = &cobra.Command{
	Use:   "down",
	Short: "Stop and remove a Claw pod",
	RunE: func(cmd *cobra.Command, args []string) error {
		skipStalenessCheck = true
		defer func() { skipStalenessCheck = false }()

		source, err := lifecyclePodFile()
		if err != nil {
			return err
		}
		lock, err := engine.WaitPodLock(cmd.Context(), filepath.Dir(source))
		if err != nil {
			return err
		}
		defer lock.Close()
		ref, isApple, err := appleLifecycleRefFor(cmd.Context(), source, true)
		if err != nil {
			return err
		}
		if isApple {
			return (apple.PodRuntime{Lock: lock}).DownPod(cmd.Context(), ref, cliOutput())
		}
		generatedPath, err := resolveComposeGeneratedPath()
		if err != nil {
			return err
		}
		afterDown, release, err := finalizeRunsBeforeDown(filepath.Dir(generatedPath), generatedPath)
		if err != nil {
			return err
		}
		defer release()

		if err := dockerRuntime.DownPod(context.Background(), engine.PodRef{ArtifactPath: generatedPath}, cliOutput()); err != nil {
			return fmt.Errorf("docker compose down failed: %w", err)
		}
		if err := afterDown(); err != nil {
			return err
		}
		// The pod is gone, so it may next be brought up on either runtime.
		return lock.Remove()
	},
}

func init() {
	rootCmd.AddCommand(composeDownCmd)
}
