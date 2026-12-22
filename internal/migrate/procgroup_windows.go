//go:build windows

package migrate

import "os/exec"

func configureProcessGroup(cmd *exec.Cmd) {
	// Default exec.CommandContext cancellation kills the child process on Windows.
	_ = cmd
}
