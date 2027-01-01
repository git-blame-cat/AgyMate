#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/../.." && pwd)"
ARCH="${GEMINI_HUB_ARCH:-arm64}"
VER_DEFAULT="$(sed -n 's/^[[:space:]]*Version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "${ROOT_DIR}/internal/version/version.go" | head -n 1)"
VERSION="${GEMINI_HUB_VERSION:-${VER_DEFAULT:-0.1.0}}"
OUT_DIR="${GEMINI_HUB_OUT_DIR:-${ROOT_DIR}/dist/gemini-hub}"
APP_DIR="${OUT_DIR}/GeminiHub.app"
SIGNING_IDENTITY="${GEMINI_HUB_SIGNING_IDENTITY:-${AGYMATE_CODESIGN_IDENTITY:-Mac Development: git-blame-cat Self-Signed}}"
SKIP_DMG="${GEMINI_HUB_SKIP_DMG:-0}"

if [[ "${ARCH}" == "arm64" ]]; then
  SWIFT_TARGET="arm64-apple-macosx13.0"
  GO_ARCH="arm64"
elif [[ "${ARCH}" == "amd64" || "${ARCH}" == "x64" ]]; then
  SWIFT_TARGET="x86_64-apple-macosx13.0"
  GO_ARCH="amd64"
  ARCH="x64"
else
  echo "Error: unsupported GEMINI_HUB_ARCH '${ARCH}' (expected arm64 or amd64/x64)" >&2
  exit 1
fi

ZIP_PATH="${OUT_DIR}/Gemini-Hub-${VERSION}-macos-${ARCH}.zip"
DMG_PATH="${OUT_DIR}/Gemini-Hub-${VERSION}-macos-${ARCH}.dmg"

mkdir -p "${OUT_DIR}"
rm -rf "${APP_DIR}" "${ZIP_PATH}" "${ZIP_PATH}.sha256" "${DMG_PATH}" "${DMG_PATH}.sha256"
mkdir -p "${APP_DIR}/Contents/MacOS" "${APP_DIR}/Contents/Resources"

echo "==> Building gemini-hub-server & agymate CLI (darwin/${GO_ARCH}, v${VERSION})"
(
  cd "${ROOT_DIR}"
  MOD_PATH="$(go list -m)"
  CGO_ENABLED=0 GOOS=darwin GOARCH="${GO_ARCH}" go build \
    -trimpath \
    -ldflags "-s -w -X ${MOD_PATH}/internal/version.Version=${VERSION}" \
    -o "${APP_DIR}/Contents/MacOS/gemini-hub-server" \
    ./cmd/gemini-hub-server
  CGO_ENABLED=0 GOOS=darwin GOARCH="${GO_ARCH}" go build \
    -trimpath \
    -ldflags "-s -w -X ${MOD_PATH}/internal/version.Version=${VERSION}" \
    -o "${APP_DIR}/Contents/MacOS/agymate" \
    ./cmd/agymate
)
chmod 755 "${APP_DIR}/Contents/MacOS/gemini-hub-server" "${APP_DIR}/Contents/MacOS/agymate"

echo "==> Building Gemini Hub Swift shell, gemini-ax-helper & gemini-shell-mcp (${SWIFT_TARGET})"
swiftc -O \
  -target "${SWIFT_TARGET}" \
  -framework AppKit \
  -framework WebKit \
  -framework Foundation \
  -o "${APP_DIR}/Contents/MacOS/Gemini Hub" \
  "${ROOT_DIR}/macos-gemini-hub/main.swift"

