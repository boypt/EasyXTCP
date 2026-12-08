package config

// 内置 frps 连接信息，实际从程序运行当前目录的 server.toml 读取（见 LoadServer）。
type ServerConf struct {
	Name       string `json:"name"`
	ServerAddr string `json:"serverAddr"`
	ServerPort int    `json:"serverPort"`
	Token      string `json:"token,omitempty"`
	TLSEnable  bool   `json:"tlsEnable"`
	// NatHoleStunServer 可选：XTCP 打洞用 STUN 服务器（host:port）。
	// 不配则用 frp 默认（stun.easyvoip.com:3478）；server.toml 里写
	// natHoleStunServer = "stun.xxx:3478" 即可透传进生成的 frpc.toml。
	NatHoleStunServer string `json:"natHoleStunServer,omitempty"`
	// Extra 透传行：server.toml 里 transport.* 等 dotted key，
	// 原样写入生成的 frpc.toml（如 transport.tls.enable / wireProtocol / serverName）。
	Extra []string `json:"-"`
}

// DefaultServers 占位默认值，发布前必须替换为真实 frps 信息。
var DefaultServers = []ServerConf{
	{
		Name:       "default",
		ServerAddr: "127.0.0.1",
		ServerPort: 7000,
		Token:      "",
		TLSEnable:  true,
	},
}
