//go:build !unix

package agent

import (
	"os/exec"
	"time"
)

func setupProcess(cmd *exec.Cmd) {
	cmd.WaitDelay = 5 * time.Second
}
