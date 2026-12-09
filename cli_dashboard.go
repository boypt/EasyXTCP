//go:build !windows

package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/table"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"
	"xfrp/internal/frpc"
)

// maybeDashboard 在 TTY 且非 debug 时接管状态展示：Bubble Tea 仪表盘，
// 按目的地分行、多行原地刷新（q/Ctrl+C 退出）。
// 返回 true 表示已接管（调用方直接返回，defer 的 Stop 照常执行），false 走逐行模式。
func maybeDashboard(m *frpc.Manager, debug bool) bool {
	if debug || !term.IsTerminal(int(os.Stdout.Fd())) {
		return false
	}
	if _, err := tea.NewProgram(newDashModel(m)).Run(); err != nil {
		return false
	}
	return true
}

type dashTickMsg time.Time

// dashModel CLI 仪表盘：标题 + 目的地表格 + 建议行。
type dashModel struct {
	m      *frpc.Manager
	ctrl   bool // 控制端（多连接）vs 受控端（多 proxy）
	tbl    table.Model
	note   string
	noteOK bool
	err    string
}

var (
	dashTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	dashHint  = lipgloss.NewStyle().Faint(true)
	dashGood  = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	dashBad   = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
)

func newDashModel(m *frpc.Manager) dashModel {
	ctrl := len(m.Pairs) > 0
	var cols []table.Column
	if ctrl {
		cols = []table.Column{
			{Title: "目的地", Width: 22},
			{Title: "STCP 中转", Width: 32},
			{Title: "XTCP 直连", Width: 32},
		}
	} else {
		cols = []table.Column{
			{Title: "名称", Width: 24},
			{Title: "类型", Width: 8},
			{Title: "运行态", Width: 40},
		}
	}
	t := table.New(
		table.WithColumns(cols),
		table.WithFocused(false),
		table.WithHeight(4),
	)
	st := table.DefaultStyles()
	st.Selected = lipgloss.NewStyle()
	st.Header = st.Header.BorderStyle(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("240")).BorderBottom(true)
	t.SetStyles(st)
	d := dashModel{m: m, ctrl: ctrl, tbl: t}
	d.refresh()
	return d
}

func (d dashModel) Init() tea.Cmd {
	return tea.Tick(5*time.Second, func(t time.Time) tea.Msg { return dashTickMsg(t) })
}

func (d dashModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "q" || msg.String() == "ctrl+c" || msg.String() == "esc" {
			return d, tea.Quit
		}
	case dashTickMsg:
		d.refresh()
		return d, tea.Tick(5*time.Second, func(t time.Time) tea.Msg { return dashTickMsg(t) })
	}
	var cmd tea.Cmd
	d.tbl, cmd = d.tbl.Update(msg)
	return d, cmd
}

// dashCell 监听点状态格：● 可连接 / ○ 等待中 / × 未就绪。
func dashCell(ready, ok bool, addr string) string {
	if !ready {
		return "× 未就绪"
	}
	if ok {
		return "● " + addr
	}
	return "○ " + addr + " 等待中"
}

func (d *dashModel) refresh() {
	if d.ctrl {
		states := d.m.PairStates()
		rows := make([]table.Row, 0, len(states))
		for _, s := range states {
			xtcp := "—"
			if s.XtcpName != "" {
				xtcp = dashCell(s.XtcpReady, s.XtcpOK, s.XtcpBind)
			}
			rows = append(rows, table.Row{s.Name, dashCell(s.StcpReady, s.StcpOK, s.BindAddr), xtcp})
		}
		d.tbl.SetRows(rows)
		d.note = frpc.RecommendFor(states)
		d.noteOK = true
		for _, s := range states {
			if s.XtcpBind != "" && !s.XtcpOK {
				d.noteOK = false
				break
			}
		}
		d.err = ""
		return
	}
	states, err := d.m.ProxyStates()
	if err != nil {
		if d.m.LoggedIn() {
			d.note = "已登录服务器，等待对端连接"
		} else {
			d.note = "状态未知（未登录）"
		}
		d.noteOK = false
		d.err = err.Error()
		return
	}
	rows := make([]table.Row, 0, len(states))
	for _, p := range states {
		st := p.Status
		if st == "" {
			st = "未知"
		}
		if p.Err != "" {
			st += "（" + p.Err + "）"
		}
		rows = append(rows, table.Row{p.Name, p.Type, st})
	}
	d.tbl.SetRows(rows)
	login := "未登录"
	if d.m.LoggedIn() {
		login = "已登录"
	}
	d.note = fmt.Sprintf("共 %d 个代理，%s", len(states), login)
	d.noteOK = true
	d.err = ""
}

func (d dashModel) View() string {
	var b strings.Builder
	if d.ctrl {
		b.WriteString(dashTitle.Render("xfrp 控制端") + "\n")
	} else {
		b.WriteString(dashTitle.Render("xfrp 受控端") + "\n")
	}
	// 表高 = 内容区 + header（标题行 + 下边框共 2 行）：SetHeight 内部会减掉 header 高度。
	d.tbl.SetHeight(len(d.tbl.Rows()) + 2)
	b.WriteString(d.tbl.View() + "\n")
	if d.err != "" {
		b.WriteString(dashBad.Render("查询失败："+d.err) + "\n")
	}
	note := d.note
	if d.noteOK {
		note = dashGood.Render(note)
	} else {
		note = dashBad.Render(note)
	}
	b.WriteString(note + "\n")
	b.WriteString(dashHint.Render("每 5 秒刷新 · q 退出") + "\n")
	return b.String()
}
