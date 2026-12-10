package frpc

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"xfrp/internal/i18n"
)

// VisitorPair 控制端一个连接：STCP visitor（保底中转）+ 可选 XTCP visitor（P2P 优先）。
// XtcpName/XtcpBind 为空表示 V1 分享码（纯 STCP）。
type VisitorPair struct {
	Name     string // STCP visitor，如 stcp_xxx_visitor
	BindAddr string // STCP 本地监听地址，如 127.0.0.1:6000
	XtcpName string // XTCP visitor，如 xtcp_xxx_visitor
	XtcpBind string // XTCP 本地监听地址，如 127.0.0.1:6001
}

// Manager 管理一个 frpc 子进程：同目录二进制 + 生成的 toml + webServer 状态查询。
type Manager struct {
	BinPath  string
	ConfPath string
	WebAddr  string // 如 127.0.0.1:7400
	WebUser  string
	WebPass  string
	// visitor 模式下设置（控制端，可多连接），用于状态查询
	//（frp 的 /api/status 只返回 proxies）。
	Pairs []VisitorPair

	cmd   *exec.Cmd
	OnLog func(line string)
	// ShowAPILog 是否透出 webServer 自轮询的访问日志（http request/response [/api/...]）。
	// 默认 false：这些行全是我们每 5 秒的状态轮询制造的，刷屏且无信息量；
	// CLI --debug 置 true 以便排障。
	ShowAPILog bool
	running    atomic.Bool
	loggedIn   atomic.Bool
	// visitorErr frpc 日志里抓到的针对某 visitor 的报错（key 为 visitor 名），
	// 表格展示用；pump 写、各查询读，3 分钟过期。
	visitorErrMu sync.Mutex
	visitorErr   map[string]visitorErrEntry
}

// visitorErrEntry 一条 visitor 报错及抓到时间。
type visitorErrEntry struct {
	msg string
	at  time.Time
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
	return "", fmt.Errorf(i18n.T("找不到 frpc 二进制，请把它放在本程序同目录下（%s）", "frpc binary not found. Put it next to this program (%s)"), names[0])
}

// Start 启动 frpc -c ConfPath。
func (m *Manager) Start() error {
	if m.running.Load() {
		return errors.New(i18n.T("frpc 已在运行", "frpc is already running"))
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
	hideWindow(m.cmd) // Windows 下不弹 frpc 控制台窗口
	stdout, _ := m.cmd.StdoutPipe()
	stderr, _ := m.cmd.StderrPipe()
	if err := m.cmd.Start(); err != nil {
		return err
	}
	m.running.Store(true)
	m.clearVisitorErr() // 新进程，旧报错作废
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
		m.recordVisitorErr(line)
		if !m.ShowAPILog && isSelfPollNoise(line) {
			continue
		}
		if m.OnLog != nil {
			m.OnLog(line)
		}
	}
}

// visitorErrNameRe 匹配日志里的 [xxx_visitor] 名。
var visitorErrNameRe = regexp.MustCompile(`\[([A-Za-z0-9_.\-]+_visitor)\]`)

// visitorErrKeywords 报错关键词（小写匹配）：命中才记为隧道报错，
// 普通信息行（含 start visitor success）不受影响。
var visitorErrKeywords = []string{"doesn't exist", "not exist", "timeout", "error", "failed", "failure", "refused"}

// recordVisitorErr 从 frpc 日志里提取针对某 visitor 的报错（供表格展示隧道异常）。
// 调用方 pump 线程；成功类行不含关键词，自然跳过。
func (m *Manager) recordVisitorErr(line string) {
	name := visitorErrNameRe.FindStringSubmatch(line)
	if len(name) < 2 {
		return
	}
	low := strings.ToLower(line)
	for _, kw := range visitorErrKeywords {
		if strings.Contains(low, kw) {
			m.visitorErrMu.Lock()
			if m.visitorErr == nil {
				m.visitorErr = map[string]visitorErrEntry{}
			}
			// 顺手清过期条目，map 不膨胀。
			for k, e := range m.visitorErr {
				if time.Since(e.at) > visitorErrTTL {
					delete(m.visitorErr, k)
				}
			}
			m.visitorErr[name[1]] = visitorErrEntry{msg: line, at: time.Now()}
			m.visitorErrMu.Unlock()
			return
		}
	}
}