# 将辅助功能助手直接打进 App 包内并统一签名，不再散落在外部缓存目录
swiftc -O \
  -target "${SWIFT_TARGET}" \
  -framework Cocoa \
  -framework ApplicationServices \
  "${ROOT_DIR}"/internal/dock/axhelper/*.swift \
  -o "${APP_DIR}/Contents/MacOS/gemini-ax-helper"

# 提供无参数原生 MCP 入口，供 Gemini.app 本地 MCP 直接指向 App 包内二进制
SHELL_MCP_SRC="$(mktemp /tmp/gemini-shell-mcp-launcher.XXXXXX.swift)"
cat > "${SHELL_MCP_SRC}" << 'SWIFT_EOF'
import Foundation
let selfURL = URL(fileURLWithPath: CommandLine.arguments[0]).resolvingSymlinksInPath()
let serverPath = selfURL.deletingLastPathComponent().appendingPathComponent("gemini-hub-server").path
var argv: [UnsafeMutablePointer<CChar>?] = [strdup(serverPath), strdup("shell-mcp")]
for arg in CommandLine.arguments.dropFirst() {
    argv.append(strdup(arg))
}
argv.append(nil)
execv(serverPath, &argv)
fputs("failed to exec \(serverPath): \(String(cString: strerror(errno)))\n", stderr)
exit(127)
SWIFT_EOF
swiftc -O -target "${SWIFT_TARGET}" -framework Foundation -o "${APP_DIR}/Contents/MacOS/gemini-shell-mcp" "${SHELL_MCP_SRC}"
rm -f "${SHELL_MCP_SRC}"

chmod 755 \
  "${APP_DIR}/Contents/MacOS/Gemini Hub" \
  "${APP_DIR}/Contents/MacOS/gemini-ax-helper" \
  "${APP_DIR}/Contents/MacOS/gemini-shell-mcp"

ICON_PNG="${ROOT_DIR}/internal/gui/icon-1024.png"
if [[ -f "${ICON_PNG}" ]] && command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then
  ICONSET_DIR="$(mktemp -d /tmp/gemini-hub-icon.XXXXXX)/AppIcon.iconset"
  mkdir -p "${ICONSET_DIR}"
  for sz in 16 32 128 256 512; do
    sips -z "${sz}" "${sz}" "${ICON_PNG}" --out "${ICONSET_DIR}/icon_${sz}x${sz}.png" >/dev/null
    sz2=$((sz * 2))
    sips -z "${sz2}" "${sz2}" "${ICON_PNG}" --out "${ICONSET_DIR}/icon_${sz}x${sz}@2x.png" >/dev/null
  done
  iconutil -c icns "${ICONSET_DIR}" -o "${APP_DIR}/Contents/Resources/AppIcon.icns"
  rm -rf "$(dirname "${ICONSET_DIR}")"
fi

PLIST_PATH="${APP_DIR}/Contents/Info.plist"
plutil -create xml1 "${PLIST_PATH}"
plutil -insert CFBundleDevelopmentRegion -string "zh_CN" "${PLIST_PATH}"
plutil -insert CFBundleExecutable -string "Gemini Hub" "${PLIST_PATH}"
plutil -insert CFBundleIconFile -string "AppIcon" "${PLIST_PATH}"
plutil -insert CFBundleIdentifier -string "io.geminihub.app" "${PLIST_PATH}"
plutil -insert CFBundleInfoDictionaryVersion -string "6.0" "${PLIST_PATH}"
plutil -insert CFBundleName -string "Gemini Hub" "${PLIST_PATH}"
plutil -insert CFBundleDisplayName -string "Gemini Hub" "${PLIST_PATH}"
plutil -insert CFBundlePackageType -string "APPL" "${PLIST_PATH}"
plutil -insert CFBundleShortVersionString -string "${VERSION}" "${PLIST_PATH}"
plutil -insert CFBundleVersion -string "${VERSION}" "${PLIST_PATH}"
plutil -insert LSMinimumSystemVersion -string "13.0" "${PLIST_PATH}"
plutil -insert NSHighResolutionCapable -bool true "${PLIST_PATH}"
plutil -insert NSPrincipalClass -string "NSApplication" "${PLIST_PATH}"

if [[ "${SIGNING_IDENTITY}" != "-" ]]; then
  if ! security find-identity -v -p codesigning | grep -Fq "${SIGNING_IDENTITY}"; then
    echo "Error: 未在钥匙串找到固定代码签名证书 '${SIGNING_IDENTITY}'，拒绝回退到 ad-hoc 签名。" >&2
    exit 1
  fi
  SIGN_TARGET="$(security find-identity -v -p codesigning | grep -F "${SIGNING_IDENTITY}" | head -n 1 | awk '{print $2}')"
  SIGN_TARGET="${SIGN_TARGET:-${SIGNING_IDENTITY}}"
  echo "==> Signing Gemini Hub.app with '${SIGNING_IDENTITY}' (${SIGN_TARGET})"
  if [[ "${SIGNING_IDENTITY}" == "Developer ID Application:"* ]]; then
    SIGN_ARGS=(--options runtime --timestamp)
  else
    SIGN_ARGS=(--timestamp=none)
  fi
  codesign --force "${SIGN_ARGS[@]}" --identifier io.agymate.cli --sign "${SIGN_TARGET}" "${APP_DIR}/Contents/MacOS/agymate"
  codesign --force "${SIGN_ARGS[@]}" --identifier io.agymate.dock.ax-helper --sign "${SIGN_TARGET}" "${APP_DIR}/Contents/MacOS/gemini-ax-helper"
  codesign --force "${SIGN_ARGS[@]}" --identifier io.geminihub.shell-mcp --sign "${SIGN_TARGET}" "${APP_DIR}/Contents/MacOS/gemini-shell-mcp"
  codesign --force "${SIGN_ARGS[@]}" --identifier io.geminihub.server --sign "${SIGN_TARGET}" "${APP_DIR}/Contents/MacOS/gemini-hub-server"
  codesign --force "${SIGN_ARGS[@]}" --sign "${SIGN_TARGET}" "${APP_DIR}/Contents/MacOS/Gemini Hub"
  codesign --force "${SIGN_ARGS[@]}" --sign "${SIGN_TARGET}" "${APP_DIR}"
else
  echo "==> Signing Gemini Hub.app with ad-hoc signature"
  codesign --force --deep --sign - "${APP_DIR}"
fi

GEMINI_HUB_SIGNING_IDENTITY="${SIGNING_IDENTITY}" bash "${ROOT_DIR}/scripts/gemini-hub/verify_macos_bundle.sh" "${APP_DIR}"

echo "==> Packaging ZIP: ${ZIP_PATH}"
ditto -c -k --sequesterRsrc --keepParent "${APP_DIR}" "${ZIP_PATH}"
(cd "${OUT_DIR}" && shasum -a 256 "$(basename "${ZIP_PATH}")" > "$(basename "${ZIP_PATH}").sha256")

if [[ "${SKIP_DMG}" != "1" ]]; then
  STAGING="$(mktemp -d /tmp/gemini-hub-dmg.XXXXXX)"
  cp -R "${APP_DIR}" "${STAGING}/GeminiHub.app"
  ln -s /Applications "${STAGING}/Applications"
  dmg_ok=false
  for attempt in 1 2 3 4 5; do
    rm -f "${DMG_PATH}"
    if hdiutil create -volname "Gemini Hub" -srcfolder "${STAGING}" -ov -format UDZO "${DMG_PATH}" >/dev/null; then
      dmg_ok=true
      break
    fi
    sleep "${attempt}"
  done
  rm -rf "${STAGING}"
  if [[ "${dmg_ok}" == true ]]; then
    (cd "${OUT_DIR}" && shasum -a 256 "$(basename "${DMG_PATH}")" > "$(basename "${DMG_PATH}").sha256")
    echo "==> Packaged DMG: ${DMG_PATH}"
  else
    echo "Notice: hdiutil unavailable; ZIP is ready at ${ZIP_PATH}" >&2
  fi
fi

ls -lh "${OUT_DIR}"
