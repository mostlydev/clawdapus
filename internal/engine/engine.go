// Package engine selects the container runtime a pod runs on and records
// that choice beside the pod, so every later lifecycle command acts on the
// runtime that actually holds the pod's containers.
package engine

import (
	"fmt"
	"strings"
)

// Kind names a container runtime.
type Kind string

const (
	// Docker runs pods through Docker Compose.
	Docker Kind = "docker"
	// Apple runs pods on Apple's container runtime (the `container` CLI).
	Apple Kind = "apple"
)

// EnvVar selects the runtime when no --runtime flag is given.
const EnvVar = "CLAW_RUNTIME"

const autoValue = "auto"

// Source says where a Selection came from.
type Source string

const (
	SourceFlag    Source = "--runtime"
	SourceEnv     Source = EnvVar
	SourceDefault Source = "host default"
)

// Selection is the runtime requested for one command.
type Selection struct {
	Kind   Kind
	Source Source
	// Explicit is true when the operator named a concrete runtime. "auto",
	// from either the flag or the environment, is not explicit.
	Explicit bool
}

// Host describes the machine claw runs on.
type Host struct {
	OS   string // runtime.GOOS
	Arch string // runtime.GOARCH
}

// Select resolves the requested runtime. The flag wins over the environment,
// which wins over the host default. Empty values are unset.
func Select(flagValue, envValue string, host Host) (Selection, error) {
	for _, candidate := range []struct {
		value  string
		source Source
	}{
		{flagValue, SourceFlag},
		{envValue, SourceEnv},
	} {
		value := strings.ToLower(strings.TrimSpace(candidate.value))
		switch value {
		case "":
			continue
		case autoValue:
			return Selection{Kind: HostDefault(host), Source: candidate.source}, nil
		case string(Docker), string(Apple):
			return Selection{Kind: Kind(value), Source: candidate.source, Explicit: true}, nil
		default:
			return Selection{}, fmt.Errorf("%s: unknown runtime %q (want auto, docker or apple)", candidate.source, candidate.value)
		}
	}
	return Selection{Kind: HostDefault(host), Source: SourceDefault}, nil
}

// HostDefault is the runtime "auto" resolves to on a host.
//
// It is Docker everywhere for now. Apple hosts switch to Apple once the Apple
// backend can run a whole pod; until then a default that cannot start a pod
// would break every `claw up` on a Mac.
func HostDefault(Host) Kind {
	return Docker
}

// Capabilities says what a runtime can enforce, so features that depend on a
// guarantee fail closed where the runtime cannot give it. A field is added
// with the feature that consults it and a measured value for each runtime.
type Capabilities struct {
	// NativeArm64Only: images must have a linux/arm64 variant; nothing is
	// emulated implicitly.
	NativeArm64Only bool
	// LiveMountRemount: a bind mount can be flipped between read-only and
	// read-write while the container runs.
	LiveMountRemount bool
	// EgressAllowlist: outbound traffic can be limited to named destinations.
	EgressAllowlist bool
	// DockerSocketSidecars: sidecars that read the Docker socket can run.
	DockerSocketSidecars bool
	// SingleFileBindIsolated: binding one file does not share its directory.
	SingleFileBindIsolated bool
	// ManagedHealthScheduler: the runtime runs healthchecks and restart
	// policies after `claw up` returns.
	ManagedHealthScheduler bool
}

// CapabilitiesOf returns what kind can enforce.
func CapabilitiesOf(kind Kind) Capabilities {
	switch kind {
	case Apple:
		return Capabilities{NativeArm64Only: true}
	default:
		return Capabilities{
			LiveMountRemount:       true,
			DockerSocketSidecars:   true,
			SingleFileBindIsolated: true,
			ManagedHealthScheduler: true,
		}
	}
}
