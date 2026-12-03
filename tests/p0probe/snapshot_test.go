package main

import (
	"fmt"
	"testing"
	"tuios.dev/vt"
	"tuios.dev/vt/snapshot"
)

func TestSnapshotMatches(t *testing.T) {
	e := vt.NewEmulator(30, 5)
	e.SetScrollbackMaxLines(100)
	for i := 0; i < 12; i++ {
		fmt.Fprintf(e, "history-%02d\r\n", i)
	}
	fmt.Fprint(e, "\x1b[?2004h\x1b[2;5H\x1b[31mRED\x1b[0m")
	expected := snapshot.Capture(e, 30, 5, 100, 0)
	restored := vt.NewEmulator(30, 5)
	_, _ = restored.Write(snapshot.Replay(expected))
	actual := snapshot.Capture(restored, 30, 5, 100, 0)
	if !snapshotMatches(expected, actual) {
		t.Fatal("valid replay rejected")
	}
	if len(actual.Scrollback) == 0 || len(actual.Scrollback[0]) == 0 {
		t.Fatal("fixture missing history")
	}
	actual.Scrollback[0][0].Content = "!"
	if snapshotMatches(expected, actual) {
		t.Fatal("changed history accepted")
	}
	actual = snapshot.Capture(restored, 30, 5, 100, 0)
	actual.Modes[2004] = false
	if snapshotMatches(expected, actual) {
		t.Fatal("disabled bracketed paste accepted")
	}
}
