// P0 spike: proves the dependency set works on the host before product code
// depends on it, and pins the behaviours P1 will reimplement.
//
// Every VT touch goes through term (one lock). Checks assert only markers that
// the child produces while running, never text that the typed command echoes.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"time"

	"tuios.dev/shot"
	"tuios.dev/vt"
	"tuios.dev/vt/snapshot"
)

var (
	failed  bool
	blocked int
	useCols = 100
	useRows = 20
)

func main() {
	if err := os.MkdirAll(p0Dir(), 0o755); err != nil {
		fmt.Printf("FAIL  p0-dir  %v\n", err)
		os.Exit(1)
	}
	if len(os.Args) > 1 && os.Args[1] == "-query" {
		runQuery()
		return
	}
	if runtime.GOOS != "windows" && os.Getenv("P0_ALLOW_UNIX") == "" {
		fmt.Printf("SKIP  host=%s/%s  probe targets Windows; set P0_ALLOW_UNIX=1 for the historical Unix path\n", runtime.GOOS, runtime.GOARCH)
		return
	}

	fmt.Printf("host %s/%s go %s dir %s\n", runtime.GOOS, runtime.GOARCH, runtime.Version(), p0Dir())
	checkShells()
	checkResize()
	checkAltScreen()
	checkTerminalAnswer()
	checkScreenContent()
	checkSnapshot()
	checkCommandExit()
	checkRelease()
	checkWSL()
	checkSSH()

	fmt.Printf("\nsummary: failed=%v blocked=%d\n", failed, blocked)
	if failed {
		os.Exit(1)
	}
}

func p0Dir() string {
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "working directory: %v\n", err)
		os.Exit(1)
	}
	return dir
}

func check(name string, ok bool, detail string) {
	status := "PASS"
	if !ok {
		status = "FAIL"
		failed = true
	}
	fmt.Printf("%s  %-24s %s\n", status, name, oneLine(detail))
}

func markBlocked(name, reason string) {
	blocked++
	fmt.Printf("BLOCKED  %-22s %s\n", name, oneLine(reason))
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " | ")
	if len(s) > 150 {
		return s[:150] + "…"
	}
	return s
}

// --- helpers ---------------------------------------------------------------

