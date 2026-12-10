//go:build !windows

package frpc

import "os/exec"

// hideWindow is a no-op on non-Windows (the Linux CLI never creates a new window anyway).
func hideWindow(cmd *exec.Cmd) {}
