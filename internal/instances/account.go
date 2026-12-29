package instances

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// AccountInfo describes extracted Google OAuth metadata inside an isolated profile.
type AccountInfo struct {
	Email           string `json:"email"`
	TokenExp        string `json:"tokenExp"`
	HasToken        bool   `json:"hasToken"`
	HasRefreshToken bool   `json:"hasRefreshToken"`
}

// ExtractAccountInfo reads google_accounts.json and Antigravity standalone OAuth token
// files (jetski-standalone-oauth-token-unified on v2.41+ and legacy
// jetski-standalone-oauth-token), supporting both JSON (with persistent refresh_token)
// and legacy JWT formats.
func ExtractAccountInfo(profileDir string) AccountInfo {
	return extractAccountFromGeminiRoot(filepath.Join(profileDir, "home", ".gemini"))
}

func selectStandaloneOAuthTokenPath(geminiDir string) string {
	unifiedPath := filepath.Join(geminiDir, "jetski-standalone-oauth-token-unified")
	legacyPath := filepath.Join(geminiDir, "jetski-standalone-oauth-token")

	uInfo, uErr := os.Stat(unifiedPath)
	lInfo, lErr := os.Stat(legacyPath)
	uOK := uErr == nil && !uInfo.IsDir() && uInfo.Size() > 0
	lOK := lErr == nil && !lInfo.IsDir() && lInfo.Size() > 0

	switch {
	case uOK && lOK:
		// When Antigravity v2.41+ unified session marker exists, always prefer the unified token.
		if _, err := os.Stat(filepath.Join(geminiDir, "antigravity-unified-session")); err == nil {
			return unifiedPath
		}
		if lInfo.ModTime().After(uInfo.ModTime()) {
			return legacyPath
		}
		return unifiedPath
	case uOK:
		return unifiedPath
	case lOK:
		return legacyPath
	default:
		return legacyPath
	}
}

func extractAccountFromGeminiRoot(geminiDir string) AccountInfo {
	var info AccountInfo
	if !dirExists(geminiDir) {
		return info
	}

	if raw, err := os.ReadFile(filepath.Join(geminiDir, "google_accounts.json")); err == nil {
		var acc struct {
			Active string `json:"active"`
		}
		if json.Unmarshal(raw, &acc) == nil && acc.Active != "" {
			info.Email = acc.Active
		}
	}

	tokPath := selectStandaloneOAuthTokenPath(geminiDir)
	rawBytes, err := os.ReadFile(tokPath)
	if err != nil {
		return info
	}
	tokRaw := strings.TrimSpace(string(rawBytes))
	if tokRaw == "" {
		return info
	}
	info.HasToken = true

	var tokJSON struct {
		IDTokenEmail string `json:"id_token_email"`
		Token        struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			Expiry       string `json:"expiry"`
			ExpiresAt    string `json:"expires_at"`
		} `json:"token"`
	}
	if json.Unmarshal([]byte(tokRaw), &tokJSON) == nil && (tokJSON.IDTokenEmail != "" || tokJSON.Token.RefreshToken != "" || tokJSON.Token.AccessToken != "") {
		if tokJSON.IDTokenEmail != "" {
			info.Email = tokJSON.IDTokenEmail
		}
		if tokJSON.Token.RefreshToken != "" {
			info.HasRefreshToken = true
		}
		if tokJSON.Token.Expiry != "" {
			info.TokenExp = tokJSON.Token.Expiry
		} else if tokJSON.Token.ExpiresAt != "" {
			info.TokenExp = tokJSON.Token.ExpiresAt
		}
		return info
	}

	// Legacy pure JWT fallback
	if claims := decodeJWTPayload(tokRaw); len(claims) > 0 {
		if info.Email == "" {
			if em, ok := claims["email"].(string); ok {
				info.Email = em
			}
		}
		if exp, ok := claims["exp"].(float64); ok && exp > 0 {
			info.TokenExp = time.Unix(int64(exp), 0).Format(time.RFC3339)
		}
	}
	return info
}

type fileSig struct {
	exists    bool
	mtimeNano int64
	size      int64
}

