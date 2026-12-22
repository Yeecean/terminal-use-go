//go:build android

// Package terminalandroid supplies the few phone-specific defaults that differ
// from a desktop Linux host. The PTY and attach implementation itself is the
// shared Linux one.
package terminalandroid

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"terminal-use-go/linux/common/src/terminallinux"
	"tuios.dev/shot"
)

// DefaultShell prefers the caller's shell, then Termux's PREFIX shells, the
// Android system shell, and finally the desktop Linux fallbacks.
func DefaultShell() string {
	if candidate := os.Getenv("SHELL"); candidate != "" && executable(candidate) {
		return candidate
	}
	if prefix := os.Getenv("PREFIX"); filepath.IsAbs(prefix) {
		for _, candidate := range []string{
			filepath.Join(prefix, "bin", "bash"),
			filepath.Join(prefix, "bin", "sh"),
		} {
			if executable(candidate) {
				return candidate
			}
		}
	}
	for _, candidate := range []string{"/bin/bash", "/bin/sh", "/system/bin/sh"} {
		if executable(candidate) {
			return candidate
		}
	}
	if prefix := os.Getenv("PREFIX"); filepath.IsAbs(prefix) {
		return filepath.Join(prefix, "bin", "sh")
	}
	return "/system/bin/sh"
}

// DefaultShellHelp describes the phone shell search for CLI help text.
func DefaultShellHelp() string {
	return "$SHELL, Termux $PREFIX/bin/bash, /bin/bash, /bin/sh, or /system/bin/sh"
}

func executable(path string) bool {
	resolved := path
	if !filepath.IsAbs(path) {
		var err error
		resolved, err = exec.LookPath(path)
		if err != nil {
			return false
		}
	}
	info, err := os.Stat(resolved)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

var fontFallback struct {
	sync.Once
	fonts []shot.Font
}

// Fonts prefers Android system CJK fonts and then the shared Linux probe.
func Fonts() []shot.Font {
	fontFallback.Do(func() {
		fontFallback.fonts = terminallinux.LoadFirstFont([]string{
			"/system/fonts/NotoSansCJK-Regular.ttc",
			"/system/fonts/NotoSansCJKsc-Regular.otf",
			"/system/fonts/NotoSansSC-Regular.otf",
			"/system/fonts/DroidSansChinese.ttf",
			"/system/fonts/DroidSansFallbackFull.ttf",
			"/product/fonts/NotoSansCJK-Regular.ttc",
			"/product/fonts/DroidSansChinese.ttf",
		})
		if len(fontFallback.fonts) == 0 {
			fontFallback.fonts = terminallinux.Fonts()
		}
	})
	return fontFallback.fonts
}
