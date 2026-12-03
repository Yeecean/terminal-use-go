package attach

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

type oneByteReader struct{ r io.Reader }

func (r oneByteReader) Read(p []byte) (int, error) {
	if len(p) > 1 {
		p = p[:1]
	}
	return r.r.Read(p)
}

type shortWriter struct{ bytes.Buffer }

func (w *shortWriter) Write(p []byte) (int, error) {
	if len(p) > 2 {
		p = p[:2]
	}
	return w.Buffer.Write(p)
}
func TestFramesFragmentationAndBounds(t *testing.T) {
	var output shortWriter
	for _, f := range []Frame{{Data, []byte("你好")}, {Resize, []byte("100,20")}, {Detach, nil}} {
		if err := WriteFrame(&output, f.Type, f.Payload); err != nil {
			t.Fatal(err)
		}
	}
	r := oneByteReader{&output.Buffer}
	for _, expected := range []Frame{{Data, []byte("你好")}, {Resize, []byte("100,20")}, {Detach, nil}} {
		got, err := ReadFrame(r)
		if err != nil || got.Type != expected.Type || !bytes.Equal(got.Payload, expected.Payload) {
			t.Fatalf("frame=%+v err=%v", got, err)
		}
	}
	if _, err := ReadFrame(r); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	oversized := [5]byte{Data}
	binary.BigEndian.PutUint32(oversized[1:], MaxPayload+1)
	if _, err := ReadFrame(bytes.NewReader(oversized[:])); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized header: %v", err)
	}
	for _, input := range [][]byte{{0x77, 0, 0, 0, 0}, {Detach, 0, 0, 0, 1}, {Resize, 0, 0, 0, 10}, {Data, 0, 0, 0, 1}} {
		if _, err := ReadFrame(bytes.NewReader(input)); err == nil {
			t.Fatalf("accepted invalid frame %v", input)
		}
	}
}
func TestResizeParsing(t *testing.T) {
	for _, tc := range []struct {
		value      string
		valid      bool
		cols, rows int
	}{{"100,20", true, 100, 20}, {"1,1000", true, 1, 1000}, {"0,20", false, 0, 0}, {"1001,20", false, 0, 0}, {"2x,20", false, 0, 0}, {"-1,20", false, 0, 0}, {"2,3,4", false, 0, 0}} {
		c, r, err := ParseResize([]byte(tc.value))
		if (err == nil) != tc.valid || tc.valid && (c != tc.cols || r != tc.rows) {
			t.Fatalf("%q: %d,%d %v", tc.value, c, r, err)
		}
	}
}
