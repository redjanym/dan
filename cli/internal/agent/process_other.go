//go:build !unix

package agent

import "os/exec"

func setupProcess(cmd *exec.Cmd) {
	cmd.WaitDelay = gracePeriod
}

func killTree(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
