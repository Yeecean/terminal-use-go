package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	product "terminal-use-go/internal/mcp"
)

// TestPackagedRelease drives an unzipped release folder in an environment
// without Go or Node on PATH. Set PRODUCT_RELEASE_DIR to the folder that
// contains terminal-use.exe.
// productExe returns the packaged release binary when PRODUCT_RELEASE_DIR is
// set, and otherwise builds the current sources.
func productExe(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("PRODUCT_RELEASE_DIR"); dir != "" {
		return filepath.Join(dir, "terminal-use.exe")
	}
	return buildProduct(t)
}

func TestPackagedRelease(t *testing.T) {
	dir := os.Getenv("PRODUCT_RELEASE_DIR")
	if dir == "" {
		t.Skip("PRODUCT_RELEASE_DIR not set")
	}
	exe := filepath.Join(dir, "terminal-use.exe")
	for _, name := range []string{"terminal-use.exe", "README.md", "LICENSE", "NOTICE", "THIRD_PARTY_NOTICES.md", filepath.Join("skills", "terminal-use", "SKILL.md")} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("release is missing %s: %v", name, err)
		}
	}
	systemRoot := os.Getenv("SystemRoot")
	if systemRoot == "" {
		t.Fatal("SystemRoot is not set")
	}
	env := []string{
		"SystemRoot=" + systemRoot,
		"WINDIR=" + systemRoot,
		"PATH=" + filepath.Join(systemRoot, "System32") + ";" + filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0") + ";" + systemRoot,
		"TEMP=" + os.Getenv("TEMP"),
		"TMP=" + os.Getenv("TMP"),
		"USERPROFILE=" + os.Getenv("USERPROFILE"),
	}
	for _, entry := range strings.Split(env[2][len("PATH="):], ";") {
		lower := strings.ToLower(entry)
		if strings.Contains(lower, "go") && strings.Contains(lower, "bin") || strings.Contains(lower, "node") {
			t.Fatalf("release PATH contains a toolchain: %q", entry)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(exe, args...)
		cmd.Dir = t.TempDir()
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return string(out)
	}
	if version := strings.TrimSpace(run("--version")); version != product.Version {
		t.Fatalf("version %q", version)
	}
	help := run("attach", "--help")
	if !strings.Contains(help, "Ctrl+]") {
		t.Fatalf("attach help: %s", help)
	}
	missing := exec.Command(exe, "attach")
	missing.Env = env
	missing.Dir = t.TempDir()
	if out, err := missing.CombinedOutput(); err == nil || len(out) == 0 {
		t.Fatalf("attach without a session should fail with a diagnostic: %v %q", err, out)
	}
	skills := strings.TrimSpace(run("skills-dir"))
	if skills != filepath.Join(dir, "skills") {
		t.Fatalf("skills-dir %q", skills)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.Command(exe)
	cmd.Env = env
	cmd.Dir = t.TempDir()
	client := sdk.NewClient(&sdk.Implementation{Name: "p4-release", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 13 {
		t.Fatalf("tools: %v %d", err, len(tools.Tools))
	}
	call := func(name string, args map[string]any) *sdk.CallToolResult {
		t.Helper()
		result, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return result
	}
	text := func(result *sdk.CallToolResult) string {
		var b strings.Builder
		for _, content := range result.Content {
			if value, ok := content.(*sdk.TextContent); ok {
				b.WriteString(value.Text)
			}
		}
		return b.String()
	}
	created := text(call("terminal_create", map[string]any{"label": "release"}))
	if match := regexp.MustCompile(`Created session (\d+)`).FindStringSubmatch(created); len(match) != 2 {
		t.Fatalf("create: %s", created)
	}
	call("terminal_type", map[string]any{"sessionId": 1, "text": "echo p4-packaged-%s\r\n"})
	call("terminal_type", map[string]any{"sessionId": 1, "text": "Write-Output ('p4-packaged-' + (21*2))\r\n"})
	waited := text(call("terminal_wait", map[string]any{"sessionId": 1, "pattern": "^p4-packaged-42$", "timeoutMs": 30000}))
	if !strings.Contains(waited, "matched") {
		t.Fatalf("wait: %s", waited)
	}
	shot := call("terminal_screenshot", map[string]any{"sessionId": 1})
	if len(shot.Content) < 2 {
		t.Fatalf("screenshot content %d", len(shot.Content))
	}
	image, ok := shot.Content[1].(*sdk.ImageContent)
	if !ok || !strings.HasPrefix(string(image.Data), "\x89PNG") {
		t.Fatal("screenshot is not PNG")
	}
	call("terminal_destroy", map[string]any{"sessionId": 1})
}
