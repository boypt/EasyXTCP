# xfrp 自动构建：
# 默认只出 win7 64 位版本（/opt/go-win7，来自 XTLS/go-win7；frpc 的 win7 构建在另外仓库进行）；
# 曾试 i686(386)，但 windigo 上游 32 位传参 bug 太多（POINT 打包截断，已另提 PR #61），改回 amd64。
# 普通版本（linux / windows amd64）目标保留，按需手动构建。
APP      := xfrp
DIST     := dist
# 纯 Go 编译（CGO_ENABLED=0）：net/os(user) 不再链 glibc，
# 打出的 linux 二进制为静态链接，发行版之间通用；windows 本来就是纯静态，不受影响。
export CGO_ENABLED := 0
FRPC_LIN := bin/frp_0.72.0_linux_amd64/frpc
FRPC_WIN := bin/frp_0.72.0_windows_amd64/frpc.exe
# win7 分发的 frpc 由另一仓库编出；FRPC_WIN7 指向它则一并装入，否则只装 xfrp
FRPC_WIN7 ?=
GOWIN7   := /opt/go-win7/bin/go
LDFLAGS  := -s -w
RSRC_VER := v0.10.2

.PHONY: all linux windows windows-win7 test vet dist dist-win7 clean manifest

all: linux windows-win7

linux:
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/$(APP)-linux-amd64 .

windows:
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS) -H=windowsgui" -o $(DIST)/$(APP)-windows-amd64.exe .

# win7 用 go-win7 工具链编 amd64（与 Win7 64 位对应；i686 已弃，见上）
windows-win7:
	GOOS=windows GOARCH=amd64 $(GOWIN7) build -trimpath -ldflags "$(LDFLAGS) -H=windowsgui" -o $(DIST)/$(APP)-windows-amd64-win7.exe .

test:
	go test ./...

vet:
	go vet ./...

# 普通版本分发（程序 + 同平台 frpc 二进制 + server 配置模板 + 说明）
dist: linux windows
	mkdir -p $(DIST)/linux-amd64 $(DIST)/windows-amd64
	cp $(DIST)/$(APP)-linux-amd64 $(FRPC_LIN) server.toml.example README.md $(DIST)/linux-amd64/
	cp $(DIST)/$(APP)-windows-amd64.exe $(FRPC_WIN) server.toml.example README.md $(DIST)/windows-amd64/
	@echo "dist ready: $(DIST)/linux-amd64 $(DIST)/windows-amd64"

# win7 分发：xfrp(amd64) + 模板 + 说明；win7 版 frpc 在另一仓库构建，拷同目录即可
dist-win7: windows-win7
	mkdir -p $(DIST)/windows-amd64-win7
	cp $(DIST)/$(APP)-windows-amd64-win7.exe server.toml.example README.md $(DIST)/windows-amd64-win7/
ifneq ($(FRPC_WIN7),)
	cp $(FRPC_WIN7) $(DIST)/windows-amd64-win7/
endif
	@echo "dist ready: $(DIST)/windows-amd64-win7 (put win7 frpc.exe next to xfrp)"

# 再生 Windows manifest 资源（改 xfrp.manifest 后跑一次；app_windows_amd64.syso 已入库，日常构建无需网络）
# win7-amd64 构建同样吃这个 syso（GOARCH 后缀匹配），无需单独生成
manifest:
	go run github.com/akavel/rsrc@$(RSRC_VER) -manifest xfrp.manifest -o app_windows_amd64.syso

clean:
	rm -rf $(DIST)
