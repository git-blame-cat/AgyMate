BINARY       := gemini-hub
VERSION      ?= $(shell bash scripts/gemini-hub/package_macos.sh --print-version)
GIT_COMMIT   := $(shell git describe --tags --always --dirty 2>/dev/null || git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_TIME   := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS      := -s -w -X github.com/realchendahuang/AgyMate/internal/version.Version=$(VERSION) -X github.com/realchendahuang/AgyMate/internal/version.Commit=$(GIT_COMMIT) -X github.com/realchendahuang/AgyMate/internal/version.BuildTime=$(BUILD_TIME)

.PHONY: all build package install vet fmt tidy clean

all: build

build:
	@mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/gemini-hub

package:
	GEMINI_HUB_SKIP_DMG=1 bash scripts/gemini-hub/package_macos.sh

# 本地一键构建签名、原子替换 /Applications/GeminiHub.app、刷新 grun/gswarm/geminidock shim 并优雅重启
install: package
	@pkill -TERM -x "Gemini Hub" >/dev/null 2>&1 || true
	@i=0; while pgrep -x "Gemini Hub" >/dev/null 2>&1 && [ $$i -lt 40 ]; do sleep 0.1; i=$$((i + 1)); done
	@TMP_APP="/Applications/.GeminiHub.app.new.$$$$"; \
		OLD_APP="/Applications/.GeminiHub.app.old.$$$$"; \
		rm -rf "$$TMP_APP" "$$OLD_APP" && \
		ditto dist/gemini-hub/GeminiHub.app "$$TMP_APP" && \
		xattr -cr "$$TMP_APP" && \
		(if [ -d /Applications/GeminiHub.app ]; then mv /Applications/GeminiHub.app "$$OLD_APP"; fi) && \
		(mv "$$TMP_APP" /Applications/GeminiHub.app || (if [ -d "$$OLD_APP" ]; then mv "$$OLD_APP" /Applications/GeminiHub.app; fi; exit 1)) && \
		rm -rf "$$OLD_APP" || (rm -rf "$$TMP_APP"; exit 1)
	@/Applications/GeminiHub.app/Contents/MacOS/gemini-hub dock install-shim --native-bin /Applications/GeminiHub.app/Contents/MacOS/gemini-hub >/dev/null
	@open /Applications/GeminiHub.app
	@echo "Installed /Applications/GeminiHub.app (v$(VERSION))"

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

tidy:
	go mod tidy

clean:
	rm -rf bin dist
