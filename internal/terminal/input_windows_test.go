package terminal

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestInputHelper(t *testing.T) {
	value := os.Getenv("P1_INPUT_EXPECT_HEX")
	if value == "" {
		return
	}
	expected, err := hex.DecodeString(value)
	if err != nil {
		os.Exit(11)
	}
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		os.Exit(12)
	}
	raw := (mode &^ uint32(windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT|windows.ENABLE_PROCESSED_INPUT|windows.ENABLE_MOUSE_INPUT)) | windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	if windows.SetConsoleMode(h, raw) != nil {
		os.Exit(13)
	}
	if os.Getenv("P1_INPUT_BRACKETED") == "1" {
		_, _ = os.Stdout.WriteString("\x1b[?2004h")
	}
	if os.Getenv("P1_INPUT_APPLICATION") == "1" {
		_, _ = os.Stdout.WriteString("\x1b[?1h")
	}
	switch os.Getenv("P1_INPUT_MOUSE") {
	case "sgr":
		_, _ = os.Stdout.WriteString("\x1b[?1000h\x1b[?1006h")
	case "legacy":
		_, _ = os.Stdout.WriteString("\x1b[?1000h")
	case "alt":
		_, _ = os.Stdout.WriteString("\x1b[?1049h")
	}

	fmt.Println("P1-INPUT-READY")
	got := make(chan []byte, 1)
	go func() {
		b := make([]byte, len(expected))
		if _, err := io.ReadFull(os.Stdin, b); err != nil {
			got <- nil
			return
		}
		got <- b
	}()
	select {
	case b := <-got:
		_ = windows.SetConsoleMode(h, mode)
		if !bytes.Equal(b, expected) {
			fmt.Printf("INPUT-MISMATCH got=%x want=%x\n", b, expected)
			os.Exit(14)
		}
		fmt.Println("P1-INPUT-OK")
		os.Exit(0)
	case <-time.After(5 * time.Second):
		os.Exit(15)
	}
}

func TestPasteToRealChild(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := fmt.Sprintf("& '%s' '-test.run=TestInputHelper'", strings.ReplaceAll(exe, "'", "''"))
			expected := "first\rsecondtail"
			if enabled {
				expected = pasteStart + expected + pasteEnd
			}
			env := map[string]string{"P1_INPUT_EXPECT_HEX": hex.EncodeToString([]byte(expected))}
			if enabled {
				env["P1_INPUT_BRACKETED"] = "1"
			}
			term, err := Start(Config{Command: &command, Env: env})
			if err != nil {
				t.Fatal(err)
			}
			defer term.Close()
			waitScreen(t, term, "P1-INPUT-READY")
			bracketed, err := term.Paste(context.Background(), "first\r\nsecond"+pasteEnd+"tail")
			if err != nil || bracketed != enabled {
				t.Fatalf("paste bracketed=%v err=%v", bracketed, err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			result, err := term.Wait(ctx)
			if err != nil || result.Err != nil || result.ExitCode != 0 {
				t.Fatalf("result=%+v err=%v screen=%q", result, err, term.Screen())
			}
			waitScreen(t, term, "P1-INPUT-OK")
		})
	}
}

func TestTypeTextNormalizesNewlines(t *testing.T) {
	term, err := Start(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	if err = term.TypeText(context.Background(), "Write-Output ('p1-type-' + 42)\n"); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-type-42")
}
