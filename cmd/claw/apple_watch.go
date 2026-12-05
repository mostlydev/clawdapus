package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine/apple"
	"github.com/spf13/cobra"
)

var appleWatchPodDir, appleWatchGeneration string

var appleWatchCmd = &cobra.Command{
	Use:               "_apple-watch",
	Hidden:            true,
	Args:              cobra.NoArgs,
	PersistentPostRun: func(*cobra.Command, []string) {},
	RunE: func(cmd *cobra.Command, _ []string) error {
		return (apple.PodRuntime{}).WatchPod(cmd.Context(), appleWatchPodDir, appleWatchGeneration, os.Stdin)
	},
}

func init() {
	appleWatchCmd.Flags().StringVar(&appleWatchPodDir, "pod-dir", "", "Apple pod directory")
	appleWatchCmd.Flags().StringVar(&appleWatchGeneration, "generation", "", "Apple pod generation")
	rootCmd.AddCommand(appleWatchCmd)
}

var appleWatchExecutable = os.Executable

func launchAppleWatch(ctx context.Context, podDir, generation string, probes apple.WatchInput) error {
	executable, err := appleWatchExecutable()
	if err != nil {
		return err
	}
	input, err := json.Marshal(probes)
	if err != nil || len(input) > 256<<10 {
		return fmt.Errorf("Apple healthcheck input exceeds the monitor limit")
	}
	cmd := exec.Command(executable, "_apple-watch", "--pod-dir", podDir, "--generation", generation)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = bytes.NewReader(input)
	cmd.Env = appleWatchEnv()
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	wait, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if apple.WatcherReady(podDir, generation, pid) {
			return nil
		}
		select {
		case <-exited:
			return fmt.Errorf("Apple monitor exited before acquiring its generation lease")
		case <-wait.Done():
			return fmt.Errorf("Apple monitor did not acquire its generation lease: %w", wait.Err())
		case <-tick.C:
		}
	}
}

func appleWatchEnv() []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "PATH", "HOME", "USER", "LOGNAME", "TMPDIR", "SHELL", "LANG", "LC_ALL":
			env = append(env, entry)
		}
	}
	return env
}
