//go:build !windows

package main

import (
	"bufio"
	"fmt"
	"os"
)

// Linux 下无参数进入交互式 CLI（与 Windows GUI 功能对等）。
func runGui() {
	r := bufio.NewReader(os.Stdin)
	fmt.Println("=== xfrp 包装终端 ===")
	fmt.Println("1) 受控端：指定目标地址端口，生成 STCP+XTCP + 分享码")
	fmt.Println("2) 控制端：贴入分享码，生成本地监听 visitor（自动探测 P2P/中转二选一）")
	choice := prompt(r, "请选择 [1/2]: ")
	debug := prompt(r, "显示 frpc 完整日志? [y/N]: ")
	dbgArgs := []string{}
	if debug == "y" || debug == "Y" {
		dbgArgs = []string{"--debug"}
	}
	switch choice {
	case "1":
		target := prompt(r, "目标地址 (默认 127.0.0.1:3389，多个用逗号分隔): ")
		if target == "" {
			target = "127.0.0.1:3389"
		}
		cmdShare(append([]string{"--target", target}, dbgArgs...))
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
		cmdVisit(append(args, dbgArgs...))
	default:
		fmt.Println("未知选项")
	}
}
