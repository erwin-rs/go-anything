//go:build !windows

package migrate

import (
	"os/exec"
	"syscall"
)

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Negative PID signals the entire process group so wrapper scripts and
		// child servers (npm, uvicorn, php, laravel) do not leak orphaned sockets.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
