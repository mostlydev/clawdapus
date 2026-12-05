package runtime

import (
	"context"
	"fmt"
	"strings"

	"github.com/mostlydev/clawdapus/internal/engine"
	enginedocker "github.com/mostlydev/clawdapus/internal/engine/docker"
	"github.com/mostlydev/clawdapus/internal/skillmd"
)

// GenerateServiceSkillFallback produces a markdown skill file describing
// how to reach a service surface when no service-emitted skill exists.
func GenerateServiceSkillFallback(target string, ports []string) string {
	var b strings.Builder

	b.WriteString(fmt.Sprintf("# %s (service surface)\n\n", target))
	b.WriteString("## Connection\n")
	b.WriteString(fmt.Sprintf("- **Hostname:** %s\n", target))
	b.WriteString("- **Network:** claw-internal (pod-internal, no external access)\n")
	if len(ports) > 0 {
		b.WriteString(fmt.Sprintf("- **Ports:** %s\n", strings.Join(ports, ", ")))
	}
	b.WriteString("\n## Usage\n")
	b.WriteString(fmt.Sprintf("This service is available to you within the pod network.\n"))
	b.WriteString(fmt.Sprintf("Use the hostname `%s` to connect.\n", target))
	b.WriteString("Credentials, if required, are provided via environment variables.\n")

	skillID := strings.TrimSpace(strings.ReplaceAll(target, "/", "-"))
	if skillID == "" {
		skillID = "unknown"
	}
	return skillmd.Format(
		fmt.Sprintf("surface-%s", skillID),
		fmt.Sprintf("Connection details for the %s service surface.", target),
		b.String(),
	)
}

// ExtractServiceSkill extracts a skill file from a service image using Docker.
// Creates a temporary container (without starting it), copies the file out,
// then removes the container.
func ExtractServiceSkill(imageRef string, skillEmitPath string) ([]byte, error) {
	return enginedocker.ExtractServiceSkill(context.Background(), imageRef, skillEmitPath)
}

// ExtractServiceSkillFrom copies a skill from the selected runtime's image
// store without executing the image.
func ExtractServiceSkillFrom(ctx context.Context, images engine.ImageBackend, imageRef, skillPath string) ([]byte, error) {
	return images.ExtractFileFromImage(ctx, imageRef, skillPath)
}
