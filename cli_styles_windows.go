//go:build windows

package main

// Windows builds use a GUI subsystem and have no terminal output to style.
// Keep the shared CLI paths buildable without linking a terminal styling stack.
type plainStyle struct{}

func (plainStyle) Render(s string) string { return s }

var (
	styleTitle plainStyle
	styleProbe plainStyle
	styleDim   plainStyle
)
