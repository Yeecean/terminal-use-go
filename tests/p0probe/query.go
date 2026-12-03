package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"tuios.dev/vt"
)

var queryCases = []struct{ name, query string }{
	{"cpr", "\x1b[6n"},
	{"da1", "\x1b[c"},
	{"dsr", "\x1b[5n"},
	{"osc-fg", "\x1b]10;?\x07"},
	{"mode", "\x1b[?2004$p"},
	{"xtversion", "\x1b[>q"},
	{"da3", "\x1b[=c"},
	{"xtgettcap", "\x1bP+q5463\x1b\\"},
}

type queryResult struct {
	Reply []byte `json:"reply"`
	Error string `json:"error"`
}

// terminalFrame finds one complete CSI, OSC or DCS response across read chunks.
func terminalFrame(b []byte) []byte {
	for i := 0; i+1 < len(b); i++ {
		if b[i] != 0x1b {
			continue
		}
		switch b[i+1] {
		case '[':
			for j := i + 2; j < len(b); j++ {
				if b[j] >= 0x40 && b[j] <= 0x7e {
					return b[i : j+1]
				}
			}
		case ']', 'P':
			for j := i + 2; j < len(b); j++ {
				if b[i+1] == ']' && b[j] == 0x07 {
					return b[i : j+1]
				}
				if b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\' {
					return b[i : j+2]
				}
			}
		}
	}
	return nil
}

// Each helper sends one query; on timeout the process exits, ending its reader.
func runQuery() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "query requires name and output path")
		os.Exit(2)
	}
	var query string
	for _, c := range queryCases {
		if c.name == os.Args[2] {
			query = c.query
			break
		}
	}
	if query == "" {
		fmt.Fprintln(os.Stderr, "unknown query")
		os.Exit(2)
	}
	result := queryResult{}
	restore, err := rawInput()
	if err == nil {
		_, err = os.Stdout.WriteString(query)
		if err == nil {
			result.Reply, err = readReply(3 * time.Second)
		}
		restore()
	}
	if err != nil {
		result.Error = err.Error()
	}
	data, err := json.Marshal(result)
	if err == nil {
		err = os.WriteFile(os.Args[3], data, 0600)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func expectedQueryReply(name string, raw []byte) []byte {
	if name == "xtversion" {
		return []byte("\x1bP>|" + vt.XTVersionName() + "\x1b\\")
	}
	// Other replies can depend on cursor, modes and colors set before the query.
	reference := vt.NewEmulator(80, 24)
	_, _ = reference.Write(raw)
	return reference.TakeResponses()
}

func verifiedQuery(query, raw, expected, produced, written, child []byte, writeErr error, childErr string) bool {
	return bytes.Contains(raw, query) && len(expected) > 0 && writeErr == nil && childErr == "" &&
		bytes.Equal(expected, produced) && bytes.Equal(expected, written) && bytes.Equal(expected, child)
}

func checkTerminalAnswer() {
	if runtime.GOOS != "windows" {
		markBlocked("terminal-answer", "needs a Windows host")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		check("terminal-answer", false, err.Error())
		return
	}
	verified := false
	for _, c := range queryCases {
		local := vt.NewEmulator(80, 24)
		_, _ = local.Write([]byte(c.query))
		localReply := local.TakeResponses()
		file, err := os.CreateTemp(p0Dir(), "p0-query-"+c.name+"-*.json")
		if err != nil {
			check("terminal-answer", false, err.Error())
			return
		}
		path := file.Name()
		if err := file.Close(); err != nil {
			_ = os.Remove(path)
			check("terminal-answer", false, err.Error())
			return
		}
		defer os.Remove(path)
		t, err := newTerm(80, 24)
		if err != nil {
			check("terminal-answer", false, err.Error())
			return
		}
		t.trace = true
		cmd := exec.Command(exe, "-query", c.name, path)
		cmd.Dir = p0Dir()
		if err = t.start(cmd); err != nil {
			_ = t.Close()
			check("terminal-answer", false, err.Error())
			return
		}
		exited := false
		select {
		case <-t.waitDone:
			exited = true
		case <-time.After(15 * time.Second):
		}
		pump, reaped := t.shutDown()
		if !exited || !reaped || !pump || t.waitErr != nil {
			check("terminal-answer", false, fmt.Sprintf("%s helper exited=%v reaped=%v pump=%v", c.name, exited, reaped, pump))
			return
		}
		data, err := os.ReadFile(path)
		_ = os.Remove(path)
		var result queryResult
		if err == nil {
			err = json.Unmarshal(data, &result)
		}
		if err != nil {
			check("terminal-answer", false, fmt.Sprintf("%s result: %v", c.name, err))
			return
		}
		t.mu.Lock()
		raw := append([]byte(nil), t.traceOutput...)
		produced := append([]byte(nil), t.traceReplies...)
		written := append([]byte(nil), t.traceWritten...)
		writeErr := t.traceWriteErr
		t.mu.Unlock()
		forwarded := bytes.Contains(raw, []byte(c.query))
		fmt.Printf("query %s sent=%x pty-output=%x local-vt=%x vt-reply=%x written=%x write-error=%v child=%x child-error=%q\n", c.name, c.query, raw, localReply, produced, written, writeErr, result.Reply, result.Error)
		if result.Error != "" && result.Error != "reply timeout" {
			check("terminal-answer", false, fmt.Sprintf("%s child error: %s", c.name, result.Error))
			return
		}
		if forwarded {
			expected := expectedQueryReply(c.name, raw)
			if !verifiedQuery([]byte(c.query), raw, expected, produced, written, result.Reply, writeErr, result.Error) {
				check("terminal-answer", false, fmt.Sprintf("%s reply mismatch: expected=%x generated=%x written=%x child=%x", c.name, expected, produced, written, result.Reply))
				return
			}
			verified = true
		}
	}
	if verified {
		check("terminal-answer", true, "forwarded query, VT response, PTY write and child response match")
	} else {
		markBlocked("terminal-answer", "no query verified end-to-end; see query diagnostics")
	}
}
