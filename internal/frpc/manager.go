package frpc

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

// Manager 管理一个 frpc 子进程：同目录二进制 + 生成的 toml + webServer 状态查询。
type Manager struct {
	BinPath  string
	ConfPath string
	WebAddr  string // 如 127.0.0.1:7400
	WebUser  string
	WebPass  string
	// visitor 模式下设置，用于状态查询（frp 的 /api/status 只返回 proxies）。
	VisitorName string // STCP visitor，如 stcp_xxx_visitor（保底中转）
	BindAddr    string // STCP 本地监听地址，如 127.0.0.1:6000
	XtcpVisitor string // XTCP visitor，如 xtcp_xxx_visitor（P2P 优先，可为空兼容 V1）
	XtcpBind    string // XTCP 本地监听地址，如 127.0.0.1:6001

	cmd      *exec.Cmd
	OnLog    func(line string)
	running  atomic.Bool
	loggedIn atomic.Bool
}

// FindBinary 按优先级找 frpc：
// 1. 本程序所在目录 2. 当前工作目录 3. PATH。
func FindBinary() (string, error) {
	names := []string{"frpc"}
	if runtime.GOOS == "windows" {
		names = []string{"frpc.exe"}
	}
	dirs := []string{}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	if cwd, err := os.Getwd(); err == nil {
		dirs = append(dirs, cwd)
	}
	for _, d := range dirs {
		for _, n := range names {
			p := filepath.Join(d, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("找不到 frpc 二进制，请把它放在本程序同目录下（%s）", names[0])
}

// Start 启动 frpc -c ConfPath。
func (m *Manager) Start() error {
	if m.running.Load() {
		return fmt.Errorf("frpc 已在运行")
	}
	bin := m.BinPath
	if bin == "" {
		var err error
		bin, err = FindBinary()
		if err != nil {
			return err
		}
		m.BinPath = bin
	}
	m.cmd = exec.Command(bin, "-c", m.ConfPath)
	stdout, _ := m.cmd.StdoutPipe()
	stderr, _ := m.cmd.StderrPipe()
	if err := m.cmd.Start(); err != nil {
		return err
	}
	m.running.Store(true)
	go m.pump(stdout)
	go m.pump(stderr)
	go func() {
		_ = m.cmd.Wait()
		m.running.Store(false)
		m.loggedIn.Store(false)
	}()
	return nil
}

func (m *Manager) pump(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		// 从 frpc 日志里提取登录态：GUI/CLI 的状态显示不只依赖 API。
		if strings.Contains(line, "login to server success") {
			m.loggedIn.Store(true)
		} else if strings.Contains(line, "login to the server failed") ||
			strings.Contains(line, "login to server failed") {
			m.loggedIn.Store(false)
		}
		if m.OnLog != nil {
			m.OnLog(line)
		}
	}
}

// Stop 终止 frpc。
func (m *Manager) Stop() {
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
	}
	m.running.Store(false)
	m.loggedIn.Store(false)
}

// Running 是否在运行。
func (m *Manager) Running() bool { return m.running.Load() }

// LoggedIn 是否已登录 frps（从 frpc 日志判定）。
func (m *Manager) LoggedIn() bool { return m.loggedIn.Load() }

// QueryStatus 调 frpc 自带的 webServer API，返回人类可读的状态摘要。
// 受控端（proxies）：GET /api/status 有结构化运行状态；
// 控制端（visitors）：frp 未提供 visitor 运行状态接口，改为校验
// /api/visitor/{name}/config + 本地监听端口是否可连接。
// 双协议时 STCP 与 XTCP 逐个校验并合并摘要；XTCP 打洞需要时间，
// 刚启动时“暂不可连接”属正常，调用方应随后用 ProbeTCP 复测。
// 失败时返回 err，调用方显示为"状态未知"，不影响隧道本身。
func (m *Manager) QueryStatus() (string, error) {
	if m.WebAddr == "" {
		return "", fmt.Errorf("未配置 webServer")
	}
	if m.VisitorName == "" && m.XtcpVisitor == "" {
		if body, err := m.get("/api/status"); err == nil {
			if s := strings.TrimSpace(body); s != "" && s != "{}" && s != "null" {
				return s, nil
			}
		}
		if m.LoggedIn() {
			return "已登录服务器，等待对端连接", nil
		}
		return "", fmt.Errorf("状态未知（%s）", m.loginText())
	}
	// 控制端：逐个校验 visitor 配置 + 本地端口。
	parts := []string{}
	if m.VisitorName != "" {
		if _, err := m.get("/api/visitor/" + m.VisitorName + "/config"); err != nil {
			return "", fmt.Errorf("visitor 未就绪: %v（%s）", err, m.loginText())
		}
		parts = append(parts, m.summarizeBind("STCP", m.VisitorName, m.BindAddr))
	}
	if m.XtcpVisitor != "" {
		if _, err := m.get("/api/visitor/" + m.XtcpVisitor + "/config"); err != nil {
			parts = append(parts, fmt.Sprintf("XTCP visitor %q 未就绪", m.XtcpVisitor))
		} else {
			parts = append(parts, m.summarizeBind("XTCP/P2P", m.XtcpVisitor, m.XtcpBind))
		}
	}
	return strings.Join(parts, "；") + "，" + m.loginText(), nil
}

// WaitLogin 等待 frpc 日志出现登录成功，超时返回 false。
func (m *Manager) WaitLogin(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if m.LoggedIn() {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return m.LoggedIn()
}

// ProbeTCP 实拨 addr（如 127.0.0.1:6001），通即 true。用于 XTCP 打洞结果判定。
func ProbeTCP(addr string, timeout time.Duration) bool {
	if addr == "" {
		return false
	}
	c, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// ProbeXtcp 实拨本 Manager 的 XTCP 监听端口。
func (m *Manager) ProbeXtcp(timeout time.Duration) bool {
	return ProbeTCP(m.XtcpBind, timeout)
}

// Recommend 按 XTCP 探测结果给出二选一建议：通则优先 P2P 端口，否则用 STCP 中转。
func (m *Manager) Recommend() string {
	if m.XtcpBind != "" && m.ProbeXtcp(2*time.Second) {
		return fmt.Sprintf("P2P 直连可用：优先使用 %s（XTCP 低延迟），%s 仅作备用", m.XtcpBind, m.BindAddr)
	}
	if m.BindAddr != "" {
		return fmt.Sprintf("P2P 未打通：请使用 %s（STCP 中转）", m.BindAddr)
	}
	return "P2P 未打通"
}

func (m *Manager) summarizeBind(tag, name, addr string) string {
	if ProbeTCP(addr, 2*time.Second) {
		return fmt.Sprintf("%s %q 运行中，本地 %s 可连接", tag, name, addr)
	}
	return fmt.Sprintf("%s %q 已配置但本地 %s 暂不可连接", tag, name, addr)
}

func (m *Manager) loginText() string {
	if m.LoggedIn() {
		return "已登录"
	}
	return "未登录"
}

// visitorSummary 检查本地监听端口连通性并组装摘要。
func (m *Manager) visitorSummary() string {
	ok := false
	if m.BindAddr != "" {
		c, err := net.DialTimeout("tcp", m.BindAddr, 2*time.Second)
		if err == nil {
			ok = true
			_ = c.Close()
		}
	}
	if ok {
		return fmt.Sprintf("visitor %q 运行中，本地 %s 可连接，%s", m.VisitorName, m.BindAddr, m.loginText())
	}
	return fmt.Sprintf("visitor %q 已配置但本地 %s 暂不可连接，%s", m.VisitorName, m.BindAddr, m.loginText())
}

// get 调 webServer 上某 API 路径，200 才算成功。
func (m *Manager) get(path string) (string, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	req, _ := http.NewRequest("GET", "http://"+m.WebAddr+path, nil)
	if m.WebUser != "" {
		req.SetBasicAuth(m.WebUser, m.WebPass)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("http %d", resp.StatusCode)
	}
	return string(body), nil
}
