package config

// Built-in frps connection info; it is actually read from server.toml in the program's current working directory (see LoadServer).
type ServerConf struct {
	Name       string `json:"name"`
	ServerAddr string `json:"serverAddr"`
	ServerPort int    `json:"serverPort"`
	Token      string `json:"token,omitempty"`
	TLSEnable  bool   `json:"tlsEnable"`
	// NatHoleStunServer optional: STUN server used for XTCP hole punching (host:port).
	// When unset, frp's default is used (stun.easyvoip.com:3478); writing
	// natHoleStunServer = "stun.xxx:3478" in server.toml is enough to pass it through into the generated frpc.toml.
	NatHoleStunServer string `json:"natHoleStunServer,omitempty"`
	// Extra passthrough lines: dotted keys such as transport.* in server.toml,
	// re-encoded as canonical "key = value" lines and written into the
	// generated frpc.toml (e.g. transport.tls.enable / wireProtocol / serverName).
	Extra []string `json:"-"`
}

// DefaultServers placeholder defaults; must be replaced with real frps info before release.
var DefaultServers = []ServerConf{
	{
		Name:       "default",
		ServerAddr: "127.0.0.1",
		ServerPort: 7000,
		Token:      "",
		TLSEnable:  true,
	},
}
