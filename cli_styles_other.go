//go:build !windows

package main

import "github.com/charmbracelet/lipgloss"

// CLI display styles (lipgloss degrades to plain text when piped/redirected;
// the share code itself stays plain text for easy copying).
var (
	styleTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	styleProbe = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	styleDim   = lipgloss.NewStyle().Faint(true)
)
