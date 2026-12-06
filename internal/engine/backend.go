package engine

import (
	"context"
	"io"
)

// Backend is the runtime contract used by the pod compiler and lifecycle
// commands. Runtime-specific artifact rendering is separate from applying it.
type Backend interface {
	ImageBackend
	PodBackend
	ContainerBackend
}

type ImageBackend interface {
	ImageExists(ctx context.Context, ref string) bool
	ImageInspect(ctx context.Context, ref string) (ImageInfo, error)
	ImagePull(ctx context.Context, ref string, streams Streams) error
	ImageBuild(ctx context.Context, opts ImageBuildOptions) error
	ImageTag(ctx context.Context, source, target string, streams Streams) error
	ImageRemove(ctx context.Context, ref string) error
	// ExtractFileFromImage does not start the image. A missing file matches
	// os.ErrNotExist. Transport and image availability errors remain distinct.
	ExtractFileFromImage(ctx context.Context, ref, path string) ([]byte, error)
}

type ImageInfo struct {
	ID          string
	Digest      string
	RepoTags    []string
	RepoDigests []string
	Labels      map[string]string
	Environment []string
	User        string
	Volumes     map[string]struct{}
	Platforms   []Platform
}

type Platform struct {
	OS           string
	Architecture string
	Variant      string
}

type Streams struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

type ImageBuildOptions struct {
	Tag        string
	Dockerfile string
	// DockerfileContent is built from a scratch context owned by the backend.
	DockerfileContent *string
	ContextDir        string
	Pull              bool
	NoCache           bool
	Target            string
	BuildArgs         []BuildArg
	Streams           Streams
}

type BuildArg struct {
	Name    string
	Value   string
	Inherit bool
}

type PodBackend interface {
	ApplyPod(ctx context.Context, pod PodRef, opts ApplyOptions) error
	DownPod(ctx context.Context, pod PodRef, streams Streams) error
	ListPodContainers(ctx context.Context, pod PodRef, opts ContainerListOptions) ([]string, error)
	Logs(ctx context.Context, pod PodRef, opts LogOptions) error
	StopAndVerifyGone(ctx context.Context, pod PodRef, service string, streams Streams) error
}

type PodRef struct {
	ArtifactPath string
}

type ApplyOptions struct {
	Detached      bool
	ForceRecreate bool
	Services      []string
	Streams       Streams
}

type ContainerListOptions struct {
	All      bool
	Services []string
}

type LogOptions struct {
	Follow   bool
	Services []string
	Streams  Streams
}

type ContainerBackend interface {
	ContainerOpener
	InspectContainer(ctx context.Context, id string) (ContainerInfo, error)
	Exec(ctx context.Context, id string, args []string) (stdout, stderr string, exitCode int, err error)
	RunContainer(ctx context.Context, opts RunOptions) (Result, error)
}

// ContainerOpener allows a driver to reuse one runtime connection for a
// post-apply or health check.
type ContainerOpener interface {
	OpenContainers() (ContainerSession, error)
}

type ContainerSession interface {
	InspectContainer(ctx context.Context, id string) (ContainerInfo, error)
	Exec(ctx context.Context, id string, args []string) (stdout, stderr string, exitCode int, err error)
	Close() error
}

type ContainerInfo struct {
	ID     string
	Labels map[string]string
	State  *ContainerState
}

type ContainerState struct {
	Running      bool
	Status       string
	HealthStatus string
	HealthDetail string
}

type RunOptions struct {
	Name    string
	Streams Streams
	Image   string
	Args    []string
	Remove  bool
}
