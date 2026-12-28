package instances

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	// SymlinkPolicyFull links shell configs, workspaces, dev toolchains, CLI configs,
	// and safe macOS Library SDK subdirs (never .gemini root or Library/Keychains).
	SymlinkPolicyFull = "full"
	// SymlinkPolicyMinimal links only shell rc files, git configs, and basic user folders.
	SymlinkPolicyMinimal = "minimal"
	// SymlinkPolicyNone creates no host home symlinks.
	SymlinkPolicyNone = "none"
)

var (
	linkItemsMinimal = []string{
		".zshrc", ".zprofile",
		".gitconfig", ".gitignore_global",
		"Desktop", "Documents", "Downloads", "Projects", "Developer",
	}
	linkItemsFull = []string{
		// Shell & Git (.zshenv/.bashrc/.bash_profile/.profile are managed as HOME-restoring bridges on Unix)
		".zshrc", ".zprofile",
		".gitconfig", ".gitignore_global",
		// Common user folders & code workspaces
		"Desktop", "Documents", "Downloads", "Projects", "Developer",
		"Code", "Workspace", "Workspaces",
		// Core credentials, XDG & tooling dirs
		".ssh", ".gnupg", ".netrc",
		".config", ".local", ".cache",
		// Node / JS / Bun / Package managers
		".npmrc", ".yarnrc", ".npm", ".npm-global", ".yarn",
		".bun", ".nvm", ".fnm", ".pnpm-store",
		// Languages & SDKs (Go / Rust / Python / Ruby / Java / Android / .NET)
		"go",
		".cargo", ".rustup",
		".pyenv", ".uv", ".pip", ".rye",
		".rbenv", ".bundle",
		".gradle", ".m2", ".android",
		".dotnet", ".nuget",
		".sdkman", ".asdf", ".mise",
		// Cloud / Containers / Local VMs
		".docker", ".kube", ".aws",
		".orbstack", ".lima", ".colima",
		// Local AI & CLI companion tools (linked only when present on host)
		".agents", ".pi", ".cua-driver", ".ego-browser",
		".claude", ".claude.json", ".codex", ".copilot",
		".dsh", ".grok", ".lark-cli", ".opencli",
		".minimax", ".mavis", ".factory",
	}
	// Safe macOS Library SDK subdirectories (never Library root, Keychains,
	// Application Support, Caches, Logs, or Preferences).
	linkDarwinLibrarySubdirs = []string{
		"Library/Android",
		"Library/Python",
		"Library/Java",
		"Library/pnpm",
	}
	geminiSharedConfigFiles = []string{
		"GEMINI.md",
		"AGENTS.md",
	}
)

func isValidSymlinkPolicy(policy string) bool {
	switch policy {
	case SymlinkPolicyFull, SymlinkPolicyMinimal, SymlinkPolicyNone:
		return true
	default:
		return false
	}
}

// isForbiddenSyncItem enforces hard isolation boundaries:
// .gemini root, .antigravity-profiles, data, Library root, Library/Keychains,
// and stateful macOS Library app directories must never be symlinked to host.
func isForbiddenSyncItem(rel string) bool {
	norm := filepath.ToSlash(filepath.Clean(strings.TrimSpace(rel)))
	if norm == "" || norm == "." || norm == ".." || strings.HasPrefix(norm, "/") || strings.HasPrefix(norm, "../") {
		return true
	}
	low := strings.ToLower(norm)
	switch low {
	case ".gemini", ".antigravity-profiles", "data", "library":
		return true
	}
	for _, prefix := range []string{
		".gemini/",
		".antigravity-profiles/",
		"data/",
		"library/keychains",
		"library/application support",
		"library/caches",
		"library/logs",
		"library/preferences",
		"library/cookies",
		"library/httpstorages",
		"library/containers",
		"library/group containers",
	} {
		if low == prefix || strings.HasPrefix(low, strings.TrimSuffix(prefix, "/")+"/") {
			return true
		}
	}
	return false
}

func linkItemsForPolicy(policy, goos string) []string {
	switch policy {
	case SymlinkPolicyNone:
		return nil
	case SymlinkPolicyMinimal:
		out := make([]string, len(linkItemsMinimal))
		copy(out, linkItemsMinimal)
		return out
	default:
		n := len(linkItemsFull)
		if goos == "darwin" {
			n += len(linkDarwinLibrarySubdirs)
		}
		out := make([]string, 0, n)
		out = append(out, linkItemsFull...)
		if goos == "darwin" {
			out = append(out, linkDarwinLibrarySubdirs...)
		}
		return out
	}
}

