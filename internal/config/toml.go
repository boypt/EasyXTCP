package config

import (
	"fmt"
	"os"
	"strings"
)

// WebUI configures a local webServer for every generated frpc.toml, used by the GUI to poll status.
type WebUI struct {
	Port     int
	User     string
	Password string
}

// writeCommon writes the shared top section of the frpc config: server + auth + frp user + transport passthrough + webServer.
// user is the frp user (same value on host and visitor): frps tells groups apart by the `user.proxy`
// prefix, and same-user visits work by default (no allowUsers/serverUser needed).
func writeCommon(b *strings.Builder, s ServerConf, w WebUI, user string) {
	b.WriteString(fmt.Sprintf("serverAddr = %s\nserverPort = %d\n", tomlQuote(s.ServerAddr), s.ServerPort))
	// The long-running process copes with server disconnects/restarts: a login failure only retries, never exits (closing the GUI window / CLI Ctrl+C still kills the process as usual).
	b.WriteString("loginFailExit = false\n")
	if user != "" {
		b.WriteString(fmt.Sprintf("user = %s\n", tomlQuote(user)))
	}
	// Disable frpc log color codes: the Windows GUI log window is a plain-text Edit, so ANSI escape sequences shown directly would be garbled.
	b.WriteString("log.disablePrintColor = true\n")
	if s.Token != "" {
		b.WriteString(fmt.Sprintf("auth.token = %s\n", tomlQuote(s.Token)))
	}
	tlsSet := false
	for _, line := range s.Extra {
		b.WriteString(line + "\n")
		if strings.HasPrefix(line, "transport.tls.enable =") {
			tlsSet = true
		}
	}
	if !tlsSet {
		b.WriteString(fmt.Sprintf("transport.tls.enable = %v\n", s.TLSEnable))
	}
	if s.NatHoleStunServer != "" {
		b.WriteString(fmt.Sprintf("natHoleStunServer = %s\n", tomlQuote(s.NatHoleStunServer)))
	}
	b.WriteString("\n[webServer]\n")
	b.WriteString(fmt.Sprintf("addr = %s\nport = %d\nuser = %s\npassword = %s\n",
		tomlQuote("127.0.0.1"), w.Port, tomlQuote(w.User), tomlQuote(w.Password)))
}

// ShareDest is one target on the controlled side: one STCP+XTCP pair sharing the code-wide secret key and a local target.
type ShareDest struct {
	StcpName  string
	XtcpName  string // may be empty: only create STCP when NAT is not suitable for hole punching
	SecretKey string // code-wide shared key (same value for every dest in one share code)
	LocalIP   string
	LocalPort int
}

// FrpcTomlShareMulti generates the multi-target config for the controlled side: one STCP+XTCP pair per target, sharing one frpc process.
// user is the frp user (ShareInfo.User), identical on the visitor side.
// allowUsers ["*"] lets visitors from any frp user in with the right secretKey (the key stays the real credential;
// the user prefix was never unspoofable, so this loses no real security), which is what makes
// simultaneous host + cross-user client in one process possible.
func FrpcTomlShareMulti(s ServerConf, user string, dests []ShareDest, w WebUI) string {
	var b strings.Builder
	writeCommon(&b, s, w, user)
	writeProxySection(&b, dests)
	return b.String()
}

// writeProxySection appends one STCP+XTCP pair per target.
func writeProxySection(b *strings.Builder, dests []ShareDest) {
	for _, d := range dests {
		b.WriteString("\n[[proxies]]\n")
		b.WriteString(fmt.Sprintf("name = %s\ntype = %s\nsecretKey = %s\nallowUsers = [\"*\"]\nlocalIP = %s\nlocalPort = %d\n",
			tomlQuote(d.StcpName), tomlQuote("stcp"), tomlQuote(d.SecretKey), tomlQuote(d.LocalIP), d.LocalPort))
		if d.XtcpName != "" {
			b.WriteString("\n[[proxies]]\n")
			b.WriteString(fmt.Sprintf("name = %s\ntype = %s\nsecretKey = %s\nallowUsers = [\"*\"]\nlocalIP = %s\nlocalPort = %d\n",
				tomlQuote(d.XtcpName), tomlQuote("xtcp"), tomlQuote(d.SecretKey), tomlQuote(d.LocalIP), d.LocalPort))
		}
	}
}

// VisitEntry is one connection on the controlling side: STCP visitor (guaranteed relay) + XTCP visitor (P2P preferred).
type VisitEntry struct {
	StcpVisitor string
	XtcpVisitor string
	StcpServer  string
	XtcpServer  string
	ServerUser  string // frp user that owns the proxy (ShareInfo.User of the code); always written explicitly
	SecretKey   string // code-wide shared key (same value for every entry from one share code)
	BindAddr    string
	StcpPort    int
	XtcpAddr    string
	XtcpPort    int
}

// FrpcTomlVisitMulti generates the multi-connection config for the controlling side: one visitor pair per share code, sharing one frpc process.
// user is the top-level frp user of this process; each visitor carries its own explicit serverUser,
// so codes from different users can share one process (given allowUsers on the host side).
func FrpcTomlVisitMulti(s ServerConf, user string, entries []VisitEntry, w WebUI) string {
	var b strings.Builder
	writeCommon(&b, s, w, user)
	writeVisitorSection(&b, entries)
	return b.String()
}

// writeVisitorSection appends one STCP (+ optional XTCP) visitor per entry.
func writeVisitorSection(b *strings.Builder, entries []VisitEntry) {
	for _, e := range entries {
		b.WriteString("\n[[visitors]]\n")
		b.WriteString(fmt.Sprintf("name = %s\ntype = %s\nserverName = %s\nserverUser = %s\nsecretKey = %s\nbindAddr = %s\nbindPort = %d\n",
			tomlQuote(e.StcpVisitor), tomlQuote("stcp"), tomlQuote(e.StcpServer), tomlQuote(e.ServerUser), tomlQuote(e.SecretKey), tomlQuote(e.BindAddr), e.StcpPort))
		if e.XtcpVisitor != "" && e.XtcpServer != "" && e.XtcpPort != 0 {
			addr := e.XtcpAddr
			if addr == "" {
				addr = e.BindAddr
			}
			b.WriteString("\n[[visitors]]\n")
			b.WriteString(fmt.Sprintf("name = %s\ntype = %s\nserverName = %s\nserverUser = %s\nsecretKey = %s\nbindAddr = %s\nbindPort = %d\n",
				tomlQuote(e.XtcpVisitor), tomlQuote("xtcp"), tomlQuote(e.XtcpServer), tomlQuote(e.ServerUser), tomlQuote(e.SecretKey), tomlQuote(addr), e.XtcpPort))
		}
	}
}

// FrpcToml generates one merged config for a single frpc process running both sides at once:
// host proxies plus client visitors, one top-level user, one webServer.
func FrpcToml(s ServerConf, user string, dests []ShareDest, entries []VisitEntry, w WebUI) string {
	var b strings.Builder
	writeCommon(&b, s, w, user)
	writeProxySection(&b, dests)
	writeVisitorSection(&b, entries)
	return b.String()
}

// WriteFile writes frpc.toml to the working directory.
func WriteFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0600)
}
