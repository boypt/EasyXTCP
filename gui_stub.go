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
			Title("xfrp端口远程映射").
			Description("选择工作模式").
			Options(
				huh.NewOption("受控端：分享本地目标", "share"),
				huh.NewOption("控制端：连接对端分享", "visit"),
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
			Title("目标地址").
			Description("host:port，多个用逗号分隔").
			Value(&target).
			Validate(func(s string) error {
				_, err := parseTargetList(s)
				return err
			}),
		huh.NewConfirm().
			Title("显示 frpc 完整日志？").
			Description("默认只显示提炼后的状态").
			Affirmative("显示").
			Negative("不显示").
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
			Title("分享码").
			Description("受控端给出的一段分享码（含全部目标）").
			Value(&code).
			Validate(func(s string) error {
				_, err := share.Decode(s)
				return err
			}),
		huh.NewInput().
			Title("首个连接的 STCP 中转监听").
			Description("后续连接端口自动 +2").
			Value(&bind).
			Validate(validateHostPort),
		huh.NewInput().
			Title("首个连接的 XTCP 直连监听").
			Description("回车自动（取 STCP 端口+1）").
			Value(&p2p).
			Validate(validateOptionalHostPort),
		huh.NewConfirm().
			Title("显示 frpc 完整日志？").
			Affirmative("显示").
			Negative("不显示").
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
		return fmt.Errorf("地址格式应为 host:port")
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 || strings.TrimSpace(h) == "" {
		return fmt.Errorf("地址或端口无效")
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
	fmt.Println("=== xfrp端口远程映射 ===")
	fmt.Println("1) 受控端：指定目标地址端口，生成 STCP+XTCP + 分享码")
	fmt.Println("2) 控制端：贴入分享码，生成本地监听 visitor（自动探测 P2P/中转二选一）")
	choice := prompt(r, "请选择 [1/2]: ")
	switch choice {
	case "1":
		target := prompt(r, "目标地址 (默认 127.0.0.1:3389，多个用逗号分隔): ")
		if target == "" {
			target = "127.0.0.1:3389"
		}
		cmdShare(append([]string{"--target", target}, askDebug(r)...))
	case "2":
		code := prompt(r, "贴入分享码: ")
		bind := prompt(r, "本地监听 STCP (默认 127.0.0.1:6000): ")
		if bind == "" {
			bind = "127.0.0.1:6000"
		}
		p2p := prompt(r, "本地监听 XTCP/P2P (默认自动取上者端口+1，回车自动): ")
		args := []string{"--code", code, "--bind", bind}
		if p2p != "" {
			args = append(args, "--p2p-bind", p2p)
		}
		cmdVisit(append(args, askDebug(r)...))
	default:
		fmt.Println("未知选项")
	}
}

// askDebug 交互末尾统一询问是否显示 frpc 完整日志。
func askDebug(r *bufio.Reader) []string {
	if d := prompt(r, "显示 frpc 完整日志? [y/N]: "); d == "y" || d == "Y" {
		return []string{"--debug"}
	}
	return nil
}
