// Package childproc configures noninteractive desktop worker processes.
package childproc

import (
	"os/exec"
	"syscall"
)

func HideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
