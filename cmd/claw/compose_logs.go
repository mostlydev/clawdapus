package main

import (
	"context"
	"fmt"

	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/engine/apple"
	"github.com/spf13/cobra"
)

var composeLogsFollow bool

var composeLogsCmd = &cobra.Command{
	Use:   "logs [service]",
	Short: "Stream logs from a Claw pod",
	RunE: func(cmd *cobra.Command, args []string) error {

		ref, isApple, err := appleLifecycleRef(cmd.Context(), skipStalenessCheck)
		if err != nil {
			return err
		}
		opts := engine.LogOptions{Follow: composeLogsFollow, Services: args, Streams: cliOutput()}
		if isApple {
			return (apple.PodRuntime{}).Logs(cmd.Context(), ref, opts)
		}
		generatedPath, err := resolveComposeGeneratedPath()
		if err != nil {
			return err
		}

		if err := dockerRuntime.Logs(context.Background(), engine.PodRef{ArtifactPath: generatedPath}, opts); err != nil {
			return fmt.Errorf("docker compose logs failed: %w", err)
		}
		return nil
	},
}

func init() {
	composeLogsCmd.Flags().BoolVar(&composeLogsFollow, "follow", false, "Follow log output")
	rootCmd.AddCommand(composeLogsCmd)
}