// visitorErrFor 取某 visitor 未过期的报错原文，没有返回 ""。
func (m *Manager) visitorErrFor(name string) (string, bool) {
	m.visitorErrMu.Lock()
	defer m.visitorErrMu.Unlock()
	e, ok := m.visitorErr[name]
	if !ok || time.Since(e.at) > visitorErrTTL {
		return "", false
	}
	return e.msg, true
}

// clearVisitorErr 清空报错记录：启停/热加载成功后旧错已无意义，新错会重刷。
func (m *Manager) clearVisitorErr() {
	m.visitorErrMu.Lock()
	m.visitorErr = nil
	m.visitorErrMu.Unlock()
}

// shortVisitorErr 报错原文映射为表格短标签。
func shortVisitorErr(raw string) string {
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "doesn't exist") || strings.Contains(low, "not exist"):
		return i18n.T("对端不存在", "Peer missing")
	case strings.Contains(low, "auth") || strings.Contains(low, "secret") || strings.Contains(low, "unauthorized"):
		return i18n.T("鉴权失败", "Auth failed")
	case strings.Contains(low, "timeout"):
		return i18n.T("连接超时", "Timeout")
	default:
		return i18n.T("隧道异常", "Tunnel error")
	}
}

// isSelfPollNoise 是否我们自己状态轮询制造的 webServer 访问日志。
// frpc 的 http 中间件对每次 API 访问打两行（http request/response [/api/...]），
// 而我们每 5 秒轮询 /api/status 及各 visitor config，日志窗会被 200 行淹没。
// webServer 只对本机开放且只有我们在调，[/api/] 行全是自产噪音；
// 其它行（含 [W] 错误）一律保留。
func isSelfPollNoise(line string) bool {
	return strings.Contains(line, "http request: [/api/") ||
		strings.Contains(line, "http response [/api/")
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
// 控制端（visitors）：frp 未提供 visitor 运行状态接口，只校验
// /api/visitor/{name}/config 是否存在（只摆 API 事实，不做死活判断）。
// XTCP 打洞探测走后台 Recommend，结果只进状态栏文字。
// 失败时返回 err，调用方显示为"状态未知"，不影响隧道本身。
func (m *Manager) QueryStatus() (string, error) {
	if m.WebAddr == "" {
		return "", errors.New(i18n.T("未配置 webServer", "webServer not configured"))
	}
	if len(m.Pairs) == 0 {
		if body, err := m.get("/api/status"); err == nil {
			if s := strings.TrimSpace(body); s != "" && s != "{}" && s != "null" {
				return s, nil
			}
		}
		if m.LoggedIn() {
			return i18n.T("已登录服务器，等待对端连接", "Logged in. Waiting for peer."), nil
		}
		return "", fmt.Errorf(i18n.T("状态未知（%s）", "Unknown status (%s)"), m.loginText())
	}
	// 控制端：每个连接只校验 visitor 配置是否存在（只摆 API 事实，不做死活判断），
	// 另附 frpc 日志里的隧道报错（3 分钟有效）。
	states := m.PairStates()
	parts := []string{}
	for _, st := range states {
		if !st.StcpReady {
			return "", fmt.Errorf(i18n.T("visitor %q 未就绪（%s）", "visitor %q not ready (%s)"), st.Name, m.loginText())
		}
		s := fmt.Sprintf(i18n.T("STCP %q 已配置，本地 %s", "STCP %q configured, local %s"), st.Name, st.BindAddr)
		if st.StcpErr != "" {
			s += "（" + st.StcpErr + "）"
		}
		parts = append(parts, s)
		if st.XtcpName != "" {
			if !st.XtcpReady {
				parts = append(parts, fmt.Sprintf(i18n.T("XTCP visitor %q 未就绪", "XTCP visitor %q not ready"), st.XtcpName))
			} else {
				x := fmt.Sprintf(i18n.T("XTCP/P2P %q 已配置，本地 %s", "XTCP/P2P %q configured, local %s"), st.XtcpName, st.XtcpBind)
				if st.XtcpErr != "" {
					x += "（" + st.XtcpErr + "）"
				}
				parts = append(parts, x)
			}
		}
	}
	return strings.Join(parts, i18n.T("；", "; ")) + i18n.T("，", ", ") + m.loginText(), nil
}

// PairState 控制端单个连接的实时状态（供 CLI 仪表盘分行展示）。
// 表格展示只用 Ready（API：visitor 配置是否存在）+ Err（frpc 日志报错，3 分钟有效）；
// StcpOK/XtcpOK 仅后台 Recommend 探测填充，给状态栏建议文本用，展示层禁用。
type PairState struct {
	Name      string
	BindAddr  string
	StcpReady bool   // visitor 配置存在
	StcpOK    bool   // 后台实拨可用（展示层禁用）
	StcpErr   string // frpc 日志里的隧道报错（短标签，"" 表示无）
	XtcpName  string
	XtcpBind  string
	XtcpReady bool
	XtcpOK    bool // 后台实拨可用（展示层禁用）
	XtcpErr   string
}

// visitorErrTTL 日志报错展示有效期：隧道坏了有人连就会反复刷错，
// 无人连时过期回落为“已配置”（不断言没见过的死活）。
const visitorErrTTL = 3 * time.Minute

// PairStates 逐个连接校验 visitor 配置是否存在，并附上 frpc 日志里的隧道报错。
// 只读 API + 内存标记，不实拨（表格刷新零等待）。
func (m *Manager) PairStates() []PairState {
	out := make([]PairState, len(m.Pairs))
	for i, p := range m.Pairs {
		out[i] = PairState{Name: p.Name, BindAddr: p.BindAddr, XtcpName: p.XtcpName, XtcpBind: p.XtcpBind}
		if _, err := m.get("/api/visitor/" + p.Name + "/config"); err == nil {
			out[i].StcpReady = true
		}
		if msg, ok := m.visitorErrFor(p.Name); ok {
			out[i].StcpErr = shortVisitorErr(msg)
		}
		if p.XtcpName != "" {
			if _, err := m.get("/api/visitor/" + p.XtcpName + "/config"); err == nil {
				out[i].XtcpReady = true
			}
			if msg, ok := m.visitorErrFor(p.XtcpName); ok {
				out[i].XtcpErr = shortVisitorErr(msg)
			}
		}
	}
	return out
}

// StcpRowText 单个连接 STCP 行的状态格：配置 + 日志报错，不做死活探测。
func (s PairState) StcpRowText() string {
	if !s.StcpReady {
		return i18n.T("× 未就绪", "× Not ready")
	}
	if s.StcpErr != "" {
		return "× " + s.StcpErr
	}
	return i18n.T("● 已配置", "● Configured")
}

// XtcpRowText 单个连接 XTCP 行的状态格：配置 + 日志报错，不做死活探测。
// 打洞探测走后台，结果只进状态栏文字。
func (s PairState) XtcpRowText() string {
	if !s.XtcpReady {
		return i18n.T("× 未就绪", "× Not ready")
	}
	if s.XtcpErr != "" {
		return "× " + s.XtcpErr
	}
	return i18n.T("● 已配置", "● Configured")
}

// RowText 单个代理的状态格（受控端表格用）。
func (p ProxyState) RowText() string {
	if p.Status == "running" {
		return i18n.T("● 运行中", "● Running")
	}
	if p.Err != "" {
		return "× " + p.Err
	}
	if p.Status != "" {
		return "○ " + p.Status
	}
	return i18n.T("○ 等待中", "○ Waiting")
}

// ProxyState 受控端单个 proxy 的运行态（/api/status 条目）。
type ProxyState struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Err    string `json:"err"`
}

