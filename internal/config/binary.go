package config

import (
	"os"
	"os/exec"
	stdpath "path"
	"path/filepath"
	"runtime"
	"strings"
)

// IsDesktopAppExecutable reports whether path points to a macOS GUI .app bundle
// launcher executable (e.g. /Applications/AgyMate.app/Contents/MacOS/AgyMate or
// /Applications/Gemini Hub.app/Contents/MacOS/Gemini Hub) rather than a bundled CLI tool.
func IsDesktopAppExecutable(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" {
		return false
	}
	normalized := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(p), "\\", "/"))
	base := stdpath.Base(normalized)
	if base == "agymate-desktop" || base == "agymate-desktop.exe" {
		return true
	}
	// 仅允许 GeminiHub.app / Gemini Hub.app 包内的 agymate CLI，拒绝 AgyMate.app 等 GUI 主程序
	if strings.Contains(normalized, ".app/contents/macos/") {
		isGeminiHubCLI := (strings.Contains(normalized, "/geminihub.app/contents/macos/") || strings.Contains(normalized, "/gemini hub.app/contents/macos/")) &&
			(base == "agymate" || base == "agymate.exe")
		return !isGeminiHubCLI
	}
	return false
}

// IsCLIBinaryPath reports whether path is an agymate CLI executable rather than
// the desktop GUI companion binary.
func IsCLIBinaryPath(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" || IsDesktopAppExecutable(p) {
		return false
	}
	normalized := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(p), "\\", "/"))
	base := stdpath.Base(normalized)
	return base == "agymate" || base == "agymate.exe"
}

// ResolveCLIBinary determines the canonical path of the agymate CLI binary to
// register in hooks, Sidecar manifests, and background services. It always
// rejects desktop GUI executables (such as AgyMate.app/Contents/MacOS/AgyMate).
func ResolveCLIBinary(homeDir, explicit string) string {
	return resolveCLIBinaryWith(homeDir, explicit, os.Executable, exec.LookPath)
}

func resolveCLIBinaryWith(
	homeDir, explicit string,
	currentExe func() (string, error),
	lookPath func(string) (string, error),
) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		expanded := ExpandPath(trimmed)
		if !IsDesktopAppExecutable(expanded) {
			if realPath, err := filepath.EvalSymlinks(expanded); err == nil {
				if !IsDesktopAppExecutable(realPath) {
					return realPath
				}
			} else {
				return expanded
			}
		}
	}
	if currentExe != nil {
		if exe, err := currentExe(); err == nil {
			if IsCLIBinaryPath(exe) {
				if realPath, rerr := filepath.EvalSymlinks(exe); rerr == nil {
					if IsCLIBinaryPath(realPath) {
						return realPath
					}
				} else {
					return exe
				}
			}
			// 若当前进程是 GeminiHub.app 内的其他二进制（如 gemini-hub-server），优先使用同目录的 agymate
			sibling := filepath.Join(filepath.Dir(exe), "agymate")
			if st, serr := os.Stat(sibling); serr == nil && !st.IsDir() {
				if realSib, rerr := filepath.EvalSymlinks(sibling); rerr == nil {
					if IsCLIBinaryPath(realSib) {
						return realSib
					}
				} else if IsCLIBinaryPath(sibling) {
					return sibling
				}
			}
		}
	}
	if lookPath != nil {
		if found, err := lookPath("agymate"); err == nil && strings.TrimSpace(found) != "" {
			if !IsDesktopAppExecutable(found) {
				if realPath, rerr := filepath.EvalSymlinks(found); rerr == nil {
					if !IsDesktopAppExecutable(realPath) {
						return realPath
					}
				} else {
					return found
				}
			}
		}
	}
	if runtime.GOOS == "darwin" {
		for _, bundled := range []string{
			"/Applications/GeminiHub.app/Contents/MacOS/agymate",
			"/Applications/Gemini Hub.app/Contents/MacOS/agymate",
		} {
			if st, serr := os.Stat(bundled); serr == nil && !st.IsDir() {
				return bundled
			}
		}
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir = HostHomeDir()
		if homeDir == "" {
			homeDir, _ = os.UserHomeDir()
		}
	}
	name := "agymate"
	if runtime.GOOS == "windows" {
		name = "agymate.exe"
	}
	return filepath.Join(homeDir, ".local", "bin", name)
}
