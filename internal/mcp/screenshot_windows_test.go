package mcp

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestImageResultThresholdAndFile(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "explicit image.png")
	if _, err := imageResult(buf.Bytes(), path, "rendered", "unused-*.png"); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(saved, buf.Bytes()) {
		t.Fatalf("explicit file: %v", err)
	}
	payload := append(buf.Bytes(), make([]byte, inlineLimit+1-buf.Len())...)
	result, err := imageResult(payload[:inlineLimit], "", "rendered", "ownterminal-test-*.png")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 2 {
		t.Fatal("limit should inline")
	}
	if _, ok := result.Content[1].(*sdk.ImageContent); !ok {
		t.Fatal("missing image")
	}
	result, err = imageResult(payload, "", "rendered", "ownterminal-test-*.png")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 {
		t.Fatal("oversized image should use file")
	}
	message := result.Content[0].(*sdk.TextContent).Text
	_, savedPath, ok := strings.Cut(message, "\nSaved to ")
	if !ok || !strings.HasSuffix(savedPath, ".") {
		t.Fatal(message)
	}
	savedPath = strings.TrimSuffix(savedPath, ".")
	defer os.Remove(savedPath)
	saved, err = os.ReadFile(savedPath)
	if err != nil || !bytes.Equal(saved, payload) {
		t.Fatalf("temporary PNG: %v", err)
	}
	if _, err = imageResult([]byte("truncated"), "", "rendered", "unused-*.png"); err == nil {
		t.Fatal("accepted invalid PNG")
	}
}