func screenLines(emu *vt.Emulator) []string {
	out := make([]string, 0, emu.Height())
	for y := 0; y < emu.Height(); y++ {
		var b strings.Builder
		for x := 0; x < emu.Width(); x++ {
			cell := emu.CellAt(x, y)
			if cell == nil || cell.Content == "" || cell.Width == 0 {
				continue
			}
			b.WriteString(cell.Content)
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return out
}

func contains(lines []string, want string) bool {
	for _, line := range lines {
		if strings.Contains(line, want) {
			return true
		}
	}
	return false
}

func findLine(lines []string, want string) string {
	for _, line := range lines {
		if strings.Contains(line, want) {
			return line
		}
	}
	return firstNonEmpty(lines)
}

func firstNonEmpty(lines []string) string {
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return "(empty screen)"
}

func defaultShell() (string, []string) {
	if runtime.GOOS == "windows" {
		return "powershell.exe", []string{"-NoLogo"}
	}
	return "/bin/bash", []string{"--norc", "--noprofile", "-i"}
}

func promptMarkers() []string {
	if runtime.GOOS == "windows" {
		return []string{"PS "}
	}
	return []string{"$", "#"}
}

// startShell opens an interactive shell in the probe's work directory.
func startShell() (*term, error) {
	path, args := defaultShell()
	return startProgram(path, args...)
}

func startProgram(path string, args ...string) (*term, error) {
	t, err := newTerm(useCols, useRows)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = p0Dir()
	if err := t.start(cmd); err != nil {
		_ = t.Close()
		return nil, err
	}
	return t, nil
}

// --- 1. real shell output ---------------------------------------------------

func checkShells() {
	s, err := startShell()
	if err != nil {
		check("shell-powershell", false, err.Error())
		return
	}
	defer s.shutDown()
	if !s.waitFor(promptMarkers(), 60*time.Second) {
		check("shell-powershell", false, "no prompt: "+firstNonEmpty(s.lines()))
		return
	}
	// The marker never appears in the typed line: PowerShell computes it.
	_ = s.Send("Write-Output ('p0-host-' + (6*7))\r")
	ok := s.waitFor([]string{"p0-host-42"}, 30*time.Second)
	check("shell-powershell", ok, "marker p0-host-42; "+firstNonEmpty(s.lines()))

	if runtime.GOOS != "windows" {
		return
	}
	c, err := startProgram("cmd.exe", "/d", "/k", "prompt P0-CMD$G")
	if err != nil {
		check("shell-cmd", false, err.Error())
		return
	}
	defer c.shutDown()
	if !waitUntil(60*time.Second, func() bool {
		return lastNonEmptyIs(c, func(line string) bool { return line == "P0-CMD>" })
	}) {
		check("shell-cmd", false, "no prompt: "+firstNonEmpty(c.lines()))
		return
	}
	// CMD parses the commands on separate lines before expanding %x%.
	if err := c.Send("set /a x=6*7\recho out-%x%\r"); err != nil {
		check("shell-cmd", false, err.Error())
		return
	}
	ok = waitUntil(30*time.Second, func() bool {
		for _, line := range c.lines() {
			if strings.TrimSpace(line) == "out-42" {
				return true
			}
		}
		return false
	})
	check("shell-cmd", ok, "marker out-42; "+findLine(c.lines(), "out-"))
}

// --- 2. resize reported by the child ---------------------------------------

func checkResize() {
	t, err := newTerm(80, 24)
	if err != nil {
		check("resize-child-report", false, err.Error())
		return
	}
	path, args := defaultShell()
	cmd := exec.Command(path, args...)
	cmd.Dir = p0Dir()
	if err := t.start(cmd); err != nil {
		_ = t.Close()
		check("resize-child-report", false, err.Error())
		return
	}
	defer t.shutDown()
	if !t.waitFor(promptMarkers(), 60*time.Second) {
		check("resize-child-report", false, "no prompt")
		return
	}
	query := func(stage string, cols, rows int) bool {
		command := fmt.Sprintf("Write-Output ('size-%s=' + [Console]::WindowWidth + 'x' + [Console]::WindowHeight)\r", stage)
		if err := t.Send(command); err != nil {
			return false
		}
		want := fmt.Sprintf("size-%s=%dx%d", stage, cols, rows)
		return waitUntil(20*time.Second, func() bool {
			for _, line := range t.lines() {
				if strings.TrimSpace(line) == want {
					return true
				}
			}
			return false
		})
	}
	beforeChild := query("before", 80, 24)
	bw, bh := t.size()
	err = t.Resize(100, 20)
	afterChild := false
	if err == nil {
		afterChild = query("after", 100, 20)
	}
	aw, ah := t.size()
	check("resize-child-report", beforeChild && bw == 80 && bh == 24 && err == nil && afterChild && aw == 100 && ah == 20,
		fmt.Sprintf("child before=%v after=%v; VT %dx%d -> %dx%d; resize=%v", beforeChild, afterChild, bw, bh, aw, ah, err))
}

func boolMark(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// --- 3. full-screen program: alt screen and keyboard ------------------------

const altScript = `$e = [char]27
[Console]::Out.Write("$e[?1049h")
[Console]::Out.Write("ALT-P0-READY")
[Console]::Out.Flush()
$k = [Console]::ReadKey($true)
[Console]::Out.Write("$e[?1049l")
[Console]::Out.Write("ALT-P0-DONE-$($k.KeyChar)")
[Console]::Out.Flush()
`

func checkAltScreen() {
	if runtime.GOOS != "windows" {
		markBlocked("altscreen-program", "alt-screen script is Windows PowerShell only")
		return
	}
	scriptPath := filepath.Join(p0Dir(), "alt.ps1")
	if err := os.WriteFile(scriptPath, []byte(strings.ReplaceAll(altScript, "\n", "\r\n")), 0o644); err != nil {
		check("altscreen-program", false, err.Error())
		return
	}
	s, err := startShell()
	if err != nil {
		check("altscreen-program", false, err.Error())
		return
	}
	defer s.shutDown()
	if !s.waitFor(promptMarkers(), 60*time.Second) {
		check("altscreen-program", false, "no prompt")
		return
	}
	_ = s.Send("Write-Output ('main-' + (1+2))\r")
	mainMarker := s.waitFor([]string{"main-3"}, 20*time.Second)

	_ = s.Send("powershell -NoLogo -ExecutionPolicy Bypass -File '" + strings.ReplaceAll(scriptPath, "'", "''") + "'\r")
	ready := s.waitFor([]string{"ALT-P0-READY"}, 40*time.Second)
	enteredAlt := s.altScreen()

	_ = s.Send("x")
	leftAlt := waitUntil(10*time.Second, func() bool { return !s.altScreen() })
	restored := s.waitFor([]string{"main-3"}, 10*time.Second)
	echoed := s.waitFor([]string{"ALT-P0-DONE-x"}, 10*time.Second)

	check("altscreen-program", mainMarker && ready && enteredAlt && leftAlt && restored && echoed,
		fmt.Sprintf("main=%v ready=%v alt=%v leftAlt=%v restored=%v key=%v",
			mainMarker, ready, enteredAlt, leftAlt, restored, echoed))
}

func waitUntil(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// --- 4. terminal answer through the real pty --------------------------------

// --- 5. CJK, colour, soft wrap, scrollback, PNG, font coverage --------------

func checkScreenContent() {
	s, err := startShell()
	if err != nil {
		check("screen-content", false, err.Error())
		return
	}
	defer s.shutDown()
	if !s.waitFor(promptMarkers(), 60*time.Second) {
		check("screen-content", false, "no prompt")
		return
	}
	_ = s.Resize(useCols, useRows)
	// ASCII-only command line; the CJK comes from char codes so the check does
	// not depend on how the console encodes typed text.
	_ = s.Send("Write-Output ([string][char]0x4E2D + [string][char]0x6587)\r")
	cjk := s.waitFor([]string{"中文"}, 30*time.Second)
	width, found := s.cellWidth("中")

	_ = s.Send("Write-Host ('COLOR-' + (6*7)) -ForegroundColor Red\r")
	colourSeen := s.waitFor([]string{"COLOR-42"}, 20*time.Second)

	_ = s.Send("Write-Output ('w' * 150)\r")
	wrapSeen := s.waitFor([]string{"wwww"}, 20*time.Second)
	wrapped, known := s.rowWrapped("wwww")

	// Captured before the scrollback test pushes these lines off screen.
	glyphGrid := s.grid()

	_ = s.Send("1..40 | ForEach-Object { Write-Output ('SB-{0:D2}' -f $_) }; 1..30 | ForEach-Object { Write-Output ('FILL-{0:D2}' -f $_) }\r")
	finished := waitUntil(30*time.Second, func() bool {
		for _, l := range s.lines() {
			if strings.TrimSpace(l) == "FILL-30" {
				return true
			}
		}
		return false
	})
	hist := s.scrollbackTexts()
	ordered := historyOrdered(hist)

	defaultFrame := &shot.Frame{Mode: shot.FrameNone}
	missingDefault, defaultErr := shot.MissingGlyphs(glyphGrid, defaultFrame)
	fontData, fontPath := cjkFont()
	colourOK := lineHasForeground(glyphGrid, "COLOR-42", shot.XTerm256(9))
	gridText := ""
	for _, row := range glyphGrid.Cells {
		for _, cell := range row {
			gridText += cell.Cluster
		}
		gridText += "\n"
	}
	gridOK := strings.Contains(gridText, "中文") && colourOK

	check("cjk-width", cjk && found && width == 2, fmt.Sprintf("seen=%v width=%d", cjk, width))
	check("colour-cells", colourSeen && colourOK, fmt.Sprintf("seen=%v red=%v", colourSeen, colourOK))
	check("soft-wrap", wrapSeen && known && wrapped, fmt.Sprintf("seen=%v wrapped=%v known=%v", wrapSeen, wrapped, known))
	check("scrollback-order", finished && ordered, fmt.Sprintf("lines=%d %s", len(hist), firstHistory(hist)))
	check("font-default-misses-cjk", defaultErr == nil && strings.ContainsRune(string(missingDefault), '中') && strings.ContainsRune(string(missingDefault), '文'), fmt.Sprintf("missing=%q err=%v", string(missingDefault), defaultErr))
	if fontData == nil {
		markBlocked("font-cjk-fallback", "no readable Windows CJK fallback font found")
		return
	}
	frame := &shot.Frame{Mode: shot.FrameNone, Fallback: []shot.Font{{Data: fontData}}}
	missingCJK, glyphErr := shot.MissingGlyphs(glyphGrid, frame)
	check("font-cjk-fallback", gridOK && glyphErr == nil && len(missingCJK) == 0, fmt.Sprintf("font=%s grid=%v missing=%q err=%v", filepath.Base(fontPath), gridOK, string(missingCJK), glyphErr))
	pngBytes, pngErr := shot.RenderPNG(glyphGrid, frame)
	decoded := pngErr == nil && pngDecodable(pngBytes)
	var writeErr error
	if pngErr == nil && decoded {
		writeErr = os.WriteFile("p0-screenshot.png", pngBytes, 0o644)
	}
	check("screenshot-png", gridOK && glyphErr == nil && len(missingCJK) == 0 && decoded && writeErr == nil, fmt.Sprintf("%d bytes render=%v write=%v", len(pngBytes), pngErr, writeErr))

}

var historyMarker = regexp.MustCompile(`^SB-[0-9][0-9]$`)

func historyOrdered(hist []string) bool {
	got := make([]string, 0, 40)
	for _, line := range hist {
		line = strings.TrimSpace(line)
		if historyMarker.MatchString(line) {
			got = append(got, line)
		}
	}
	if len(got) != 40 {
		return false
	}
	for i, marker := range got {
		if marker != fmt.Sprintf("SB-%02d", i+1) {
			return false
		}
	}
	return true
}

func firstHistory(hist []string) string {
	for _, l := range hist {
		if strings.TrimSpace(l) != "" {
			return l
		}
	}
	return "(none)"
}

func firstRunes(rs []rune, n int) string {
	if len(rs) < n {
		n = len(rs)
	}
	return string(rs[:n])
}

func lineHasForeground(g *shot.Grid, marker string, want shot.Color) bool {
	for _, row := range g.Cells {
		var text strings.Builder
		for _, cell := range row {
			text.WriteString(cell.Cluster)
		}
		if strings.TrimSpace(text.String()) != marker {
			continue
		}
		for _, cell := range row {
			if strings.TrimSpace(cell.Cluster) != "" && cell.FG != want {
				return false
			}
		}
		return true
	}
	return false
}

func pngDecodable(b []byte) bool {
	if len(b) < 1000 {
		return false
	}
	img, err := png.Decode(bytes.NewReader(b))
	return err == nil && img.Bounds().Dx() > 0
}

func cjkFont() ([]byte, string) {
	for _, p := range []string{
		`C:\Windows\Fonts\msyh.ttc`,
		`C:\Windows\Fonts\msyh.ttf`,
		`C:\Windows\Fonts\simhei.ttf`,
		`C:\Windows\Fonts\simsun.ttc`,
	} {
		if b, err := os.ReadFile(p); err == nil {
			return b, p
		}
	}
	return nil, ""
}

// --- 6. snapshot round trip -------------------------------------------------

func snapshotMatches(want, got *snapshot.State) bool {
	return want.Modes[2004] && got.Modes[2004] && want.CursorX == got.CursorX && want.CursorY == got.CursorY &&
		reflect.DeepEqual(want.Screen, got.Screen) && reflect.DeepEqual(want.Scrollback, got.Scrollback)
}

func checkSnapshot() {
	s, err := startShell()
	if err != nil {
		check("snapshot-replay", false, err.Error())
		return
	}
	defer s.shutDown()
	if !s.waitFor(promptMarkers(), 60*time.Second) {
		check("snapshot-replay", false, "no prompt")
		return
	}
	if err := s.Send("1..30 | ForEach-Object { Write-Output ('SNAP-{0:D2}' -f $_) }; Write-Output ('SNAP-END-' + (6*7))\r"); err != nil {
		check("snapshot-replay", false, err.Error())
		return
	}
	ready := waitUntil(30*time.Second, func() bool {
		for _, l := range s.lines() {
			if strings.TrimSpace(l) == "SNAP-END-42" {
				return true
			}
		}
		return false
	})
	if !ready || !s.waitQuiet(500*time.Millisecond, 10*time.Second) {
		check("snapshot-replay", false, "last output or quiet timeout")
		return
	}
	// Create a known mode, cursor and styled screen while holding the same lock as capture.
	s.mu.Lock()
	_, err = s.emu.Write([]byte("\x1b[?2004h\x1b[2;5H\x1b[31mSNAP-CELL\x1b[0m"))
	w, h := s.emu.Width(), s.emu.Height()
	expected := snapshot.Capture(s.emu, w, h, 5000, 0)
	s.mu.Unlock()
	if err != nil {
		check("snapshot-replay", false, err.Error())
		return
	}
	restored := vt.NewEmulator(w, h)
	wire := snapshot.Replay(expected)
	_, err = restored.Write(wire)
	actual := snapshot.Capture(restored, w, h, 5000, 0)
	ok := err == nil && len(expected.Scrollback) > 0 && (expected.CursorX != 0 || expected.CursorY != 0) && snapshotMatches(expected, actual)
	check("snapshot-replay", ok, fmt.Sprintf("screen=%v history=%v rows=%d cursor=(%d,%d)/(%d,%d) mode2004=%v/%v error=%v", reflect.DeepEqual(expected.Screen, actual.Screen), reflect.DeepEqual(expected.Scrollback, actual.Scrollback), len(expected.Scrollback), expected.CursorX, expected.CursorY, actual.CursorX, actual.CursorY, expected.Modes[2004], actual.Modes[2004], err))
}

// --- 7. command session exit status ----------------------------------------

func checkCommandExit() {
	line := []string{"cmd.exe", "/d", "/s", "/c", "echo p0-cmd-exit & exit 3"}
	if runtime.GOOS != "windows" {
		line = []string{"/bin/sh", "-c", "echo p0-cmd-exit; exit 3"}
	}
	t, err := newTerm(80, 24)
	if err != nil {
		check("command-exit", false, err.Error())
		return
	}
	defer t.shutDown()
	cmd := exec.Command(line[0], line[1:]...)
	cmd.Dir = p0Dir()
	if err := t.start(cmd); err != nil {
		check("command-exit", false, err.Error())
		return
	}

	exited := false
	select {
	case <-t.waitDone:
		exited = true
	case <-time.After(20 * time.Second):
	}
	sawMarker := t.waitFor([]string{"p0-cmd-exit"}, 10*time.Second)
	done, reaped := t.shutDown()
	code := -1
	if exited && cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	finalMarker := false
	for _, line := range t.lines() {
		if strings.TrimSpace(line) == "p0-cmd-exit" {
			finalMarker = true
		}
	}
	var exitErr *exec.ExitError
	waitOK := exited && errors.As(t.waitErr, &exitErr) && code == 3
	readOK := done && expectedReadEnd(t.readErr)
	check("command-exit", exited && reaped && done && sawMarker && finalMarker && waitOK && readOK && t.closeErr == nil, fmt.Sprintf("exited=%v reaped=%v pump=%v marker=%v final=%v code=%d", exited, reaped, done, sawMarker, finalMarker, code))
}

// --- 8. teardown releases everything ---------------------------------------

type sessionHandles struct {
	processes, pipes int
}

func checkRelease() {
	if runtime.GOOS != "windows" {
		markBlocked("release-on-close", "needs a Windows host")
		return
	}
	counts := make([]uint32, 0, 7)
	goroutines := make([]int, 0, 7)
	ok := true
	for i := 0; i < 7; i++ {
		s, err := startShell()
		if err != nil {
			check("release-on-close", false, err.Error())
			return
		}
		ready := s.waitFor(promptMarkers(), 60*time.Second)
		before, beforeErr := countSessionHandles(s)
		done, exited := s.shutDown()
		after, afterErr := countSessionHandles(s)
		if !ready || !done || !exited || s.closeErr != nil || s.cleanupFailed ||
			beforeErr != nil || afterErr != nil || before.processes == 0 || before.pipes != 4 || after != (sessionHandles{}) {
			ok = false
		}
		if done && !expectedReadEnd(s.readErr) {
			ok = false
		}
		if exited && s.waitErr != nil {
			var exitErr *exec.ExitError
			if !errors.As(s.waitErr, &exitErr) {
				ok = false
			}
		}
		time.Sleep(200 * time.Millisecond)
		count, countErr := handleCount()
		if countErr != nil {
			markBlocked("release-handle-count", countErr.Error())
			ok = false
		}
		counts = append(counts, count)
		goroutines = append(goroutines, runtime.NumGoroutine())
		fmt.Printf("release handles round=%d process=%d->%d pipes=%d->%d snapshot-error=%v\n",
			i, before.processes, after.processes, before.pipes, after.pipes, errors.Join(beforeErr, afterErr))
		var waitResult, readResult any = "pending", "pending"
		if exited {
			waitResult = s.waitErr
		}
		if done {
			readResult = s.readErr
		}
		fmt.Printf("release round=%d ready=%v pump=%v exited=%v close=%v wait=%v read=%v handles=%d countErr=%v goroutines=%d\n", i, ready, done, exited, s.closeErr, waitResult, readResult, count, countErr, runtime.NumGoroutine())
	}
	// Windows and the Go runtime also open handles unrelated to the session.
	check("release-on-close", ok, fmt.Sprintf("warmup and rounds: handles=%v goroutines=%v", counts, goroutines))
}

// --- 9. Windows -> WSL ------------------------------------------------------

func checkWSL() {
	if runtime.GOOS != "windows" {
		markBlocked("wsl-nested", "needs a Windows host")
		return
	}
	if _, err := exec.LookPath("wsl.exe"); err != nil {
		markBlocked("wsl-nested", "wsl.exe not installed")
		return
	}
	s, err := startShell()
	if err != nil {
		check("wsl-nested", false, err.Error())
		return
	}
	defer s.shutDown()
	if !s.waitFor(promptMarkers(), 60*time.Second) {
		check("wsl-nested", false, "no Windows prompt")
		return
	}
	if err := s.Send("function prompt {'P0-WIN> '}\r"); err != nil {
		check("wsl-nested", false, err.Error())
		return
	}
	if !waitUntil(30*time.Second, func() bool {
		lines := s.lines()
		for i := len(lines) - 1; i >= 0; i-- {
			if line := strings.TrimSpace(lines[i]); line != "" {
				return line == "P0-WIN>"
			}
		}
		return false
	}) {
		check("wsl-nested", false, "Windows prompt setup failed")
		return
	}
	if err := s.Send("wsl.exe -e bash --noprofile --norc -i\r"); err != nil {
		check("wsl-nested", false, err.Error())
		return
	}
	if !waitUntil(60*time.Second, func() bool {
		for _, line := range s.lines() {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "bash-") && (strings.HasSuffix(line, "$") || strings.HasSuffix(line, "#")) {
				return true
			}
		}
		return false
	}) {
		check("wsl-nested", false, "initial WSL prompt missing")
		return
	}
	// The assignment is evaluated in the inner shell; its echo is not a prompt.
	if err := s.Send("export PS1='P0-WSL-READY> '\r"); err != nil {
		check("wsl-nested", false, err.Error())
		return
	}
	ready := waitUntil(60*time.Second, func() bool {
		lines := s.lines()
		for _, line := range lines {
			if strings.TrimSpace(line) == "P0-WSL-READY>" {
				return true
			}
		}
		return false
	})
	if !ready {
		check("wsl-nested", false, "interactive WSL prompt missing")
		return
	}
	if err := s.Send("uname -s; printf 'p0-wsl-%s\\n' \"$((6*7))\"\r"); err != nil {
		check("wsl-nested", false, err.Error())
		return
	}
	inner := waitUntil(30*time.Second, func() bool {
		foundLinux, foundMarker := false, false
		for _, line := range s.lines() {
			foundLinux = foundLinux || strings.TrimSpace(line) == "Linux"
			foundMarker = foundMarker || strings.TrimSpace(line) == "p0-wsl-42"
		}
		return foundLinux && foundMarker
	})
	if !inner {
		check("wsl-nested", false, "interactive WSL output missing")
		return
	}
	if err := s.Send("exit\r"); err != nil {
		check("wsl-nested", false, err.Error())
		return
	}
	if !waitUntil(30*time.Second, func() bool {
		lines := s.lines()
		for i := len(lines) - 1; i >= 0; i-- {
			if line := strings.TrimSpace(lines[i]); line != "" {
				return line == "P0-WIN>"
			}
		}
		return false
	}) {
		check("wsl-nested", false, "Windows prompt after exit missing")
		return
	}
	// A new command can succeed only once the Windows shell has resumed.
	if err := s.Send("Write-Output ('after-wsl-' + (2*2))\r"); err != nil {
		check("wsl-nested", false, err.Error())
		return
	}
	back := waitUntil(30*time.Second, func() bool {
		for _, line := range s.lines() {
			if strings.TrimSpace(line) == "after-wsl-4" {
				return true
			}
		}
		return false
	})
	check("wsl-nested", ready && inner && back, fmt.Sprintf("interactive prompt=%v inner output=%v explicit exit and local output=%v", ready, inner, back))
}

// --- 10. SSH ---------------------------------------------------------------

func lastNonEmptyIs(t *term, predicate func(string) bool) bool {
	lines := t.lines()
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return predicate(line)
		}
	}
	return false
}

func psLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func checkSSH() {
	if runtime.GOOS != "windows" {
		markBlocked("ssh-nested", "needs a Windows host")
		return
	}
	sshPath, err := exec.LookPath("ssh.exe")
	if err != nil {
		markBlocked("ssh-nested", "ssh.exe not installed")
		return
	}
	host, user, key := os.Getenv("P0_SSH_HOST"), os.Getenv("P0_SSH_USER"), os.Getenv("P0_SSH_KEY")
	if host == "" || user == "" || key == "" {
		markBlocked("ssh-nested", "no authorised test host: set P0_SSH_HOST, P0_SSH_USER, P0_SSH_KEY")
		return
	}
	if _, err := os.Stat(key); err != nil {
		markBlocked("ssh-nested", "key file unreadable")
		return
	}
	if strings.HasPrefix(user, "-") || strings.ContainsAny(user, "@\r\n") || strings.ContainsAny(host, "\r\n") {
		check("ssh-nested", false, "invalid user or host")
		return
	}
	s, err := startShell()
	if err != nil {
		check("ssh-nested", false, err.Error())
		return
	}
	defer s.shutDown()
	if !s.waitFor(promptMarkers(), 60*time.Second) {
		check("ssh-nested", false, "no Windows prompt")
		return
	}
	if err := s.Send("function prompt {'P0-WIN-SSH> '}\r"); err != nil {
		check("ssh-nested", false, err.Error())
		return
	}
	if !waitUntil(30*time.Second, func() bool { return lastNonEmptyIs(s, func(l string) bool { return l == "P0-WIN-SSH>" }) }) {
		check("ssh-nested", false, "Windows prompt setup failed")
		return
	}
	args := []string{"-tt", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-i", key}
	if port := os.Getenv("P0_SSH_PORT"); port != "" {
		if strings.ContainsAny(port, "\r\n") {
			check("ssh-nested", false, "invalid SSH port")
			return
		}
		args = append(args, "-p", port)
	}
	if known := os.Getenv("P0_SSH_KNOWN_HOSTS"); known != "" {
		if strings.ContainsAny(known, "\"\r\n") {
			check("ssh-nested", false, "invalid known-hosts path")
			return
		}
		// OpenSSH parses this setting as a list of file names.
		args = append(args, "-o", `UserKnownHostsFile="`+filepath.ToSlash(known)+`"`)
	}
	args = append(args, user+"@"+host)
	if err := s.Send(sshCommand(sshPath, args) + "\r"); err != nil {
		check("ssh-nested", false, err.Error())
		return
	}
	connected := waitUntil(45*time.Second, func() bool {
		return lastNonEmptyIs(s, func(l string) bool {
			return l != "P0-WIN-SSH>" && (strings.HasSuffix(l, "$") || strings.HasSuffix(l, "#"))
		})
	})
	if !connected {
		check("ssh-nested", false, "remote interactive shell prompt missing")
		return
	}
	if err := s.Send("export PS1='P0-SSH-READY> '\r"); err != nil {
		check("ssh-nested", false, err.Error())
		return
	}
	ready := waitUntil(30*time.Second, func() bool { return lastNonEmptyIs(s, func(l string) bool { return l == "P0-SSH-READY>" }) })
	if !ready {
		check("ssh-nested", false, "remote POSIX prompt setup failed")
		return
	}
	if err := s.Send("printf 'p0-ssh-%s\\n' $((6*7))\r"); err != nil {
		check("ssh-nested", false, err.Error())
		return
	}
	inner := waitUntil(30*time.Second, func() bool {
		for _, l := range s.lines() {
			if strings.TrimSpace(l) == "p0-ssh-42" {
				return true
			}
		}
		return false
	})
	if !inner {
		check("ssh-nested", false, "remote output missing")
		return
	}
	if err := s.Send("exit\r"); err != nil {
		check("ssh-nested", false, err.Error())
		return
	}
	returned := waitUntil(30*time.Second, func() bool { return lastNonEmptyIs(s, func(l string) bool { return l == "P0-WIN-SSH>" }) })
	if !returned {
		check("ssh-nested", false, "Windows prompt after SSH exit missing")
		return
	}
	if err := s.Send("Write-Output ('after-ssh-' + (2*2))\r"); err != nil {
		check("ssh-nested", false, err.Error())
		return
	}
	local := waitUntil(30*time.Second, func() bool {
		for _, l := range s.lines() {
			if strings.TrimSpace(l) == "after-ssh-4" {
				return true
			}
		}
		return false
	})
	check("ssh-nested", connected && ready && inner && returned && local, fmt.Sprintf("remote prompt=%v input=%v exit=%v local=%v", ready, inner, returned, local))
}
