# easyxtcp build:
# Default ships the win7 64-bit build (/opt/go-win7, from XTLS/go-win7; the win7 frpc
# is built in a separate repo). i686(386) was tried, but windigo upstream has too many
# 32-bit calling bugs (POINT packing truncation, upstream PR #61 filed), so back to amd64.
# Plain (linux / windows amd64) targets are kept for manual builds.
APP      := easyxtcp
# Default version comes from version.go (single source of truth); the release
# workflow overrides it with the tag: make dist VERSION=<tag version>
VERSION  ?= $(shell awk -F'"' '/^var version/{print $$2}' version.go)
DIST     := dist
# Pure Go (CGO_ENABLED=0): net/os(user) no longer links glibc,
# so the linux binary is statically linked and portable across distros; windows is static anyway.
export CGO_ENABLED := 0
FRPC_LIN := bin/frp_0.72.0_linux_amd64/frpc
FRPC_WIN := bin/frp_v0.72.0_windows_amd64_win7/frpc.exe
# The win7 frpc comes from another repo; point FRPC_WIN7 at it to bundle, otherwise ship easyxtcp only
FRPC_WIN7 ?=
GOWIN7   := /opt/go-win7/bin/go
LDFLAGS  := -s -w -X main.version=$(VERSION)
RSRC_VER := v0.10.2

.PHONY: all linux windows windows-win7 test vet dist dist-win7 clean manifest

all: linux windows-win7

linux:
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/$(APP)-linux-amd64 .

windows:
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS) -H=windowsgui" -o $(DIST)/$(APP)-windows-amd64.exe .

# win7 uses the go-win7 toolchain for amd64 (matches 64-bit Win7; i686 dropped, see above)
windows-win7:
	GOOS=windows GOARCH=amd64 $(GOWIN7) build -trimpath -ldflags "$(LDFLAGS) -H=windowsgui" -o $(DIST)/$(APP)-windows-amd64-win7.exe .

test:
	go test ./...

vet:
	go vet ./...

# Release (Linux amd64 + Win7-compatible Windows amd64, with matching frpc + server template + docs)
dist: linux windows-win7
	@set -eu; \
	mkdir -p "$(DIST)"; \
	stage=$$(mktemp -d "$(DIST)/.dist.XXXXXX"); \
	trap 'rm -rf "$$stage"' EXIT; \
	mkdir -p "$$stage/linux-amd64" "$$stage/windows-amd64"; \
	cp "$(DIST)/$(APP)-linux-amd64" "$(FRPC_LIN)" server.toml.example README.md README.zh-CN.md LICENSE "$$stage/linux-amd64/"; \
	cp "$(DIST)/$(APP)-windows-amd64-win7.exe" "$(FRPC_WIN)" server.toml.example README.md README.zh-CN.md LICENSE "$$stage/windows-amd64/"; \
	rm -f "$(DIST)/$(APP)-v$(VERSION)-linux-amd64.zip" "$(DIST)/$(APP)-v$(VERSION)-windows-amd64.zip"; \
	(cd "$$stage/linux-amd64" && zip -qr "$(CURDIR)/$(DIST)/$(APP)-v$(VERSION)-linux-amd64.zip" .) && (cd "$$stage/windows-amd64" && zip -qr "$(CURDIR)/$(DIST)/$(APP)-v$(VERSION)-windows-amd64.zip" .); \
	echo "dist ready: $(DIST)/$(APP)-v$(VERSION)-linux-amd64.zip $(DIST)/$(APP)-v$(VERSION)-windows-amd64.zip"

# win7 release: easyxtcp(amd64) + template + docs; build the win7 frpc in the other repo and copy it next to easyxtcp
dist-win7: windows-win7
	mkdir -p $(DIST)/windows-amd64-win7
	cp $(DIST)/$(APP)-windows-amd64-win7.exe server.toml.example README.md README.zh-CN.md $(DIST)/windows-amd64-win7/
ifneq ($(FRPC_WIN7),)
	cp $(FRPC_WIN7) $(DIST)/windows-amd64-win7/
endif
	@echo "dist ready: $(DIST)/windows-amd64-win7 (put win7 frpc.exe next to easyxtcp)"

# Regenerate the Windows manifest+icon resource (run once after editing easyxtcp.manifest/easyxtcp.ico; app_windows_amd64.syso is committed, daily builds need no network)
# win7-amd64 builds consume the same syso (GOARCH suffix match), no separate file needed
# Resource IDs (rsrc Embed order): RT_MANIFEST=1, RT_GROUP_ICON=2 -> gui_windows.go ClassIconId(2)
manifest:
	go run github.com/akavel/rsrc@$(RSRC_VER) -manifest easyxtcp.manifest -ico easyxtcp.ico -o app_windows_amd64.syso

clean:
	rm -rf $(DIST)