type backupSession struct {
	profileDir string
	timestamp  string
	root       string
}

func newBackupSession(profileDir string) *backupSession {
	if strings.TrimSpace(profileDir) == "" {
		return nil
	}
	return &backupSession{
		profileDir: profileDir,
		timestamp:  time.Now().Format("20060102-150405"),
	}
}

func (b *backupSession) ensureRoot() (string, error) {
	if b == nil {
		return "", errors.New("backup session not initialized")
	}
	if b.root != "" {
		return b.root, nil
	}
	base := filepath.Join(b.profileDir, "migrated-backup", b.timestamp)
	cand := base
	for i := 2; pathExistsOrSymlink(cand); i++ {
		cand = fmt.Sprintf("%s-%d", base, i)
	}
	if err := os.MkdirAll(cand, 0o700); err != nil {
		return "", err
	}
	b.root = cand
	return b.root, nil
}

func pathExistsOrSymlink(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// moveToBackup atomically moves dst into backupRoot/<relPath> (same filesystem rename,
// preserving inodes/open file descriptors on running profiles), falling back to a safe
// non-following recursive copy+remove only on cross-device moves.
func moveToBackup(dst, relPath string, backup *backupSession) (string, error) {
	root, err := backup.ensureRoot()
	if err != nil {
		return "", err
	}
	backupDst := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(backupDst), 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(dst, backupDst); err == nil {
		return backupDst, nil
	}
	if err := copyPathPreserveLinks(dst, backupDst); err != nil {
		return "", err
	}
	if err := os.RemoveAll(dst); err != nil {
		return backupDst, err
	}
	return backupDst, nil
}

func copyPathPreserveLinks(src, dst string) error {
	linfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	}
	if linfo.IsDir() {
		if err := os.MkdirAll(dst, linfo.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, ent := range entries {
			if err := copyPathPreserveLinks(filepath.Join(src, ent.Name()), filepath.Join(dst, ent.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, linfo.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func healHomeSymlinks(realHome, profileHome, policy string) (repaired []string, removed []string) {
	rep, rem, _ := healHomeSymlinksWithOptions(realHome, profileHome, policy, runtime.GOOS, false, nil)
	return rep, rem
}

func healHomeSymlinksWithOptions(realHome, profileHome, policy, goos string, migrateShadowed bool, backup *backupSession) (repaired []string, removed []string, migrated []string) {
	if realHome == "" || !dirExists(profileHome) {
		return nil, nil, nil
	}
	desiredBridge := make(map[string]bool)
	if policy != SymlinkPolicyNone {
		for _, b := range shellBridgeItemsForHost(realHome, goos) {
			desiredBridge[b] = true
		}
	}
	// 1. Repair or remove broken symlinks in profileHome root.
	entries, err := os.ReadDir(profileHome)
	if err == nil {
		for _, ent := range entries {
			if isForbiddenSyncItem(ent.Name()) || desiredBridge[ent.Name()] {
				continue
			}
			dst := filepath.Join(profileHome, ent.Name())
			linfo, err := os.Lstat(dst)
			if err != nil || linfo.Mode()&os.ModeSymlink == 0 {
				continue
			}
			if target, rerr := os.Readlink(dst); rerr == nil && isTCCProtectedSymlink(ent.Name(), target) {
				continue
			}
			if _, err := os.Stat(dst); err == nil {
				continue
			}
			// Broken symlink! Remove it, and recreate if realHome has the item.
			_ = os.Remove(dst)
			src := filepath.Join(realHome, ent.Name())
			if isTCCProtectedSymlink(ent.Name(), src) {
				if createLink(src, dst) {
					repaired = append(repaired, ent.Name())
					continue
				}
			} else if _, err := os.Stat(src); err == nil {
				if createLink(src, dst) {
					repaired = append(repaired, ent.Name())
					continue
				}
			}
			removed = append(removed, ent.Name())
		}
	}

	// 2. Repair broken symlinks inside profileHome/Library on darwin (never touching Keychains or TCC folders).
	if goos == "darwin" {
		profLib := filepath.Join(profileHome, "Library")
		if libInfo, lerr := os.Lstat(profLib); lerr == nil && libInfo.IsDir() && libInfo.Mode()&os.ModeSymlink == 0 {
			if libEntries, rerr := os.ReadDir(profLib); rerr == nil {
				for _, ent := range libEntries {
					rel := "Library/" + ent.Name()
					if isForbiddenSyncItem(rel) {
						continue
					}
					dst := filepath.Join(profLib, ent.Name())
					fi, ferr := os.Lstat(dst)
					if ferr != nil || fi.Mode()&os.ModeSymlink == 0 {
						continue
					}
					if target, rerr := os.Readlink(dst); rerr == nil && isTCCProtectedSymlink(rel, target) {
						continue
					}
					if _, serr := os.Stat(dst); serr == nil {
						continue
					}
					_ = os.Remove(dst)
					src := filepath.Join(realHome, "Library", ent.Name())
					if _, serr := os.Stat(src); serr == nil && createLink(src, dst) {
						repaired = append(repaired, rel)
						continue
					}
					removed = append(removed, rel)
				}
			}
		}
	}

	// 3. Ensure configured policy items exist (and optionally migrate shadowed real dirs/files).
	for _, item := range linkItemsForPolicy(policy, goos) {
		if isForbiddenSyncItem(item) {
			continue
		}
		repItem, migItem := syncOneLinkItem(realHome, profileHome, item, migrateShadowed, backup)
		if repItem {
			repaired = append(repaired, item)
		}
		if migItem {
			migrated = append(migrated, item)
		}
	}

	// 4. Hard isolation guard: Antigravity >= 2.36 probes the login keychain
	// (authstore.keychainAvailable) and prefers it over the sandboxed
	// jetski-standalone-oauth-token. Linking the host ~/Library/Keychains into the
	// sandbox leaks the main account into isolated instances, so we must never create
	// that link and actively remove it if present.
	if goos == "darwin" {
		profKC := filepath.Join(profileHome, "Library", "Keychains")
		if linfo, err := os.Lstat(profKC); err == nil {
			if linfo.Mode()&os.ModeSymlink != 0 {
				if os.Remove(profKC) == nil {
					removed = append(removed, "Library/Keychains")
				}
			}
		}
	}
	return repaired, removed, migrated
}

func syncOneLinkItem(realHome, profileHome, item string, migrateShadowed bool, backup *backupSession) (repaired bool, migrated bool) {
	if isForbiddenSyncItem(item) {
		return false, false
	}
	src := filepath.Join(realHome, filepath.FromSlash(item))
	dst := filepath.Join(profileHome, filepath.FromSlash(item))
	if filepath.Clean(src) == filepath.Clean(dst) {
		return false, false
	}

	// Never stat TCC-protected folders on darwin (Desktop, Documents, Downloads, etc.).
	if isTCCProtectedSymlink(item, src) {
		if _, err := os.Lstat(dst); os.IsNotExist(err) {
			if createLink(src, dst) {
				return true, false
			}
		}
		return false, false
	}

	srcInfo, err := os.Stat(src)
	if err != nil {
		return false, false
	}

	linfo, lerr := os.Lstat(dst)
	if os.IsNotExist(lerr) {
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return false, false
		}
		if createLink(src, dst) {
			return true, false
		}
		return false, false
	}
	if lerr != nil {
		return false, false
	}

	// Existing symlink: verify it resolves to the current host target.
	if linfo.Mode()&os.ModeSymlink != 0 {
		dstInfo, serr := os.Stat(dst)
		if serr == nil && os.SameFile(dstInfo, srcInfo) {
			return false, false
		}
		// Broken or pointing to a stale/different host path -> replace cleanly.
		_ = os.Remove(dst)
		if createLink(src, dst) {
			return true, false
		}
		return false, false
	}

	// Existing real dir or file shadowing the host symlink.
	if !migrateShadowed {
		return false, false
	}

	if linfo.IsDir() {
		if ents, rerr := os.ReadDir(dst); rerr == nil && len(ents) == 0 {
			// Empty isolated directory: remove directly and replace with host symlink.
			if os.Remove(dst) == nil {
				if createLink(src, dst) {
					return false, true
				}
				_ = os.MkdirAll(dst, linfo.Mode().Perm())
			}
			return false, false
		}
	}

	// Non-empty real directory or file: safely move into migrated-backup/<timestamp>/ first.
	if backup == nil {
		return false, false
	}
	backupDst, berr := moveToBackup(dst, item, backup)
	if berr != nil {
		return false, false
	}
	if createLink(src, dst) {
		return false, true
	}
	// Roll back atomically if symlink creation failed.
	_ = os.Rename(backupDst, dst)
	return false, false
}

// syncSharedGeminiConfig synchronizes shared prompt/skill assets under .gemini/config/
// (GEMINI.md, AGENTS.md, skills) while keeping .gemini root and per-profile files
// (config.json, hooks.json, mcp_config.json, projects, plugins, sidecars, oauth tokens) isolated.
func syncSharedGeminiConfig(realHome, profileHome string, migrateShadowed bool, backup *backupSession) []string {
	if realHome == "" || !dirExists(profileHome) {
		return nil
	}
	srcCfgDir := filepath.Join(realHome, ".gemini", "config")
	if !dirExists(srcCfgDir) {
		return nil
	}
	// Never write through a symlinked .gemini root.
	profGemini := filepath.Join(profileHome, ".gemini")
	if gi, err := os.Lstat(profGemini); err == nil && gi.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	tgtCfgDir := filepath.Join(profGemini, "config")
	if err := os.MkdirAll(tgtCfgDir, 0o700); err != nil {
		return nil
	}

	var synced []string

	// 1. Shared instruction files: GEMINI.md, AGENTS.md
	for _, fn := range geminiSharedConfigFiles {
		src := filepath.Join(srcCfgDir, fn)
		srcInfo, err := os.Stat(src)
		if err != nil {
			continue
		}
		dst := filepath.Join(tgtCfgDir, fn)
		relLabel := ".gemini/config/" + fn
		linfo, lerr := os.Lstat(dst)
		if os.IsNotExist(lerr) {
			if createLink(src, dst) {
				synced = append(synced, relLabel)
			}
			continue
		}
		if lerr != nil {
			continue
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			if dstInfo, serr := os.Stat(dst); serr == nil && os.SameFile(dstInfo, srcInfo) {
				continue
			}
			_ = os.Remove(dst)
			if createLink(src, dst) {
				synced = append(synced, relLabel)
			}
			continue
		}
		if migrateShadowed && backup != nil {
			backupDst, berr := moveToBackup(dst, relLabel, backup)
			if berr != nil {
				continue
			}
			if createLink(src, dst) {
				synced = append(synced, relLabel)
			} else {
				_ = os.Rename(backupDst, dst)
			}
		}
	}

	// 2. Shared skills directory: symlink whole dir when absent/broken;
	// if profile already owns a real skills dir (may contain profile-local skills),
	// merge missing host skill entries as per-skill symlinks without overwriting local ones.
	srcSkills := filepath.Join(srcCfgDir, "skills")
	if srcSkillsInfo, err := os.Stat(srcSkills); err == nil && srcSkillsInfo.IsDir() {
		dstSkills := filepath.Join(tgtCfgDir, "skills")
		linfo, lerr := os.Lstat(dstSkills)
		switch {
		case os.IsNotExist(lerr):
			if createLink(srcSkills, dstSkills) {
				synced = append(synced, ".gemini/config/skills")
			}
		case lerr == nil && linfo.Mode()&os.ModeSymlink != 0:
			if dstInfo, serr := os.Stat(dstSkills); serr != nil || !os.SameFile(dstInfo, srcSkillsInfo) {
				_ = os.Remove(dstSkills)
				if createLink(srcSkills, dstSkills) {
					synced = append(synced, ".gemini/config/skills")
				}
			}
		case lerr == nil && linfo.IsDir():
			if entries, rerr := os.ReadDir(srcSkills); rerr == nil {
				for _, ent := range entries {
					if ent.Name() == ".DS_Store" {
						continue
					}
					subSrc := filepath.Join(srcSkills, ent.Name())
					if _, serr := os.Stat(subSrc); serr != nil {
						continue
					}
					subDst := filepath.Join(dstSkills, ent.Name())
					subLabel := ".gemini/config/skills/" + ent.Name()
					subInfo, subErr := os.Lstat(subDst)
					if os.IsNotExist(subErr) {
						if createLink(subSrc, subDst) {
							synced = append(synced, subLabel)
						}
						continue
					}
					if subErr == nil && subInfo.Mode()&os.ModeSymlink != 0 {
						if _, serr := os.Stat(subDst); serr != nil {
							_ = os.Remove(subDst)
							if createLink(subSrc, subDst) {
								synced = append(synced, subLabel)
							}
						}
					}
				}
			}
		}
	}

	return synced
}

func createLink(src, dst string) bool {
	if err := os.Symlink(src, dst); err == nil {
		return true
	}
	if runtime.GOOS == "windows" {
		if info, err := os.Stat(src); err == nil && info.IsDir() {
			return createWindowsJunction(src, dst)
		}
	}
	return false
}
