//go:build unix

package agent

import (
	"os/exec"
	"syscall"
	"time"
)

// setupProcess runs the agent in its own process group so that cancelling a
// turn stops the agent and every tool it spawned, and so that Ctrl+C in the
// terminal reaches dan (which decides what to do) rather than the agent.
func setupProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	cmd.WaitDelay = 5 * time.Second
}
