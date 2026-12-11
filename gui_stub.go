//go:build !windows

package main

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"xfrp/internal/i18n"

	"github.com/charmbracelet/huh"
	"golang.org/x/term"
	"xfrp/internal/share"
)

// On Linux, no arguments enters the interactive CLI: with a TTY use huh forms, without a TTY (e.g. a pipe) fall back to line reading.
func runGui() {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		runGuiPlain()
		return
	}
	var mode string
	if err := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().
			Title(i18n.T("xfrp Port Mapper")).
			Description(i18n.T("Select working mode")).
			Options(
				huh.NewOption(i18n.T("Host: share local targets"), "share"),
				huh.NewOption(i18n.T("Client: connect to shared targets"), "visit"),
			).
			Value(&mode),
	)).Run(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return
		}
		fatal(err)
	}
	switch mode {
	case "share":
		runShareForm()
	case "visit":
		runVisitForm()
	}
}

func debugArgs(debug bool) []string {
	if debug {
		return []string{"--debug"}
	}
	return nil
}

func runShareForm() {
	target := "127.0.0.1:3389"
	var debug bool
	err := huh.NewForm(huh.NewGroup(
		huh.NewInput().
			Title(i18n.T("Target address")).
			Description(i18n.T("host:port, comma-separated for multiple")).
			Value(&target).
			Validate(func(s string) error {
				_, err := parseTargetList(s)
				return err
			}),
		huh.NewConfirm().
			Title(i18n.T("Show full frpc logs?")).
			Description(i18n.T("Default: distilled status only")).
			Affirmative(i18n.T("Show")).
			Negative(i18n.T("Hide")).
			Value(&debug),
	)).Run()
	if err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return
		}
		fatal(err)
	}
	cmdShare(append([]string{"--target", target}, debugArgs(debug)...))
}

func runVisitForm() {
	var code string
	listen := "127.0.0.1"
	bind := "127.0.0.1:6000"
	p2p := ""
	var debug bool
	err := huh.NewForm(huh.NewGroup(
		huh.NewInput().
			Title(i18n.T("Share code")).
			Description(i18n.T("Share code from the host (covers all targets)")).
			Value(&code).
			Validate(func(s string) error {
				_, err := share.Decode(s)
				return err
			}),
		huh.NewInput().
			Title(i18n.T("Listen address")).
			Description(i18n.T("Default 127.0.0.1, 0.0.0.0 for all interfaces")).
			Value(&listen).
			Validate(validateListenIP),
		huh.NewInput().
			Title(i18n.T("First connection STCP relay listen")).
			Description(i18n.T("Later connections auto +2")).
			Value(&bind).
			Validate(validateHostPort),
		huh.NewInput().
			Title(i18n.T("First connection XTCP direct listen")).
			Description(i18n.T("Enter for auto (STCP port+1)")).
			Value(&p2p).
			Validate(validateOptionalHostPort),
		huh.NewConfirm().
			Title(i18n.T("Show full frpc logs?")).
			Affirmative(i18n.T("Show")).
			Negative(i18n.T("Hide")).
			Value(&debug),
	)).Run()
	if err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return
		}
		fatal(err)
	}
	bind, p2p = applyListenDefault(listen, bind, p2p)
	args := []string{"--code", code, "--listen", listen, "--bind", bind}
	if strings.TrimSpace(p2p) != "" {
		args = append(args, "--p2p-bind", p2p)
	}
	cmdVisit(append(args, debugArgs(debug)...))
}

// validateListenIP accepts a listen IP (0.0.0.0 opens all interfaces).
func validateListenIP(s string) error {
	if net.ParseIP(strings.TrimSpace(s)) == nil {
		return errors.New(i18n.T("Invalid listen address"))
	}
	return nil
}

// applyListenDefault fills a default 127.0.0.1 host in bind/p2p with the
// global listen IP, so an untouched host follows --listen while an explicitly
// typed host keeps working as a per-connection override.
func applyListenDefault(listen, bind, p2p string) (string, string) {
	listen = strings.TrimSpace(listen)
	if listen == "" || net.ParseIP(listen) == nil {
		return bind, p2p
	}
	if h, p, err := net.SplitHostPort(strings.TrimSpace(bind)); err == nil && h == "127.0.0.1" {
		bind = net.JoinHostPort(listen, p)
	}
	if strings.TrimSpace(p2p) != "" {
		if h, p, err := net.SplitHostPort(strings.TrimSpace(p2p)); err == nil && h == "127.0.0.1" {
			p2p = net.JoinHostPort(listen, p)
		}
	}
	return bind, p2p
}

// validateHostPort validates a single host:port.
func validateHostPort(s string) error {
	h, p, err := net.SplitHostPort(strings.TrimSpace(s))
	if err != nil {
		return errors.New(i18n.T("Address format: host:port"))
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 || strings.TrimSpace(h) == "" {
		return errors.New(i18n.T("Invalid address or port"))
	}
	return nil
}

// validateOptionalHostPort passes when empty, otherwise validates as host:port.
func validateOptionalHostPort(s string) error {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return validateHostPort(s)
}

// runGuiPlain is the no-TTY fallback: a line-reading menu (usable with pipes/scripts).
func runGuiPlain() {
	r := bufio.NewReader(os.Stdin)
	fmt.Println(i18n.T("=== xfrp Port Mapper ==="))
	fmt.Println(i18n.T("1) Host: specify target address/port, generate STCP+XTCP + share code"))
	fmt.Println(i18n.T("2) Client: paste share code, generate local listeners (auto P2P/relay probe)"))
	choice := prompt(r, i18n.T("Select [1/2]: "))
	switch choice {
	case "1":
		target := prompt(r, i18n.T("Target (default 127.0.0.1:3389, comma-separated for multiple): "))
		if target == "" {
			target = "127.0.0.1:3389"
		}
		cmdShare(append([]string{"--target", target}, askDebug(r)...))
	case "2":
		code := prompt(r, i18n.T("Paste share code: "))
		listen := prompt(r, i18n.T("Local listen address (default 127.0.0.1, 0.0.0.0 for all): "))
		if listen == "" {
			listen = "127.0.0.1"
		}
		if net.ParseIP(strings.TrimSpace(listen)) == nil {
			fmt.Println(i18n.T("Invalid listen address"))
			return
		}
		bind := prompt(r, i18n.T("Local STCP listen (default 127.0.0.1:6000): "))
		if bind == "" {
			bind = "127.0.0.1:6000"
		}
		p2p := prompt(r, i18n.T("Local XTCP/P2P listen (default auto: previous port+1, Enter for auto): "))
		bind, p2p = applyListenDefault(listen, bind, p2p)
		args := []string{"--code", code, "--listen", listen, "--bind", bind}
		if p2p != "" {
			args = append(args, "--p2p-bind", p2p)
		}
		cmdVisit(append(args, askDebug(r)...))
	default:
		fmt.Println(i18n.T("Unknown option"))
	}
}

// askDebug asks once at the end of the interactive flow whether to show full frpc logs.
func askDebug(r *bufio.Reader) []string {
	if d := prompt(r, i18n.T("Show full frpc logs? [y/N]: ")); d == "y" || d == "Y" {
		return []string{"--debug"}
	}
	return nil
}