func statFileSig(path string) fileSig {
	if strings.TrimSpace(path) == "" {
		return fileSig{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return fileSig{}
	}
	return fileSig{
		exists:    true,
		mtimeNano: info.ModTime().UnixNano(),
		size:      info.Size(),
	}
}

type emailCacheKey struct {
	appStorage fileSig
	vscdb      fileSig
	vscdbWAL   fileSig
}

type emailCacheEntry struct {
	key   emailCacheKey
	email string
}

type appVersionCacheEntry struct {
	sig     fileSig
	version string
}

var (
	emailCacheMu  sync.Mutex
	emailCache    = make(map[string]emailCacheEntry)
	appVerCacheMu sync.Mutex
	appVerCache   = make(map[string]appVersionCacheEntry)
)

// extractEmailFromUserDataDir inspects an Antigravity user-data-dir for cached login email
// via app_storage.json or read-only User/globalStorage/state.vscdb.
func extractEmailFromUserDataDir(userDataDir string) string {
	if strings.TrimSpace(userDataDir) == "" {
		return ""
	}
	cleanDir := filepath.Clean(userDataDir)
	appStoragePath := filepath.Join(cleanDir, "app_storage.json")
	vscdbPath := filepath.Join(cleanDir, "User", "globalStorage", "state.vscdb")
	cacheKey := emailCacheKey{
		appStorage: statFileSig(appStoragePath),
		vscdb:      statFileSig(vscdbPath),
		vscdbWAL:   statFileSig(vscdbPath + "-wal"),
	}
	emailCacheMu.Lock()
	if ent, ok := emailCache[cleanDir]; ok && ent.key == cacheKey {
		emailCacheMu.Unlock()
		return ent.email
	}
	emailCacheMu.Unlock()

	email := extractEmailFromUserDataDirUncached(appStoragePath, vscdbPath, cacheKey)
	emailCacheMu.Lock()
	emailCache[cleanDir] = emailCacheEntry{key: cacheKey, email: email}
	emailCacheMu.Unlock()
	return email
}

func extractEmailFromUserDataDirUncached(appStoragePath, vscdbPath string, sigs emailCacheKey) string {
	if sigs.appStorage.exists {
		if raw, err := os.ReadFile(appStoragePath); err == nil {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				if email := pickLoginEmailFromMap(m); email != "" {
					return email
				}
			}
		}
	}

	if !sigs.vscdb.exists {
		return ""
	}
	uriPath := filepath.ToSlash(vscdbPath)
	if len(uriPath) >= 2 && uriPath[1] == ':' {
		uriPath = "/" + uriPath
	}
	u := url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)",
	}
	con, err := sql.Open("sqlite", u.String())
	if err != nil {
		return ""
	}
	defer con.Close()

	rows, err := con.Query(`SELECT value FROM ItemTable WHERE key = 'google.google-antigravity' LIMIT 1`)
	if err != nil {
		return ""
	}
	defer rows.Close()

	if rows.Next() {
		var val string
		if rows.Scan(&val) == nil && val != "" {
			var outer map[string]any
			if json.Unmarshal([]byte(val), &outer) == nil {
				if sub, ok := outer["antigravity-storage"].(map[string]any); ok {
					if email := pickLoginEmailFromMap(sub); email != "" {
						return email
					}
				} else if subStr, ok := outer["antigravity-storage"].(string); ok && subStr != "" {
					var subMap map[string]any
					if json.Unmarshal([]byte(subStr), &subMap) == nil {
						if email := pickLoginEmailFromMap(subMap); email != "" {
							return email
						}
					}
				}
				if email := pickLoginEmailFromMap(outer); email != "" {
					return email
				}
			}
		}
	}
	return ""
}

func pickLoginEmailFromMap(m map[string]any) string {
	if m == nil {
		return ""
	}
	for _, key := range []string{"agy.onboarding.lastLoginUsername", "jetski.onboarding.lastLoginUsername"} {
		if v, ok := m[key].(string); ok {
			trimmed := strings.TrimSpace(v)
			if strings.Contains(trimmed, "@") {
				return trimmed
			}
		}
	}
	return ""
}

func decodeJWTPayload(jwtStr string) map[string]any {
	parts := strings.Split(strings.TrimSpace(jwtStr), ".")
	if len(parts) < 2 {
		return nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil
		}
	}
	var out map[string]any
	if json.Unmarshal(decoded, &out) != nil {
		return nil
	}
	return out
}

// ReadAppBundleVersion reads CFBundleShortVersionString from an app's Info.plist via PlistBuddy on macOS.
func ReadAppBundleVersion(appPath string) string {
	if runtime.GOOS != "darwin" || appPath == "" {
		return ""
	}
	plist := filepath.Join(appPath, "Contents", "Info.plist")
	sig := statFileSig(plist)
	if !sig.exists {
		return ""
	}
	appVerCacheMu.Lock()
	if ent, ok := appVerCache[plist]; ok && ent.sig == sig {
		appVerCacheMu.Unlock()
		return ent.version
	}
	appVerCacheMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/libexec/PlistBuddy", "-c", "Print :CFBundleShortVersionString", plist).Output()
	if err != nil {
		return ""
	}
	ver := strings.TrimSpace(string(out))
	appVerCacheMu.Lock()
	appVerCache[plist] = appVersionCacheEntry{sig: sig, version: ver}
	appVerCacheMu.Unlock()
	return ver
}
