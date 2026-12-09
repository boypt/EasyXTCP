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

// Linux 下无参数进入交互式 CLI：有 TTY 用 huh 表单，无 TTY（如管道）回退行读取。
func runGui() {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		runGuiPlain()
		return
	}
	var mode string
	if err := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().
			Title(i18n.T("xfrp端口远程映射", "xfrp Port Mapper")).
			Description(i18n.T("选择工作模式", "Select working mode")).
			Options(
				huh.NewOption(i18n.T("受控端：分享本地目标", "Host: share local targets"), "share"),
				huh.NewOption(i18n.T("控制端：连接对端分享", "Client: connect to shared targets"), "visit"),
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
			Title(i18n.T("目标地址", "Target address")).
			Description(i18n.T("host:port，多个用逗号分隔", "host:port, comma-separated for multiple")).
			Value(&target).
			Validate(func(s string) error {
				_, err := parseTargetList(s)
				return err
			}),
		huh.NewConfirm().
			Title(i18n.T("显示 frpc 完整日志？", "Show full frpc logs?")).
			Description(i18n.T("默认只显示提炼后的状态", "Default: distilled status only")).
			Affirmative(i18n.T("显示", "Show")).
			Negative(i18n.T("不显示", "Hide")).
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
	bind := "127.0.0.1:6000"
	p2p := ""
	var debug bool
	err := huh.NewForm(huh.NewGroup(
		huh.NewInput().
			Title(i18n.T("分享码", "Share code")).
			Description(i18n.T("受控端给出的一段分享码（含全部目标）", "Share code from the host (covers all targets)")).
			Value(&code).
			Validate(func(s string) error {
				_, err := share.Decode(s)
				return err
			}),
		huh.NewInput().
			Title(i18n.T("首个连接的 STCP 中转监听", "First connection STCP relay listen")).
			Description(i18n.T("后续连接端口自动 +2", "Later connections auto +2")).
			Value(&bind).
			Validate(validateHostPort),
		huh.NewInput().
			Title(i18n.T("首个连接的 XTCP 直连监听", "First connection XTCP direct listen")).
			Description(i18n.T("回车自动（取 STCP 端口+1）", "Enter for auto (STCP port+1)")).
			Value(&p2p).
			Validate(validateOptionalHostPort),
		huh.NewConfirm().
			Title(i18n.T("显示 frpc 完整日志？", "Show full frpc logs?")).
			Affirmative(i18n.T("显示", "Show")).
			Negative(i18n.T("不显示", "Hide")).
			Value(&debug),
	)).Run()
	if err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return
		}
		fatal(err)
	}
	args := []string{"--code", code, "--bind", bind}
	if strings.TrimSpace(p2p) != "" {
		args = append(args, "--p2p-bind", p2p)
	}
	cmdVisit(append(args, debugArgs(debug)...))
}

// validateHostPort 校验单个 host:port。
func validateHostPort(s string) error {
	h, p, err := net.SplitHostPort(strings.TrimSpace(s))
	if err != nil {
		return errors.New(i18n.T("地址格式应为 host:port", "Address format: host:port"))
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 || strings.TrimSpace(h) == "" {
		return errors.New(i18n.T("地址或端口无效", "Invalid address or port"))
	}
	return nil
}

// validateOptionalHostPort 为空通过，否则按 host:port 校验。
func validateOptionalHostPort(s string) error {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return validateHostPort(s)
}

// runGuiPlain 无 TTY 回退：行读取菜单（管道/脚本可用）。
func runGuiPlain() {
	r := bufio.NewReader(os.Stdin)
	fmt.Println(i18n.T("=== xfrp端口远程映射 ===", "=== xfrp Port Mapper ==="))
	fmt.Println(i18n.T("1) 受控端：指定目标地址端口，生成 STCP+XTCP + 分享码", "1) Host: specify target address/port, generate STCP+XTCP + share code"))
	fmt.Println(i18n.T("2) 控制端：贴入分享码，生成本地监听 visitor（自动探测 P2P/中转二选一）", "2) Client: paste share code, generate local listeners (auto P2P/relay probe)"))
	choice := prompt(r, i18n.T("请选择 [1/2]: ", "Select [1/2]: "))
	switch choice {
	case "1":
		target := prompt(r, i18n.T("目标地址 (默认 127.0.0.1:3389，多个用逗号分隔): ", "Target (default 127.0.0.1:3389, comma-separated for multiple): "))
		if target == "" {
			target = "127.0.0.1:3389"
		}
		cmdShare(append([]string{"--target", target}, askDebug(r)...))
	case "2":
		code := prompt(r, i18n.T("贴入分享码: ", "Paste share code: "))
		bind := prompt(r, i18n.T("本地监听 STCP (默认 127.0.0.1:6000): ", "Local STCP listen (default 127.0.0.1:6000): "))
		if bind == "" {
			bind = "127.0.0.1:6000"
		}
		p2p := prompt(r, i18n.T("本地监听 XTCP/P2P (默认自动取上者端口+1，回车自动): ", "Local XTCP/P2P listen (default auto: previous port+1, Enter for auto): "))
		args := []string{"--code", code, "--bind", bind}
		if p2p != "" {
			args = append(args, "--p2p-bind", p2p)
		}
		cmdVisit(append(args, askDebug(r)...))
	default:
		fmt.Println(i18n.T("未知选项", "Unknown option"))
	}
}

// askDebug 交互末尾统一询问是否显示 frpc 完整日志。
func askDebug(r *bufio.Reader) []string {
	if d := prompt(r, i18n.T("显示 frpc 完整日志? [y/N]: ", "Show full frpc logs? [y/N]: ")); d == "y" || d == "Y" {
		return []string{"--debug"}
	}
	return nil
}
