//go:build spike

package main

import (
	"os"
	"testing"

	"github.com/mostlydev/clawdapus/internal/engine"
)

// TestMain pins Docker as the runtime for the Docker Compose spike suite in
// cmd/claw so running `-tags spike` on Apple Silicon Macs (where host default
// is Apple) still exercises compose.generated.yml and Docker CLI assertions.
// Apple-specific spikes (spike_apple_lifecycle_test.go) explicitly configure
// runtimeFlag / --runtime apple themselves.
func TestMain(m *testing.M) {
	if runtimeFlag == "" && os.Getenv(engine.EnvVar) == "" {
		runtimeFlag = string(engine.Docker)
	}
	os.Exit(m.Run())
}