// ProxyStates 解析 /api/status 为结构化列表（供 CLI 仪表盘分行展示）。
func (m *Manager) ProxyStates() ([]ProxyState, error) {
	body, err := m.get("/api/status")
	if err != nil {
		return nil, err
	}
	var mm map[string][]ProxyState
	if err := json.Unmarshal([]byte(strings.TrimSpace(body)), &mm); err != nil {
		return nil, err
	}
	var out []ProxyState
	for typ, list := range mm {
		for _, p := range list {
			if p.Name == "" {
				p.Name = typ
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// RecommendFor 按已探测的各连接状态给出二选一建议（纯展示，不再实拨）。
func RecommendFor(states []PairState) string {
	if len(states) == 0 {
		return i18n.T("未运行", "Not running")
	}
	lines := make([]string, 0, len(states))
	for _, s := range states {
		if s.XtcpBind != "" && s.XtcpOK {
			lines = append(lines, fmt.Sprintf(i18n.T("%s：P2P %s 优先", "%s: P2P via %s first"), s.Name, s.XtcpBind))
		} else if s.BindAddr != "" {
			lines = append(lines, fmt.Sprintf(i18n.T("%s：中转 %s", "%s: relay via %s"), s.Name, s.BindAddr))
		}
	}
	return strings.Join(lines, i18n.T("；", "; "))
}

// WaitReady 等待 frpc 自带的 webServer 可达（管理接口 200 即算就绪，
// 与登录态无关），避免冷启动时状态查询刷出连接错误。超时返回 false。
func (m *Manager) WaitReady(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := m.get("/api/status"); err == nil {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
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

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

// StripANSI 去掉 frpc 日志里的 ANSI 颜色/控制序列（GUI 纯文本展示用）。
func StripANSI(s string) string {
	return ansiRe.ReplaceAllString(s, "")
}

// ProbeResult 隧道实拨结论：光 Dial 通不算数（frpc 本地监听一起就接得上），
// 必须接通后保持才算隧道可用。
type ProbeResult int

const (
	ProbeUnready ProbeResult = iota // 监听都没起（未配置/未登录/进程挂）
	ProbeDead                       // 接通后秒关：隧道不通（对端不存在/密钥错/对端离线）
	ProbeAlive                      // 接通并保持：隧道可用
)

// ProbeTunnel 实拨 addr（如 127.0.0.1:6001）：先 Dial，通了再读——
// 秒关（EOF/重置）判隧道不通，一直保持（有数据或读超时）判可用。
func ProbeTunnel(addr string, timeout time.Duration) ProbeResult {
	if addr == "" {
		return ProbeUnready
	}
	c, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return ProbeUnready
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	var one [1]byte
	n, err := c.Read(one[:])
	if n > 0 || isTimeout(err) {
		return ProbeAlive
	}
	return ProbeDead
}

func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	if ne, ok := err.(net.Error); ok {
		return ne.Timeout()
	}
	return false
}

// ProbeTCP 实拨 addr，隧道可用才 true。Alive 语义的布尔包装，供打洞循环等调用方。
func ProbeTCP(addr string, timeout time.Duration) bool {
	return ProbeTunnel(addr, timeout) == ProbeAlive
}

// ProbePairXtcp 实拨第 i 个连接的 XTCP 监听端口（无 XTCP 时返回 false）。
func (m *Manager) ProbePairXtcp(i int, timeout time.Duration) bool {
	if i < 0 || i >= len(m.Pairs) {
		return false
	}
	return ProbeTCP(m.Pairs[i].XtcpBind, timeout)
}

// probeTimeout 单次隧道实拨的拨号+读取时限。死隧道秒关（实测约 10ms），
// 活隧道会等满此时限；后台探测并发跑，单次建议最多阻塞这么久。
const probeTimeout = 500 * time.Millisecond

// Recommend 后台调用：逐个实拨 XTCP 并发探测，给出二选一建议文本。
// 结果只进状态栏文字，不进表格。STCP 同步实拨只做锚定：
// STCP 速关说明服务端无此代理，XTCP 接通保持只是打洞等待的假象，一并判不通。
func (m *Manager) Recommend() string {
	states := m.PairStates()
	stcpDead := make([]bool, len(states))
	var wg sync.WaitGroup
	for i := range states {
		if states[i].StcpReady {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				switch ProbeTunnel(states[i].BindAddr, probeTimeout) {
				case ProbeAlive:
					states[i].StcpOK = true
				case ProbeDead:
					stcpDead[i] = true
				}
			}(i)
		}
		if states[i].XtcpReady {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if ProbeTunnel(states[i].XtcpBind, probeTimeout) == ProbeAlive {
					states[i].XtcpOK = true
				}
			}(i)
		}
	}
	wg.Wait()
	for i := range states {
		if stcpDead[i] {
			states[i].StcpOK = false
			states[i].XtcpOK = false
		}
	}
	return RecommendFor(states)
}

func (m *Manager) loginText() string {
	if m.LoggedIn() {
		return i18n.T("已登录", "Logged in")
	}
	return i18n.T("未登录", "Not logged in")
}

// Reload 热加载：让运行中的 frpc 重读 ConfPath（GET /api/reload）。
// 增删代理/访客不重启进程、不重登录；配置非法时 frpc 报 400 且原配置继续跑。
func (m *Manager) Reload() error {
	if m.WebAddr == "" {
		return errors.New(i18n.T("未配置 webServer", "webServer not configured"))
	}
	client := &http.Client{Timeout: 5 * time.Second}
	req, _ := http.NewRequest("GET", "http://"+m.WebAddr+"/api/reload", nil)
	if m.WebUser != "" {
		req.SetBasicAuth(m.WebUser, m.WebPass)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		if msg := strings.TrimSpace(string(body)); msg != "" {
			return errors.New(msg)
		}
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	m.clearVisitorErr() // 配置已应用，旧报错作废，新错会重刷
	return nil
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
