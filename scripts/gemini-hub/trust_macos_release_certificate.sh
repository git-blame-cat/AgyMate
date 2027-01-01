#!/usr/bin/env bash
set -euo pipefail

# 在 GitHub Actions macOS Runner 中导入并信任固定自签证书（用于非交互式 codesign）。
if [[ -z "${MACOS_CERTIFICATE_P12:-}" || -z "${MACOS_CERTIFICATE_PASSWORD:-}" ]]; then
  echo "::error::缺少 MACOS_CERTIFICATE_P12 或 MACOS_CERTIFICATE_PASSWORD Secret。" >&2
  exit 1
fi

WORK_DIR="${RUNNER_TEMP:-/tmp}"
P12_FILE="${WORK_DIR}/gemini-hub-signing.p12"
PEM_FILE="${WORK_DIR}/gemini-hub-signing.pem"
KEYCHAIN_PATH="${WORK_DIR}/gemini-hub-build.keychain-db"
KEYCHAIN_PASS="$(openssl rand -hex 16)"

cleanup() {
  rm -f "${P12_FILE}" "${PEM_FILE}"
}
trap cleanup EXIT

printf '%s' "${MACOS_CERTIFICATE_P12}" | base64 --decode > "${P12_FILE}"

extract_cert() {
  openssl pkcs12 "$@" -in "${P12_FILE}" -clcerts -nokeys \
    -passin env:MACOS_CERTIFICATE_PASSWORD -out "${PEM_FILE}"
}
if openssl pkcs12 -help 2>&1 | grep -Fq -- '-legacy'; then
  extract_cert -legacy || extract_cert
else
  extract_cert
fi

ACTUAL_SHA256="$(openssl x509 -in "${PEM_FILE}" -noout -fingerprint -sha256 | cut -d= -f2)"
EXPECTED_SHA256="${MACOS_SIGN_CERT_SHA256:-C2:02:DB:29:B2:81:AE:E1:72:99:4F:67:D6:71:F2:85:67:8D:42:93:42:1E:27:03:8E:0B:39:4E:FF:5F:CD:A0}"
if [[ -n "${EXPECTED_SHA256}" && "${ACTUAL_SHA256}" != "${EXPECTED_SHA256}" ]]; then
  echo "::error::签名证书 SHA-256 指纹不匹配（预期 ${EXPECTED_SHA256}，实际 ${ACTUAL_SHA256}）。" >&2
  exit 1
fi

EXISTING_KEYCHAINS=()
while IFS= read -r kc; do
  kc="$(echo "$kc" | sed 's/^[[:space:]]*"//; s/"[[:space:]]*$//')"
  if [[ -n "$kc" && "$kc" != "${KEYCHAIN_PATH}" ]]; then
    EXISTING_KEYCHAINS+=("$kc")
  fi
done < <(security list-keychains -d user)

security delete-keychain "${KEYCHAIN_PATH}" 2>/dev/null || true
security create-keychain -p "${KEYCHAIN_PASS}" "${KEYCHAIN_PATH}"
security set-keychain-settings -lut 21600 "${KEYCHAIN_PATH}"
security unlock-keychain -p "${KEYCHAIN_PASS}" "${KEYCHAIN_PATH}"
security import "${P12_FILE}" -k "${KEYCHAIN_PATH}" -P "${MACOS_CERTIFICATE_PASSWORD}" -A -t cert -f pkcs12
security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "${KEYCHAIN_PASS}" "${KEYCHAIN_PATH}" >/dev/null
security list-keychains -d user -s "${KEYCHAIN_PATH}" "${EXISTING_KEYCHAINS[@]}"
sudo security add-trusted-cert -d -r trustRoot -p codeSign -k /Library/Keychains/System.keychain "${PEM_FILE}"
security find-identity -v -p codesigning "${KEYCHAIN_PATH}"
