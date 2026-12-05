package main

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/mostlydev/clawdapus/internal/driver"
	_ "github.com/mostlydev/clawdapus/internal/driver/hermes"
	_ "github.com/mostlydev/clawdapus/internal/driver/nanobot"
	_ "github.com/mostlydev/clawdapus/internal/driver/openclaw"
	_ "github.com/mostlydev/clawdapus/internal/driver/picoclaw"
	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/engine/apple"
	"github.com/spf13/cobra"
)

var composeHealthCmd = &cobra.Command{
	Use:   "health",
	Short: "Show health status of Claw pod containers",
	RunE: func(cmd *cobra.Command, args []string) error {

		ref, isApple, err := appleLifecycleRef(cmd.Context(), skipStalenessCheck)
		if err != nil {
			return err
		}
		var podRuntime engine.PodBackend = dockerRuntime
		var containerRuntime engine.ContainerBackend = dockerRuntime
		ctx := context.Background()
		if isApple {
			runtime := apple.PodRuntime{}
			podRuntime, containerRuntime = runtime, runtime
			ctx = cmd.Context()
		} else {
			path, err := resolveComposeGeneratedPath()
			if err != nil {
				return err
			}
			ref.ArtifactPath = path
		}
		ids, err := podRuntime.ListPodContainers(ctx, ref, engine.ContainerListOptions{All: isApple})
		if err != nil {
			if isApple {
				return err
			}
			return fmt.Errorf("docker compose ps: %w", err)
		}

		if len(ids) == 0 {
			fmt.Println("No running containers found.")
			return nil
		}

		cli, err := containerRuntime.OpenContainers()
		if err != nil {
			return fmt.Errorf("docker client: %w", err)
		}
		defer cli.Close()

		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "SERVICE\tSTATUS\tDETAIL")

		for _, id := range ids {
			info, err := cli.InspectContainer(ctx, id)
			if err != nil {
				fmt.Fprintf(w, "%s\t%s\t%s\n", shortContainerID(id), "error", fmt.Sprintf("inspect failed: %v", err))
				continue
			}

			labels := info.Labels

			serviceName := labels["claw.service"]
			if serviceName == "" {
				serviceName = labels["com.docker.compose.service"]
			}
			if serviceName == "" {
				serviceName = shortContainerID(id)
			}

			clawType := labels["claw.type"]
			if clawType == "" || (isApple && (info.State == nil || !info.State.Running || info.State.HealthStatus != "")) {
				status, detail := nativeContainerStatus(info)
				fmt.Fprintf(w, "%s\t%s\t%s\n", serviceName, status, detail)
				continue
			}

			d, err := driver.Lookup(clawType)
			if err != nil {
				fmt.Fprintf(w, "%s\t%s\t%s\n", serviceName, "error", fmt.Sprintf("unknown driver: %s", clawType))
				continue
			}

			h, err := d.HealthProbe(driver.ContainerRef{
				ContainerID: id,
				ServiceName: serviceName,
				Runtime:     containerRuntime,
			})
			if err != nil {
				fmt.Fprintf(w, "%s\t%s\t%s\n", serviceName, "error", err.Error())
				continue
			}

			status := "unhealthy"
			if h.OK {
				status = "healthy"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", serviceName, status, h.Detail)
		}

		w.Flush()
		return nil
	},
}

func nativeContainerStatus(info engine.ContainerInfo) (string, string) {
	if info.State == nil {
		return "unknown", "state unavailable"
	}

	if info.State.HealthStatus != "" {
		if info.State.HealthDetail != "" {
			return info.State.HealthStatus, info.State.HealthDetail
		}
		return info.State.HealthStatus, "native docker healthcheck"
	}

	if info.State.Running {
		return "running", "native (no claw driver)"
	}

	if info.State.Status != "" {
		return info.State.Status, "native (no claw driver)"
	}

	return "unknown", "native (no claw driver)"
}

func shortContainerID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}

func init() {
	rootCmd.AddCommand(composeHealthCmd)
}
