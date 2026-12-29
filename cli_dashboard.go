//go:build !windows

package main

import (
	"os"
	"strings"
	"time"

	"easyxtcp/internal/i18n"

	"easyxtcp/internal/frpc"
	"github.com/charmbracelet/bubbles/table"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"
)

// maybeDashboard takes over status display on a TTY and when not in debug: a Bubble Tea dashboard,
// one row per target, multi-line refresh in place (q/Ctrl+C to quit).
// Returns true if it took over (the caller returns directly; the deferred Stop still runs); false means line-by-line mode.
func maybeDashboard(m *frpc.Manager, debug bool, logs *frpcLogTail, logLines int) bool {
	if debug || !term.IsTerminal(int(os.Stdout.Fd())) {
		return false
	}
	if _, err := tea.NewProgram(newDashModel(m, logs, logLines)).Run(); err != nil {
		return false
	}
	return true
}

type dashTickMsg time.Time
type dashLogTickMsg time.Time
type dashProbeResultMsg struct {
	result string
}

// dashModel is the CLI dashboard: title + target table + status + recent frpc logs.
type dashModel struct {
	m            *frpc.Manager
	ctrl         bool // client side (multiple connections) vs host side (multiple proxies)
	tbl          table.Model
	note         string
	noteOK       bool
	err          string
	logTail      *frpcLogTail
	logs         []string
	logLines     int
	width        int
	probeRunning bool
	probeResult  string
}

var (
	dashTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	dashHint  = lipgloss.NewStyle().Faint(true)
	dashGood  = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	dashBad   = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
)

func newDashModel(m *frpc.Manager, logs *frpcLogTail, logLines int) dashModel {
	ctrl := len(m.Pairs) > 0
	var cols []table.Column
	if ctrl {
		cols = []table.Column{
			{Title: i18n.T("Listen"), Width: 22},
			{Title: i18n.T("Target"), Width: 22},
			{Title: i18n.T("Proto"), Width: 8},
			{Title: i18n.T("Status"), Width: 32},
		}
	} else {
		cols = []table.Column{
			{Title: i18n.T("Target"), Width: 24},
			{Title: i18n.T("Type"), Width: 8},
			{Title: i18n.T("Status"), Width: 40},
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
	d := dashModel{
		m:            m,
		ctrl:         ctrl,
		tbl:          t,
		logTail:      logs,
		logLines:     logLines,
		width:        80,
		probeRunning: len(m.Pairs) > 0,
	}
	if logs != nil {
		d.logs = logs.snapshot()
	}
	d.refresh()
	return d
}

func (d dashModel) Init() tea.Cmd {
	cmds := []tea.Cmd{
		tea.Tick(5*time.Second, func(t time.Time) tea.Msg { return dashTickMsg(t) }),
	}
	if d.logLines > 0 {
		cmds = append(cmds, tea.Tick(200*time.Millisecond, func(t time.Time) tea.Msg { return dashLogTickMsg(t) }))
	}
	if d.probeRunning {
		cmds = append(cmds, func() tea.Msg {
			return dashProbeResultMsg{result: probeConfiguredTunnels(d.m)}
		})
	}
	return tea.Batch(cmds...)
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
	case dashLogTickMsg:
		if d.logTail != nil {
			d.logs = d.logTail.snapshot()
		}
		if d.logLines <= 0 {
			return d, nil
		}
		return d, tea.Tick(200*time.Millisecond, func(t time.Time) tea.Msg { return dashLogTickMsg(t) })
	case dashProbeResultMsg:
		d.probeRunning = false
		d.probeResult = msg.result
		return d, nil
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			d.width = msg.Width
		}
		return d, nil
	}
	var cmd tea.Cmd
	d.tbl, cmd = d.tbl.Update(msg)
	return d, cmd
}

// showName prefers the peer target display for a runtime proxy/visitor name,
// falling back to the name itself when the map has no entry (nil map safe).
func (d dashModel) showName(n string) string {
	if t, ok := d.m.TargetOf[n]; ok && t != "" {
		return t
	}
	return n
}

