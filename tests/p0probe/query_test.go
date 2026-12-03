package main

import (
	"bytes"
	"testing"
)

func TestTerminalFrame(t *testing.T) {
	cases := []struct{ in, want string }{
		{"\x1b[2;", ""}, {"noise\x1b[2;3Rtail", "\x1b[2;3R"},
		{"\x1b]10;rgb:aaaa/bbbb/cccc", ""}, {"\x1b]10;rgb:ffff/0000/aaaa\x07", "\x1b]10;rgb:ffff/0000/aaaa\x07"},
		{"\x1b]10;rgb:ffff\x1b\\", "\x1b]10;rgb:ffff\x1b\\"},
		{"\x1bP>|xterm", ""}, {"\x1bP>|xterm\x1b\\", "\x1bP>|xterm\x1b\\"},
	}
	for _, c := range cases {
		if got := terminalFrame([]byte(c.in)); !bytes.Equal(got, []byte(c.want)) && !(got == nil && c.want == "") {
			t.Fatalf("%q: got %q want %q", c.in, got, c.want)
		}
	}
}

func TestVerifiedQueryRequiresExpectedWriteback(t *testing.T) {
	query := []byte("\x1b[>q")
	reply := []byte("\x1bP>|vt\x1b\\")
	wrongFrame := []byte("\x1bP!|11223344\x1b\\")
	wrongVersion := []byte("\x1bP>|wrong\x1b\\")
	expected := expectedQueryReply("xtversion", query)
	for _, tc := range []struct {
		name                       string
		raw, produced, sent, child []byte
		want                       bool
	}{
		{"expected exchange", query, reply, reply, reply, true},
		{"missing query", nil, reply, reply, reply, false},
		{"missing VT reply", query, nil, nil, nil, false},
		{"dropped write", query, reply, nil, nil, false},
		{"short write", query, reply, reply[:2], reply, false},
		{"different child reply", query, reply, reply, wrongFrame, false},
		{"wrong reply type throughout", query, wrongFrame, wrongFrame, wrongFrame, false},
		{"wrong version throughout", query, wrongVersion, wrongVersion, wrongVersion, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := verifiedQuery(query, tc.raw, expected, tc.produced, tc.sent, tc.child, nil, ""); got != tc.want {
				t.Fatalf("verifiedQuery() = %v, want %v", got, tc.want)
			}
		})
	}
}
