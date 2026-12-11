//go:build !windows

package main

import "os"

// Linux has no GUI or interactive menu; no arguments and "gui" show CLI usage.
func runGui() {
	writeUsage(os.Stdout)
}