// stateCell is the STCP per-protocol status cell: configured / error / not ready.
// The listen address lives in its own column, so unlike the old dashCell this
// carries no address (config + log errors, no actual dialing).
func stateCell(ready bool, err string) string {
	if !ready {
		return i18n.T("\u00d7 Not ready")
	}
	if err != "" {
		return "\u00d7 " + err
	}
	return i18n.T("\u25cf Configured")
}

func (d *dashModel) refresh() {
	if d.ctrl {
		states := d.m.PairStates()
		rows := make([]table.Row, 0, 2*len(states))
		for _, s := range states {
			// One row per protocol slot the share code actually carries (single-protocol codes show one row);
			// target resolves via whichever name is present.
			showName := s.Name
			if showName == "" {
				showName = s.XtcpName
			}
			target := d.showName(showName)
			if s.Name != "" {
				rows = append(rows, table.Row{s.BindAddr, target, "STCP", stateCell(s.StcpReady, s.StcpErr)})
			}
			if s.XtcpName != "" {
				rows = append(rows, table.Row{s.XtcpBind, target, "XTCP", s.XtcpRowText()})
			}
		}
		d.tbl.SetRows(rows)
		login := i18n.T("Not logged in")
		if d.m.LoggedIn() {
			login = i18n.T("Logged in")
		}
		d.note = i18n.Tf("%d connection(s), %s", len(states), login)
		d.noteOK = true
		d.err = ""
		return
	}
	states, err := d.m.ProxyStates()
	if err != nil {
		if d.m.LoggedIn() {
			d.note = i18n.T("Logged in. Waiting for peer.")
		} else {
			d.note = i18n.T("Status unknown (not logged in)")
		}
		d.noteOK = false
		d.err = err.Error()
		return
	}
	rows := make([]table.Row, 0, len(states))
	for _, p := range states {
		st := p.Status
		if st == "" {
			st = i18n.T("unknown")
		}
		if p.Err != "" {
			st += "（" + p.Err + "）"
		}
		rows = append(rows, table.Row{d.showName(p.Name), p.Type, st})
	}
	d.tbl.SetRows(rows)
	login := i18n.T("Not logged in")
	if d.m.LoggedIn() {
		login = i18n.T("Logged in")
	}
	d.note = i18n.Tf("%d proxies, %s", len(states), login)
	d.noteOK = true
	d.err = ""
}

func (d dashModel) View() string {
	var b strings.Builder
	if d.ctrl {
		b.WriteString(dashTitle.Render(i18n.T("EasyXTCP Client")) + "\n")
	} else {
		b.WriteString(dashTitle.Render(i18n.T("EasyXTCP Host")) + "\n")
	}
	// Table height = content area + header (title row + bottom border, 2 lines total): SetHeight subtracts the header height internally.
	d.tbl.SetHeight(len(d.tbl.Rows()) + 2)
	b.WriteString(d.tbl.View() + "\n")
	if d.err != "" {
		b.WriteString(dashBad.Render(i18n.T("Query failed: ")+d.err) + "\n")
	}
	note := d.note
	if d.noteOK {
		note = dashGood.Render(note)
	} else {
		note = dashBad.Render(note)
	}
	b.WriteString(note + "\n")
	if d.probeRunning {
		b.WriteString(i18n.T("[Probe] ") + i18n.T("Probing configured tunnel(s)…") + "\n")
	} else if d.probeResult != "" {
		b.WriteString(i18n.T("[Probe] ") + d.probeResult + "\n")
	}
	const prefix = "[frpc] "
	logWidth := d.width
	if logWidth < 1 {
		logWidth = 80
	}
	// Reserve exactly three terminal rows for the live frpc log tail.
	for i := 0; i < d.logLines; i++ {
		if i >= len(d.logs) {
			b.WriteString("\n")
			continue
		}
		line := sanitizeDashboardLog(d.logs[i])
		b.WriteString(clipDashboardLog(prefix+line, logWidth) + "\n")
	}
	b.WriteString(dashHint.Render(i18n.T("Refreshes every 5s · q to quit")) + "\n")
	return b.String()
}

func sanitizeDashboardLog(line string) string {
	line = frpc.StripANSI(line)
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f:
			return -1
		default:
			return r
		}
	}, line)
}

func clipDashboardLog(line string, width int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(line)
	if len(runes) <= width {
		return line
	}
	if width == 1 {
		return "…"
	}
	return string(runes[:width-1]) + "…"
}
