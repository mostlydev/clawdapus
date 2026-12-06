package main

import (
	"fmt"
	"path/filepath"

	"github.com/mostlydev/clawdapus/internal/doctor"
	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Check that the selected container runtime is usable",
	Long: `Check that the selected container runtime is usable.

The runtime is chosen by --runtime, then $CLAW_RUNTIME, then the host default.
Docker checks the Docker CLI, buildx and compose. Apple checks the host, the
container CLI and its service. Nothing is started and no other runtime is tried.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		sel, err := selectedRuntime()
		if err != nil {
			return err
		}
		fmt.Printf("%-10s %s (%s)\n", "runtime", sel.Kind, sel.Source)

		var results []doctor.CheckResult
		if sel.Kind == engine.Apple {
			for _, check := range applePreflight(cmd.Context()) {
				results = append(results, doctor.CheckResult(check))
			}
			if file, err := lifecyclePodFile(); err == nil {
				if needed, healthy := appleMonitorHealth(filepath.Dir(file)); needed && !healthy {
					results = append(results, doctor.CheckResult{Name: "monitor", Detail: "Apple pod monitor is not running or is stale; re-run 'claw up -d'"})
				}
			}
		} else {
			results = doctor.RunAll()
		}
		allOK := true

		for _, result := range results {
			status := "OK"
			if !result.OK {
				status = "FAIL"
				allOK = false
			}

			if result.Version != "" {
				fmt.Printf("%-10s %-4s %s\n", result.Name, status, result.Version)
			} else {
				fmt.Printf("%-10s %-4s %s\n", result.Name, status, result.Detail)
			}
		}

		if !allOK {
			return fmt.Errorf("one or more checks failed")
		}

		return nil
	},
}

func init() {
	rootCmd.AddCommand(doctorCmd)
}
