package main

import (
	"context"
	"fmt"

	"github.com/mostlydev/clawdapus/internal/engine"
	enginedocker "github.com/mostlydev/clawdapus/internal/engine/docker"
	"github.com/spf13/cobra"
)

var composePsCmd = &cobra.Command{
	Use:   "ps",
	Short: "Show status of Claw pod containers",
	RunE: func(cmd *cobra.Command, args []string) error {

		ref, isApple, err := appleLifecycleRef(cmd.Context(), skipStalenessCheck)
		if err != nil {
			return err
		}
		if isApple {
			return showApplePodStatus(cmd.Context(), ref)
		}
		generatedPath, err := resolveComposeGeneratedPath()
		if err != nil {
			return err
		}

		if err := enginedocker.ShowPodStatus(context.Background(), engine.PodRef{ArtifactPath: generatedPath}, cliOutput()); err != nil {
			return fmt.Errorf("docker compose ps failed: %w", err)
		}
		return nil
	},
}

func init() {
	rootCmd.AddCommand(composePsCmd)
}
