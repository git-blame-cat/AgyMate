#!/usr/bin/env bash
set -euo pipefail

# Source installer for developers cloning the AgyMate repository.
# Compiles a Pure Go (CGO_ENABLED=0) binary, installs it to ~/.local/bin/agymate,
# and delegates all setup/migration/plugin registration to `agymate setup`.

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${VERSION:-$(sed -n 's/^[[:space:]]*Version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "${ROOT_DIR}/internal/version/version.go" | head -n 1)}"
if [[ -z "${VERSION}" ]]; then
  echo "error: failed to read Version from internal/version/version.go" >&2
  exit 1
fi
GIT_COMMIT="$(git -C "${ROOT_DIR}" describe --tags --always --dirty 2>/dev/null || git -C "${ROOT_DIR}" rev-parse --short HEAD 2>/dev/null || echo dev)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X github.com/realchendahuang/AgyMate/internal/version.Version=${VERSION} -X github.com/realchendahuang/AgyMate/internal/version.Commit=${GIT_COMMIT} -X github.com/realchendahuang/AgyMate/internal/version.BuildTime=${BUILD_TIME}"
PREFIX_BIN="${AGYMATE_PREFIX_BIN:-${HOME}/.local/bin}"
INSTALL_BIN="${PREFIX_BIN}/agymate"

cd "${ROOT_DIR}"

if command -v make >/dev/null 2>&1; then
  echo "==> [0/2] 检查内置 MCP App UI (internal/mcpapp/dist/app.html)"
  make ensure-mcp-app
elif [[ ! -f "internal/mcpapp/dist/app.html" ]]; then
  echo "error: internal/mcpapp/dist/app.html missing and 'make' not found" >&2
  exit 1
fi

echo "==> [1/2] 编译并安装 AgyMate (${VERSION}+${GIT_COMMIT}, Pure Go)"
mkdir -p bin "${PREFIX_BIN}"
CGO_ENABLED=0 go build -trimpath -ldflags "${LDFLAGS}" -o "bin/agymate" ./cmd/agymate

TMP_CLI="${PREFIX_BIN}/.agymate.new.$$"
trap 'rm -f "${TMP_CLI}"' EXIT
cp "bin/agymate" "${TMP_CLI}"
chmod 755 "${TMP_CLI}"
if [[ "$(uname -s)" == "Darwin" ]] && command -v codesign >/dev/null 2>&1; then
  SIGN_ID="${AGYMATE_CODESIGN_IDENTITY:-Mac Development: git-blame-cat Self-Signed}"
  if [[ "${SIGN_ID}" != "-" ]] && ! security find-identity -v -p codesigning 2>/dev/null | grep -Fq "${SIGN_ID}"; then
    echo "error: 未在钥匙串找到固定代码签名证书 '${SIGN_ID}'，拒绝静默回退到 ad-hoc 签名（如需临时 ad-hoc 请显式传 AGYMATE_CODESIGN_IDENTITY=-）" >&2
    exit 1
  fi
  if [[ "${SIGN_ID}" == "-" ]]; then
    codesign --force --identifier io.agymate.cli --sign - "${TMP_CLI}" >/dev/null 2>&1 || echo "warn: ad-hoc codesign failed for ${TMP_CLI}" >&2
  else
    SIGN_TARGET="$(security find-identity -v -p codesigning 2>/dev/null | grep -F "${SIGN_ID}" | head -n 1 | awk '{print $2}')"
    SIGN_TARGET="${SIGN_TARGET:-${SIGN_ID}}"
    if [[ "${SIGN_ID}" == "Developer ID Application:"* ]]; then
      codesign --force --options runtime --timestamp --identifier io.agymate.cli --sign "${SIGN_TARGET}" "${TMP_CLI}"
    else
      codesign --force --timestamp=none --identifier io.agymate.cli --sign "${SIGN_TARGET}" "${TMP_CLI}"
    fi
  fi
fi
mv -f "${TMP_CLI}" "${INSTALL_BIN}"
trap - EXIT
echo "    已安装二进制: ${INSTALL_BIN}"

echo "==> [2/2] 执行自包含部署 (agymate setup)"
SETUP_ARGS=(setup --bin "${INSTALL_BIN}")
if [[ "$#" -gt 0 ]]; then
  SETUP_ARGS+=("$@")
fi
"${INSTALL_BIN}" "${SETUP_ARGS[@]}"
