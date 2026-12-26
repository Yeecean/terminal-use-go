package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/windows"
	"terminal-use-go/internal/attach"
	"terminal-use-go/internal/terminal"
)

func TestProductStdioSessions(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "program files")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "terminal-use.exe")
	buildArgs := []string{"build", "-o", exe, "."}
	cgo := "0"
	if os.Getenv("P2_TEST_RACE_EXE") == "1" {
		buildArgs = []string{"build", "-race", "-o", exe, "."}
		cgo = "1"
	}
	build := exec.Command("go", buildArgs...)
	build.Env = append(os.Environ(), "CGO_ENABLED="+cgo)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	if err = os.CopyFS(filepath.Join(dir, "skills"), os.DirFS(filepath.Join(root, "skills"))); err != nil {
		t.Fatal(err)
	}
	skillsCmd := exec.Command(exe, "skills-dir")
	skillsCmd.Dir = t.TempDir()
	skillsOut, err := skillsCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	skillsPath := strings.TrimSpace(string(skillsOut))
	if skillsPath != filepath.Join(dir, "skills") {
		t.Fatalf("skills-dir=%q", skillsPath)
	}
	skillFile := filepath.Join(skillsPath, "terminal-use", "SKILL.md")
	skill, err := os.ReadFile(skillFile)
	if err != nil || !strings.Contains(string(skill), "terminal_batch") {
		t.Fatalf("bundled skill: %v", err)
	}
	hidden := skillFile + ".missing"
	if err = os.Rename(skillFile, hidden); err != nil {
		t.Fatal(err)
	}
	missing := exec.Command(exe, "skills-dir")
	missingOut, missingErr := missing.Output()
	if missingErr == nil || len(missingOut) != 0 {
		t.Fatal("missing skill did not fail on stderr")
	}
	if err = os.Rename(hidden, skillFile); err != nil {
		t.Fatal(err)
	}
	bad := exec.Command(exe, "--cols", "0")
	out, err := bad.Output()
	if err == nil || len(out) != 0 {
		t.Fatalf("invalid startup err=%v stdout=%q", err, out)
	}
	cwd := filepath.Join(dir, "working directory")
	if err = os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.Command(exe, "--cwd", cwd, "--cols", "101", "--rows", "19")
	cmd.Stderr = os.Stderr
	progress := make(chan any, 16)
	client := sdk.NewClient(&sdk.Implementation{Name: "p2-integration", Version: "1"}, &sdk.ClientOptions{ProgressNotificationHandler: func(_ context.Context, req *sdk.ProgressNotificationClientRequest) {
		select {
		case progress <- req.Params.ProgressToken:
		default:
		}
	}})
	cs, err := client.Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = cs.Close()
		}
	}()
	got, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "tests/testdata/upstream/v0.2.1/tools-list.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		ToolsList struct {
			Tools []map[string]any `json:"tools"`
		} `json:"toolsList"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{}
	for _, tool := range fixture.ToolsList.Tools {
		name := tool["name"].(string)
		if name == "terminal_create" || name == "terminal_list" || name == "terminal_type" || name == "terminal_read" || name == "terminal_destroy" || name == "terminal_press" || name == "terminal_scroll" || name == "terminal_resize" || name == "terminal_reset" || name == "terminal_wait" || name == "terminal_screenshot" || name == "terminal_click" || name == "terminal_batch" {
			want[name] = tool
		}
	}
	if len(got.Tools) != len(want) {
		t.Fatalf("tool count: %d", len(got.Tools))
	}
	for _, tool := range got.Tools {
		data, e := json.Marshal(tool)
		if e != nil {
			t.Fatal(e)
		}
		var obj map[string]any
		if e = json.Unmarshal(data, &obj); e != nil {
			t.Fatal(e)
		}
		for _, key := range []string{"inputSchema", "annotations"} {
			if !reflect.DeepEqual(obj[key], want[tool.Name][key]) {
				t.Errorf("%s %s differs from upstream\n got: %#v\nwant: %#v", tool.Name, key, obj[key], want[tool.Name][key])
			}
		}
	}
	call := func(name string, args map[string]any, wantErr bool) string {
		t.Helper()
		res, e := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if e != nil {
			t.Fatalf("%s protocol error: %v", name, e)
		}
		if res.IsError != wantErr {
			t.Fatalf("%s isError=%v content=%v", name, res.IsError, res.Content)
		}
		var b strings.Builder
		for _, v := range res.Content {
			if c, ok := v.(*sdk.TextContent); ok {
				b.WriteString(c.Text)
			}
		}
		return b.String()
	}
	if got := call("terminal_list", map[string]any{}, false); !strings.Contains(got, "No sessions") {
		t.Fatal(got)
	}
	if got := call("terminal_create", map[string]any{"cols": 0}, true); got == "" {
		t.Fatal("invalid cols had no explanation")
	}
	created := call("terminal_create", map[string]any{"label": "integration", "cols": 80, "rows": 24}, false)
	match := regexp.MustCompile(`Created session (\d+).*?pid=(\d+)`).FindStringSubmatch(strings.ReplaceAll(created, "\n", " "))
	if len(match) != 3 {
		t.Fatalf("create: %s", created)
	}
	var id, pid int
	_, _ = fmt.Sscan(match[1], &id)
	_, _ = fmt.Sscan(match[2], &pid)
	if !strings.Contains(created, cwd) {
		t.Fatalf("configured cwd missing from create result: %s", created)
	}
	call("terminal_type", map[string]any{"sessionId": id, "text": "Write-Output ($pwd.ProviderPath)\n"}, false)
	cwdWait := call("terminal_wait", map[string]any{"sessionId": id, "pattern": "^" + regexp.QuoteMeta(cwd) + "$", "timeoutMs": 15000}, false)
	if !strings.Contains(cwdWait, "matched") {
		t.Fatalf("shell did not output configured cwd: %s", cwdWait)
	}
	result := call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if !hasLine(result, cwd) {
		t.Fatalf("shell did not start in configured cwd: %s", result)
	}
	result = call("terminal_type", map[string]any{"sessionId": id, "text": "$p2state = 39\n"}, false)
	if !strings.Contains(result, "Typed") {
		t.Fatal(result)
	}
	result = call("terminal_type", map[string]any{"sessionId": id, "text": "Write-Output ('p2-result-' + ($p2state + 3))\n"}, false)
	if !strings.Contains(result, "p2-result-42") {
		result = call("terminal_wait", map[string]any{"sessionId": id, "pattern": "^p2-result-42$", "timeoutMs": 10000}, false)
		if !strings.Contains(result, "matched") {
			t.Fatalf("computed result missing after second request: %s", result)
		}
	}
	pipePath := fmt.Sprintf(`\\.\pipe\terminal-use-%d-%d`, cmd.Process.Pid, id)
	if !strings.Contains(created, pipePath) {
		t.Fatalf("attach path missing: %s", created)
	}
	discovered, e := attach.FindPipes(id)
	if e != nil {
		t.Fatal(e)
	}
	if !slices.Contains(discovered, pipePath) {
		t.Fatalf("pipe discovery missed server: %v", discovered)
	}
	testExe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	helperCommand := fmt.Sprintf(`"%s" -test.run=^TestAttachConsoleHelper$`, testExe)
	viewer, e := terminal.Start(terminal.Config{Shell: "cmd.exe", Command: &helperCommand, Cols: 70, Rows: 24, Env: map[string]string{"P2_CONSOLE_CHILD": "1", "P2_ATTACH_EXE": exe, "P2_ATTACH_PIPE": pipePath, "P2_ATTACH_ID": fmt.Sprint(id), "P2_ATTACH_RESIZE": "1"}})
	if e != nil {
		t.Fatal(e)
	}
	defer viewer.Close()
	attachCtx, attachCancel := context.WithTimeout(ctx, 20*time.Second)
	defer attachCancel()
	if out, e := viewer.WaitPattern(attachCtx, "^p2-result-42$"); e != nil || !out.Matched {
		t.Fatalf("attach replay: %v %v", out, e)
	}
	if e = viewer.TypeText(ctx, "Write-Output ('p2-attached-' + (6*7))\n"); e != nil {
		t.Fatal(e)
	}
	if out, e := viewer.WaitPattern(attachCtx, "^p2-attached-42$"); e != nil || !out.Matched {
		t.Fatalf("attach input: %v %v", out, e)
	}
	if e = viewer.TypeText(ctx, "$p2zh='中文'; Write-Output ('p2-cjk-' + $p2zh)\n"); e != nil {
		t.Fatal(e)
	}
	if out, e := viewer.WaitPattern(attachCtx, "^p2-cjk-中文$"); e != nil || !out.Matched {
		t.Fatalf("attach UTF-8 input: %v %v", out, e)
	}
	listed := call("terminal_list", map[string]any{}, false)
	if !strings.Contains(listed, "70x24") {
		t.Fatalf("attach resize not applied: %s", listed)
	}
	if e = viewer.Resize(75, 22); e != nil {
		t.Fatal(e)
	}
	resizeDeadline := time.Now().Add(5 * time.Second)
	for {
		listed = call("terminal_list", map[string]any{}, false)
		if strings.Contains(listed, "75x22") {
			break
		}
		if time.Now().After(resizeDeadline) {
			t.Fatalf("console resize not propagated: %s", listed)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if e = viewer.Write(ctx, []byte{0x1d}); e != nil {
		t.Fatal(e)
	}
	viewerResult, e := viewer.Wait(attachCtx)
	if e != nil || viewerResult.Err != nil || viewerResult.ExitCode != 0 {
		t.Fatalf("attach exit: %+v %v", viewerResult, e)
	}
	if !hasLine(strings.Join(viewer.Screen(), "\n"), "P2-CONSOLE-RESTORED-true") {
		t.Fatalf("console mode not restored: %s", strings.Join(viewer.Screen(), "\n"))
	}
	defaultPipe := pipePath
	if len(discovered) == 1 {
		defaultPipe = ""
	}
	viewerDefault, e := terminal.Start(terminal.Config{Shell: "cmd.exe", Command: &helperCommand, Cols: 45, Rows: 15, Env: map[string]string{"P2_CONSOLE_CHILD": "1", "P2_ATTACH_EXE": exe, "P2_ATTACH_PIPE": defaultPipe, "P2_ATTACH_ID": fmt.Sprint(id)}})
	if e != nil {
		t.Fatal(e)
	}
	defer viewerDefault.Close()
	if out, e := viewerDefault.WaitPattern(attachCtx, "^p2-attached-42$"); e != nil || !out.Matched {
		t.Fatalf("default attach replay: %v %v", out, e)
	}
	listed = call("terminal_list", map[string]any{}, false)
	if !strings.Contains(listed, "75x22") {
		t.Fatalf("default attach changed session size: %s", listed)
	}
	if e = viewerDefault.Write(ctx, []byte{0x1d}); e != nil {
		t.Fatal(e)
	}
	viewerResult, e = viewerDefault.Wait(attachCtx)
	if e != nil || viewerResult.Err != nil || viewerResult.ExitCode != 0 {
		t.Fatalf("default attach exit: %+v %v", viewerResult, e)
	}
	if !hasLine(strings.Join(viewerDefault.Screen(), "\n"), "P2-CONSOLE-RESTORED-true") {
		t.Fatal("default attach failed to restore console")
	}
	result = call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if !hasLine(result, "p2-result-42") {
		t.Fatalf("computed result not on its own line: %s", result)
	}
	if !regexp.MustCompile(`Terminal: 75x22, cursor at row=\d+ col=\d+, buffer length \d+, viewport rows \d+\.\.\d+\.`).MatchString(result) {
		t.Fatalf("missing viewport metadata: %s", result)
	}
	call("terminal_type", map[string]any{"sessionId": id, "text": "Write-Output ('p2-key-' + 7)"}, false)
	call("terminal_press", map[string]any{"sessionId": id, "key": "Enter"}, false)
	result = call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if !hasLine(result, "p2-key-7") {
		t.Fatalf("press Enter did not submit command: %s", result)
	}
	call("terminal_press", map[string]any{"sessionId": id, "key": "not-a-key"}, true)
	scrollError := call("terminal_scroll", map[string]any{"sessionId": id, "direction": "up"}, true)
	if !strings.Contains(scrollError, "Error in terminal_scroll: Nothing to scroll:") {
		t.Fatalf("scroll message: %s", scrollError)
	}
	resized := call("terminal_resize", map[string]any{"sessionId": id, "cols": 90}, false)
	if !strings.Contains(resized, "90x22") {
		t.Fatalf("resize: %s", resized)
	}
	soft := call("terminal_reset", map[string]any{"sessionId": id}, false)
	if !regexp.MustCompile(`cursor at row=\d+ col=[1-9]\d*,`).MatchString(soft) {
		t.Fatalf("soft reset returned before prompt redraw: %s", soft)
	}
	call("terminal_type", map[string]any{"sessionId": id, "text": "Write-Output ('p2-soft-' + $p2state)\n"}, false)
	result = call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if !hasLine(result, "p2-soft-39") {
		t.Fatalf("soft reset lost shell state: %s", result)
	}
	reset := call("terminal_reset", map[string]any{"sessionId": id, "hardReset": true}, false)
	if !strings.Contains(reset, "90x22") {
		t.Fatalf("hard reset lost resized config: %s", reset)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		result = call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
		if strings.Contains(result, "PS ") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("new shell not ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	call("terminal_type", map[string]any{"sessionId": id, "text": "Write-Output ('p2-hard-' + [bool](Test-Path variable:p2state))\n"}, false)
	hardWait := call("terminal_wait", map[string]any{"sessionId": id, "pattern": "^p2-hard-False$", "timeoutMs": 10000}, false)
	if !strings.Contains(hardWait, "matched") {
		t.Fatalf("hard-reset output never arrived: %s", hardWait)
	}
	result = call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if !hasLine(result, "p2-hard-False") {
		t.Fatalf("hard reset did not replace shell: %s", result)
	}
	matched := call("terminal_wait", map[string]any{"sessionId": id, "pattern": "^p2-hard-False$", "until": "quiet", "timeoutMs": 0}, false)
	if !strings.Contains(matched, "matched") {
		t.Fatalf("pattern precedence: %s", matched)
	}
	timeout := call("terminal_wait", map[string]any{"sessionId": id, "pattern": "never-p2-38271", "timeoutMs": 0}, false)
	if !strings.Contains(timeout, "Timed out") {
		t.Fatalf("zero timeout: %s", timeout)
	}
	quiet := call("terminal_wait", map[string]any{"sessionId": id, "until": "quiet", "quietMs": 0, "timeoutMs": 0}, false)
	if !strings.Contains(quiet, "quiet") {
		t.Fatalf("zero quiet: %s", quiet)
	}
	params := &sdk.CallToolParams{Name: "terminal_wait", Arguments: map[string]any{"sessionId": id, "pattern": "never-p2-progress-43813", "timeoutMs": 600}}
	params.SetProgressToken("p2-progress")
	pr, e := cs.CallTool(ctx, params)
	if e != nil || pr.IsError {
		t.Fatalf("progress wait: %v %v", pr, e)
	}
	select {
	case token := <-progress:
		if token != "p2-progress" {
			t.Fatalf("bad progress token: %v", token)
		}
	default:
		t.Fatal("no wait progress notification")
	}
	beforePreview := call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	imageCall := func(name string, args map[string]any) []byte {
		t.Helper()
		r, e := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatalf("%s: result=%v err=%v", name, r, e)
		}
		for _, c := range r.Content {
			if image, ok := c.(*sdk.ImageContent); ok {
				if image.MIMEType != "image/png" {
					t.Fatal(image.MIMEType)
				}
				if _, e := png.Decode(bytes.NewReader(image.Data)); e != nil {
					t.Fatalf("%s PNG: %v", name, e)
				}
				return image.Data
			}
		}
		t.Fatalf("%s did not return image", name)
		return nil
	}
	normalPNG := imageCall("terminal_screenshot", map[string]any{"sessionId": id})
	previewPNG := imageCall("terminal_click", map[string]any{"sessionId": id, "col": 2, "row": 2})
	if bytes.Equal(normalPNG, previewPNG) {
		t.Fatal("click preview had no visible marker")
	}
	afterPreview := call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if beforePreview != afterPreview {
		t.Fatal("click preview changed terminal contents")
	}
	clickError := call("terminal_click", map[string]any{"sessionId": id, "col": 2, "row": 2, "preview": false}, true)
	if !strings.HasPrefix(clickError, "(col 2, row 2): the foreground program has not enabled mouse tracking") {
		t.Fatalf("click message: %s", clickError)
	}
	imagePath := filepath.Join(dir, "saved screenshot.png")
	saved := call("terminal_screenshot", map[string]any{"sessionId": id, "filePath": imagePath}, false)
	if !strings.Contains(saved, imagePath) {
		t.Fatalf("screenshot path missing: %s", saved)
	}
	savedBytes, e := os.ReadFile(imagePath)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = png.Decode(bytes.NewReader(savedBytes)); e != nil {
		t.Fatalf("saved PNG: %v", e)
	}
	success := call("terminal_batch", map[string]any{"sessionId": id, "actions": []any{
		map[string]any{"type": "type", "text": "Write-Output ('p2-batch-' + 42)"}, map[string]any{"type": "press", "key": "Enter"}, map[string]any{"type": "wait", "pattern": "^p2-batch-42$", "timeoutMs": 5000},
	}}, false)
	if !strings.Contains(success, "Ran all 3") || !hasLine(strings.ReplaceAll(success, "▌", ""), "p2-batch-42") {
		t.Fatalf("batch success: %s", success)
	}
	pasted := call("terminal_batch", map[string]any{"sessionId": id, "actions": []any{map[string]any{"type": "paste", "text": "Write-Output ('p2-paste-' + 4)"}, map[string]any{"type": "press", "key": "Enter"}, map[string]any{"type": "wait", "pattern": "^p2-paste-4$", "timeoutMs": 5000}}}, false)
	if !hasLine(strings.ReplaceAll(pasted, "▌", ""), "p2-paste-4") {
		t.Fatalf("batch paste: %s", pasted)
	}
	call("terminal_batch", map[string]any{"sessionId": id, "actions": []any{map[string]any{"type": "type", "text": "$p2InvalidBatch=1\n"}, map[string]any{"type": "press", "key": "not-a-key"}}}, true)
	call("terminal_batch", map[string]any{"sessionId": id, "actions": []any{map[string]any{"type": "type", "text": "$p2InvalidBatch=1\n"}, map[string]any{"type": "wait", "pattern": "("}}}, true)
	stopped := call("terminal_batch", map[string]any{"sessionId": id, "actions": []any{map[string]any{"type": "type", "text": "$p2BatchStop=7\n"}, map[string]any{"type": "click", "col": 1, "row": 1}, map[string]any{"type": "type", "text": "$p2BatchLater=1\n"}}}, true)
	if !strings.Contains(stopped, "action 2") || !strings.Contains(stopped, "1 previous actions") {
		t.Fatalf("batch failure progress: %s", stopped)
	}
	call("terminal_type", map[string]any{"sessionId": id, "text": "Write-Output ('p2-batch-check-' + [bool](Test-Path variable:p2InvalidBatch) + '-' + $p2BatchStop + '-' + [bool](Test-Path variable:p2BatchLater))\n"}, false)
	result = call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if !hasLine(result, "p2-batch-check-False-7-False") {
		t.Fatalf("batch boundaries: %s", result)
	}
	patternTimeout := call("terminal_batch", map[string]any{"sessionId": id, "actions": []any{map[string]any{"type": "wait", "pattern": "never-p2-batch-pattern-77132", "timeoutMs": 100}, map[string]any{"type": "type", "text": "$p2BatchLater=1\n"}}}, true)
	if !strings.Contains(patternTimeout, "action 1") {
		t.Fatalf("batch pattern timeout: %s", patternTimeout)
	}
	batchCtx, batchCancel := context.WithTimeout(ctx, 250*time.Millisecond)
	_, batchErr := cs.CallTool(batchCtx, &sdk.CallToolParams{Name: "terminal_batch", Arguments: map[string]any{"sessionId": id, "actions": []any{map[string]any{"type": "wait", "ms": 5000}, map[string]any{"type": "type", "text": "$p2BatchLater=1\n"}}}})
	batchCancel()
	if batchErr == nil {
		t.Fatal("batch cancellation returned success")
	}
	call("terminal_type", map[string]any{"sessionId": id, "text": "Write-Output ('p2-batch-after-' + [bool](Test-Path variable:p2BatchLater))\n"}, false)
	result = call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if !hasLine(result, "p2-batch-after-False") {
		t.Fatalf("batch continued after cancel: %s", result)
	}
	call("terminal_type", map[string]any{"sessionId": id, "text": "", "idleMs": 0, "maxWaitMs": 0}, false)
	call("terminal_type", map[string]any{"sessionId": id, "text": "x", "idleMs": -1}, true)
	_, err = cs.CallTool(ctx, &sdk.CallToolParams{Name: "does_not_exist", Arguments: map[string]any{}})
	if err == nil {
		t.Fatal("unknown tool did not yield protocol error")
	}
	timeoutCtx, stop := context.WithTimeout(ctx, 150*time.Millisecond)
	_, err = cs.CallTool(timeoutCtx, &sdk.CallToolParams{Name: "terminal_type", Arguments: map[string]any{"sessionId": id, "text": "Start-Sleep -Milliseconds 700; Write-Output ('p2-after-' + 99)\n", "idleMs": 10000}})
	stop()
	if err == nil {
		t.Fatal("cancelled request returned success")
	}
	time.Sleep(time.Second)
	result = call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if !hasLine(result, "p2-after-99") {
		t.Fatalf("session failed after cancellation: %s", result)
	}
	call("terminal_destroy", map[string]any{"sessionId": id}, false)
	unknown := call("terminal_read", map[string]any{"sessionId": id}, true)
	if !strings.Contains(unknown, fmt.Sprintf("Error in terminal_read: Unknown sessionId %d.", id)) {
		t.Fatalf("unknown-session message: %s", unknown)
	}
	commandCreated := call("terminal_create", map[string]any{"command": "Start-Sleep -Milliseconds 300; Write-Output ('p2-command-' + 42); cmd.exe /d /c exit 3"}, false)
	commandMatch := regexp.MustCompile(`Created session (\d+)`).FindStringSubmatch(commandCreated)
	if len(commandMatch) != 2 {
		t.Fatal(commandCreated)
	}
	var commandID int
	_, _ = fmt.Sscan(commandMatch[1], &commandID)
	exit := call("terminal_wait", map[string]any{"sessionId": commandID, "timeoutMs": 10000}, false)
	if !strings.Contains(exit, "exit code 3") || !hasLine(exit, "p2-command-42") {
		t.Fatalf("command exit: %s", exit)
	}
	final := call("terminal_read", map[string]any{"sessionId": commandID, "cursor": false}, false)
	if !hasLine(final, "p2-command-42") {
		t.Fatalf("command final screen: %s", final)
	}
	call("terminal_type", map[string]any{"sessionId": commandID, "text": "x"}, true)
	call("terminal_click", map[string]any{"sessionId": commandID, "col": 1, "row": 1}, true)
	call("terminal_batch", map[string]any{"sessionId": commandID, "actions": []any{map[string]any{"type": "wait", "ms": 0}}}, true)
	_ = imageCall("terminal_screenshot", map[string]any{"sessionId": commandID})
	call("terminal_reset", map[string]any{"sessionId": commandID, "hardReset": true}, false)
	exit = call("terminal_wait", map[string]any{"sessionId": commandID, "timeoutMs": 10000}, false)
	if !strings.Contains(exit, "exit code 3") || !hasLine(exit, "p2-command-42") {
		t.Fatalf("rerun command: %s", exit)
	}
	exitDuring := call("terminal_reset", map[string]any{"sessionId": commandID, "hardReset": true}, false)
	if !strings.Contains(exitDuring, "Hard reset") {
		t.Fatal(exitDuring)
	}
	endedBatch := call("terminal_batch", map[string]any{"sessionId": commandID, "actions": []any{map[string]any{"type": "wait", "ms": 5000}, map[string]any{"type": "type", "text": "never-send-after-exit"}}}, false)
	if !strings.Contains(endedBatch, "process exited") || !hasLine(endedBatch, "p2-command-42") {
		t.Fatalf("batch process exit: %s", endedBatch)
	}
	call("terminal_destroy", map[string]any{"sessionId": commandID}, false)
	shellCreated := call("terminal_create", map[string]any{"shell": "cmd.exe", "label": "revival"}, false)
	shellMatch := regexp.MustCompile(`Created session (\d+)`).FindStringSubmatch(shellCreated)
	if len(shellMatch) != 2 {
		t.Fatal(shellCreated)
	}
	var shellID int
	_, _ = fmt.Sscan(shellMatch[1], &shellID)
	call("terminal_type", map[string]any{"sessionId": shellID, "text": "exit\n"}, false)
	revival := call("terminal_type", map[string]any{"sessionId": shellID, "text": "set P2_SUPPRESSED=1\n"}, true)
	if !strings.Contains(revival, "fresh shell") || !strings.Contains(revival, "re-issue") {
		t.Fatalf("revival notice: %s", revival)
	}
	call("terminal_type", map[string]any{"sessionId": shellID, "text": "if defined P2_SUPPRESSED (echo wrong) else (echo P2-NOT-SENT)\n"}, false)
	checkRevival := call("terminal_read", map[string]any{"sessionId": shellID, "cursor": false}, false)
	if !hasLine(checkRevival, "P2-NOT-SENT") {
		t.Fatalf("revival input was sent: %s", checkRevival)
	}
	call("terminal_destroy", map[string]any{"sessionId": shellID}, false)
	// A live session must be cleaned up when the client closes stdio.
	created = call("terminal_create", map[string]any{"shell": "cmd.exe"}, false)
	if !strings.Contains(created, "101x19") {
		t.Fatalf("CLI dimension defaults ignored: %s", created)
	}
	match = regexp.MustCompile(`Created session (\d+).*?pid=(\d+)`).FindStringSubmatch(strings.ReplaceAll(created, "\n", " "))
	if len(match) != 3 {
		t.Fatalf("cmd create: %s", created)
	}
	_, _ = fmt.Sscan(match[1], &id)
	_, _ = fmt.Sscan(match[2], &pid)
	call("terminal_type", map[string]any{"sessionId": id, "text": "set P2CMD=retained\n"}, false)
	call("terminal_type", map[string]any{"sessionId": id, "text": "echo %P2CMD%\n"}, false)
	result = call("terminal_read", map[string]any{"sessionId": id, "cursor": false}, false)
	if !hasLine(result, "retained") {
		t.Fatalf("cmd state missing: %s", result)
	}
	openPipe, e := winio.DialPipeContext(ctx, attach.PipePath(cmd.Process.Pid, id))
	if e != nil {
		t.Fatal(e)
	}
	defer openPipe.Close()
	_ = openPipe.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, e = attach.ReadFrame(openPipe); e != nil {
		t.Fatalf("open attach before shutdown: %v", e)
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	if err = cs.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true
	_ = openPipe.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, e = attach.ReadFrame(openPipe)
		if e != nil {
			if ne, ok := e.(net.Error); ok && ne.Timeout() {
				t.Fatal("attach survived shutdown")
			}
			break
		}
	}
	if status, err := windows.WaitForSingleObject(process, 5000); err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("shell survived server EOF: status=%d err=%v", status, err)
	}
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 0 {
		t.Fatalf("server exit: %v", cmd.ProcessState)
	}
}
func hasLine(s, want string) bool {
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
func TestAttachConsoleHelper(t *testing.T) {
	if os.Getenv("P2_CONSOLE_CHILD") != "1" {
		return
	}
	input, output := windows.Handle(os.Stdin.Fd()), windows.Handle(os.Stdout.Fd())
	var inputBefore, outputBefore, inputAfter, outputAfter uint32
	if err := windows.GetConsoleMode(input, &inputBefore); err != nil {
		fmt.Println("P2-HELPER-INPUT-ERROR")
		os.Exit(1)
	}
	if err := windows.GetConsoleMode(output, &outputBefore); err != nil {
		fmt.Println("P2-HELPER-OUTPUT-ERROR")
		os.Exit(1)
	}
	inputCP, _ := windows.GetConsoleCP()
	outputCP, _ := windows.GetConsoleOutputCP()
	args := []string{"attach", os.Getenv("P2_ATTACH_ID")}
	if path := os.Getenv("P2_ATTACH_PIPE"); path != "" {
		args = append(args, "--socket", path)
	}
	if os.Getenv("P2_ATTACH_RESIZE") == "1" {
		args = append(args, "--resize")
	}
	command := exec.Command(os.Getenv("P2_ATTACH_EXE"), args...)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	err := command.Run()
	_ = windows.GetConsoleMode(input, &inputAfter)
	_ = windows.GetConsoleMode(output, &outputAfter)
	inputCPAfter, _ := windows.GetConsoleCP()
	outputCPAfter, _ := windows.GetConsoleOutputCP()
	restored := err == nil && inputBefore == inputAfter && outputBefore == outputAfter && inputCP == inputCPAfter && outputCP == outputCPAfter
	fmt.Printf("\r\nP2-CONSOLE-RESTORED-%t\r\n", restored)
	if !restored {
		os.Exit(1)
	}
	os.Exit(0)
}
