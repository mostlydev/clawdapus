package docker

import (
	"bytes"
	"context"
	"fmt"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/mostlydev/clawdapus/internal/engine"
)

// Session reuses the Docker SDK connection across related read and exec calls.
type Session struct {
	client *client.Client
}

func openSession() (*Session, error) {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	return &Session{client: cli}, nil
}

// WithClient adapts an existing SDK connection whose lifecycle the caller owns.
func WithClient(cli *client.Client) *Session {
	return &Session{client: cli}
}

func (s *Session) Close() error { return s.client.Close() }

func (Backend) OpenContainers() (engine.ContainerSession, error) {
	session, err := openSession()
	if err != nil {
		return nil, err
	}
	return session, nil
}

func (b Backend) InspectContainer(ctx context.Context, id string) (engine.ContainerInfo, error) {
	session, err := b.OpenContainers()
	if err != nil {
		return engine.ContainerInfo{}, err
	}
	defer session.Close()
	return session.InspectContainer(ctx, id)
}

func (b Backend) Exec(ctx context.Context, id string, args []string) (string, string, int, error) {
	session, err := b.OpenContainers()
	if err != nil {
		return "", "", -1, err
	}
	defer session.Close()
	return session.Exec(ctx, id, args)
}

func (s *Session) InspectContainer(ctx context.Context, id string) (engine.ContainerInfo, error) {
	info, err := s.client.ContainerInspect(ctx, id)
	if err != nil {
		return engine.ContainerInfo{}, err
	}
	result := engine.ContainerInfo{}
	if info.ContainerJSONBase != nil {
		result.ID = info.ID
		if info.State != nil {
			result.State = &engine.ContainerState{Running: info.State.Running, Status: info.State.Status}
			if info.State.Health != nil {
				result.State.HealthStatus = info.State.Health.Status
			}
		}
	}
	if info.Config != nil {
		result.Labels = info.Config.Labels
	}
	return result, nil
}

func (s *Session) Exec(
	ctx context.Context,
	containerID string,
	cmd []string,
) (stdout, stderr string, exitCode int, err error) {
	cli := s.client
	execCfg := types.ExecConfig{
		Cmd:          cmd,
		AttachStdout: true,
		AttachStderr: true,
	}
	execID, err := cli.ContainerExecCreate(ctx, containerID, execCfg)
	if err != nil {
		return "", "", -1, fmt.Errorf("exec create failed: %w", err)
	}

	resp, err := cli.ContainerExecAttach(ctx, execID.ID, types.ExecStartCheck{})
	if err != nil {
		return "", "", -1, fmt.Errorf("exec attach failed: %w", err)
	}
	defer resp.Close()

	var stdoutBuf bytes.Buffer
	var stderrBuf bytes.Buffer
	copyDone := make(chan error, 1)
	go func() {
		_, copyErr := stdcopy.StdCopy(&stdoutBuf, &stderrBuf, resp.Reader)
		copyDone <- copyErr
	}()

	select {
	case copyErr := <-copyDone:
		if copyErr != nil {
			return "", "", -1, fmt.Errorf("exec read failed: %w", copyErr)
		}
	case <-ctx.Done():
		resp.Close()
		return "", "", -1, fmt.Errorf("exec timed out")
	}

	execInspect, err := cli.ContainerExecInspect(ctx, execID.ID)
	if err != nil {
		return "", "", -1, fmt.Errorf("exec inspect failed: %w", err)
	}
	return stdoutBuf.String(), stderrBuf.String(), execInspect.ExitCode, nil
}
