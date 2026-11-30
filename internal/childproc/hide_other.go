//go:build !windows

package childproc

import "os/exec"

func HideWindow(cmd *exec.Cmd) {}
