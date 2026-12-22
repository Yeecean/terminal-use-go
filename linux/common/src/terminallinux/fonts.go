//go:build linux

package terminallinux

import (
	"os"
	"path/filepath"
	"sync"

	"tuios.dev/shot"
)

var fallbackFont struct {
	sync.Once
	fonts []shot.Font
}

// Fonts returns the first available system CJK font for screenshot fallback.
func Fonts() []shot.Font {
	fallbackFont.Do(func() {
		fallbackFont.fonts = LoadFirstFont(cjkFontCandidates())
	})
	return fallbackFont.fonts
}

// LoadFirstFont reads the first usable font file from paths.
func LoadFirstFont(paths []string) []shot.Font {
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		data, err := os.ReadFile(path)
		if err == nil && len(data) > 0 {
			return []shot.Font{{Data: data}}
		}
	}
	return nil
}

func cjkFontCandidates() []string {
	paths := []string{
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/google-noto-cjk/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/opentype/noto/NotoSerifCJK-Regular.ttc",
		"/usr/share/fonts/noto-cjk/NotoSerifCJK-Regular.ttc",
		"/usr/share/fonts/google-noto-cjk/NotoSerifCJK-Regular.ttc",
		"/usr/share/fonts/google-noto-cjk/NotoSansCJK-Medium.ttc",
		"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
		"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc",
		"/usr/share/fonts/wenquanyi/wqy-zenhei/wqy-zenhei.ttc",
		"/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf",
		"/usr/share/fonts/truetype/arphic/uming.ttc",
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dataHome = filepath.Join(home, ".local", "share")
		}
	}
	if dataHome != "" {
		paths = append(paths, filepath.Join(dataHome, "fonts", "NotoSansCJK-Regular.ttc"))
	}
	return paths
}
