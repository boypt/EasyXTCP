# xfrp 自动构建：win / linux 的 amd64 版本
APP      := xfrp
DIST     := dist
FRPC_LIN := bin/frp_0.72.0_linux_amd64/frpc
FRPC_WIN := bin/frp_0.72.0_windows_amd64/frpc.exe
LDFLAGS  := -s -w
RSRC_VER := v0.10.2

.PHONY: all linux windows test vet dist clean manifest

all: linux windows

linux:
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/$(APP)-linux-amd64 .

windows:
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS) -H=windowsgui" -o $(DIST)/$(APP)-windows-amd64.exe .

test:
	go test ./...

vet:
	go vet ./...

# 组装可直接分发的目录：程序 + 同平台 frpc 二进制 + server 配置模板 + 说明
dist: all
	mkdir -p $(DIST)/linux-amd64 $(DIST)/windows-amd64
	cp $(DIST)/$(APP)-linux-amd64 $(FRPC_LIN) server.toml.example README.md $(DIST)/linux-amd64/
	cp $(DIST)/$(APP)-windows-amd64.exe $(FRPC_WIN) server.toml.example README.md $(DIST)/windows-amd64/
	@echo "dist ready: $(DIST)/linux-amd64 $(DIST)/windows-amd64"

# 再生 Windows manifest 资源（改 xfrp.manifest 后跑一次；app_windows_amd64.syso 已入库，日常构建无需网络）
manifest:
	go run github.com/akavel/rsrc@$(RSRC_VER) -manifest xfrp.manifest -o app_windows_amd64.syso

clean:
	rm -rf $(DIST)
