//go:build windows

package frpc

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps the frpc child process from popping up a console window (runs in the background under the GUI).
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
