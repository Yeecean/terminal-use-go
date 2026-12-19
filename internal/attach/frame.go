package attach

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	Data       byte = 0x01
	Resize     byte = 0x02
	Detach     byte = 0xff
	MaxPayload      = 1024 * 1024
)

type Frame struct {
	Type    byte
	Payload []byte
}

// ReadFrame validates the type and size before allocating the payload.
func ReadFrame(r io.Reader) (Frame, error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return Frame{}, err
	}
	kind, size := header[0], binary.BigEndian.Uint32(header[1:])
	switch kind {
	case Data:
		if size > MaxPayload {
			return Frame{}, errors.New("attach data frame too large")
		}
	case Resize:
		if size < 3 || size > 9 {
			return Frame{}, errors.New("invalid resize frame length")
		}
	case Detach:
		if size != 0 {
			return Frame{}, errors.New("detach frame must be empty")
		}
	default:
		return Frame{}, fmt.Errorf("unknown attach frame type 0x%02x", kind)
	}
	payload := make([]byte, int(size))
	if _, err := io.ReadFull(r, payload); err != nil {
		return Frame{}, err
	}
	return Frame{Type: kind, Payload: payload}, nil
}

// WriteFrame sends one complete frame; callers serialize writes per connection.
func WriteFrame(w io.Writer, kind byte, payload []byte) error {
	if len(payload) > MaxPayload {
		return errors.New("attach frame too large")
	}
	if kind != Data && kind != Resize && kind != Detach {
		return errors.New("unknown attach frame type")
	}
	if kind == Detach && len(payload) != 0 {
		return errors.New("detach frame must be empty")
	}
	var header [5]byte
	header[0] = kind
	binary.BigEndian.PutUint32(header[1:], uint32(len(payload)))
	if err := writeAll(w, header[:]); err != nil {
		return err
	}
	return writeAll(w, payload)
}
func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if n < 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

func ParseResize(payload []byte) (int, int, error) {
	parts := strings.Split(string(payload), ",")
	if len(parts) != 2 {
		return 0, 0, errors.New("invalid resize payload")
	}
	values := [2]int{}
	for i, part := range parts {
		if part == "" {
			return 0, 0, errors.New("invalid resize payload")
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return 0, 0, errors.New("invalid resize payload")
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > 1000 {
			return 0, 0, errors.New("resize dimensions must be 1–1000")
		}
		values[i] = n
	}
	return values[0], values[1], nil
}
