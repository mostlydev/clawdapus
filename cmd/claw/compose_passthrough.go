package main

import (
	"context"
	"fmt"
	"os"

	enginedocker "github.com/mostlydev/clawdapus/internal/engine/docker"
	"github.com/spf13/cobra"
)

var composePassthroughCmd = &cobra.Command{
	Use:                "compose [subcommand] [args...]",
	Short:              "Run any docker compose command against the generated compose file",
	DisableFlagParsing: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return fmt.Errorf("usage: claw compose <subcommand> [args...]")
		}

		var generatedPath string
		var err error
		if composePassthroughAllowsStaleGenerated(args) {
			generatedPath, err = resolveComposeGeneratedPathAllowStale(os.Stderr)
		} else {
			generatedPath, err = resolveComposeGeneratedPath()
		}
		if err != nil {
			return err
		}

		composeArgs := append([]string{"compose", "-f", generatedPath}, args...)
		streams := cliOutput()
		streams.Stdin = os.Stdin
		if err := enginedocker.RunCLI(context.Background(), streams, composeArgs...); err != nil {
			return fmt.Errorf("docker compose %s failed: %w", args[0], err)
		}
		return nil
	},
}

func composePassthroughAllowsStaleGenerated(args []string) bool {
	return len(args) > 0 && args[0] == "build"
}

func init() {
	rootCmd.AddCommand(composePassthroughCmd)
}
