package main

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/spf13/cobra"
)

var composeDownCmd = &cobra.Command{
	Use:   "down",
	Short: "Stop and remove a Claw pod",
	RunE: func(cmd *cobra.Command, args []string) error {
		skipStalenessCheck = true
		defer func() { skipStalenessCheck = false }()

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
		return engine.RemoveState(filepath.Dir(generatedPath))
	},
}

func init() {
	rootCmd.AddCommand(composeDownCmd)
}
