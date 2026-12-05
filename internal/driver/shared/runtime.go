package shared

import (
	"github.com/mostlydev/clawdapus/internal/engine"
	enginedocker "github.com/mostlydev/clawdapus/internal/engine/docker"
)

// OpenContainers uses the caller's runtime. Drivers invoked by older Docker
// callers without an explicit runtime keep the default Docker connection.
func OpenContainers(runtime engine.ContainerOpener) (engine.ContainerSession, error) {
	if runtime == nil {
		runtime = enginedocker.Backend{}
	}
	return runtime.OpenContainers()
}
