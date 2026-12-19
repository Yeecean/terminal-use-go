package terminal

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

func fallbackFonts() []shot.Font {
	fallbackFont.Do(func() {
		windowsDir := os.Getenv("WINDIR")
		if windowsDir == "" {
			windowsDir = `C:\Windows`
		}
		data, err := os.ReadFile(filepath.Join(windowsDir, "Fonts", "msyh.ttc"))
		if err == nil && len(data) > 0 {
			fallbackFont.fonts = []shot.Font{{Data: data}}
		}
	})
	return fallbackFont.fonts
}
