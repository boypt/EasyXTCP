//go:build windows

package main

import "easyxtcp/internal/frpc"

// maybeDashboard always uses line-by-line mode on Windows (status goes to the GUI log window).
func maybeDashboard(m *frpc.Manager, debug bool, logs *frpcLogTail, logLines int) bool {
	return false
}
