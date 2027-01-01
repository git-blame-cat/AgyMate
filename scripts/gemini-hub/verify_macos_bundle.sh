#!/usr/bin/env bash
set -euo pipefail

APP_PATH="${1:?Usage: verify_macos_bundle.sh <path/to/Gemini Hub.app>}"
EXPECTED_AUTHORITY="${GEMINI_HUB_SIGNING_IDENTITY:-Mac Development: git-blame-cat Self-Signed}"

if [[ ! -d "${APP_PATH}" ]]; then
  echo "Error: 未找到 ${APP_PATH}" >&2
  exit 1
fi

codesign --verify --deep --strict --verbose=2 "${APP_PATH}"

if [[ "${EXPECTED_AUTHORITY}" == "-" ]]; then
  echo "Verified ad-hoc bundle: ${APP_PATH}"
  exit 0
fi

details="$(codesign --display --verbose=4 "${APP_PATH}" 2>&1)"
if grep -Fq 'Signature=adhoc' <<< "${details}"; then
  echo "Error: 检测到 ad-hoc 签名，拒绝发布（覆盖升级会丢失完全磁盘访问与辅助功能权限）。" >&2
  exit 1
fi
if ! grep -Fxq "Authority=${EXPECTED_AUTHORITY}" <<< "${details}"; then
  echo "Error: 预期签名身份 '${EXPECTED_AUTHORITY}'，实际签名详情：" >&2
  echo "${details}" >&2
  exit 1
fi

req="$(codesign --display --requirements - "${APP_PATH}" 2>&1)"
if grep -Fq 'cdhash ' <<< "${req}"; then
  echo "Error: Designated Requirement 退化为单次构建 cdhash，拒绝发布。" >&2
  exit 1
fi
if ! grep -Fq 'identifier "io.geminihub.app"' <<< "${req}"; then
  echo "Error: Designated Requirement 缺少 Bundle ID io.geminihub.app。" >&2
  exit 1
fi

echo "Verified Gemini Hub.app signature (${EXPECTED_AUTHORITY})."
