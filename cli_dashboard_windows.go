//go:build windows

package main

import "xfrp/internal/frpc"

// maybeDashboard Windows 下恒走逐行模式（状态进 GUI 日志窗）。
func maybeDashboard(m *frpc.Manager, debug bool) bool {
	return false
}
