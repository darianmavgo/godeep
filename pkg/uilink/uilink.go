// Package uilink is the link between godeep (the engine) and a native UI
// process on the same host (SqlSwift on macOS): framed JSON messages over
// one inherited byte stream, an AF_UNIX socketpair. No ports, no TCP/IP.
// Design and rules: docs/os/UILink.md.
//
// A frame is a 4-byte big-endian length then that many bytes of JSON (one
// Msg). The UI calls, the engine replies; while a call runs the engine may
// send events tagged with the call's id (a stream), and events with id 0
// are unsolicited notices. The engine never calls the UI and waits on it.
package uilink

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Proto is the protocol version. A UI that speaks another is refused at
// hello. Bump it only for changes old peers would misread; adding a method,
// an event or an optional field is not one.
const Proto = 1

// MaxFrame bounds one message. Bulk data does not belong in frames: pass a
// path to a SQLite database or a file descriptor instead (docs/os/UILink.md).
const MaxFrame = 16 << 20

// Message types (Msg.T).
const (
	TCall   = "call"   // UI → engine: run method M with params P under id ID
	TReply  = "reply"  // engine → UI: result R or error E for call ID; the last message about ID
	TCancel = "cancel" // UI → engine: stop call ID (its reply still comes, with E)
	TEvent  = "event"  // engine → UI: M with P, part of call ID's stream (0: unsolicited)
)

// Msg is one frame.
type Msg struct {
	T  string          `json:"t"`
	ID uint64          `json:"id,omitempty"`
	M  string          `json:"m,omitempty"`
	P  json.RawMessage `json:"p,omitempty"`
	R  json.RawMessage `json:"r,omitempty"`
	E  string          `json:"e,omitempty"`
}

// ErrFrameTooBig is returned for a length over MaxFrame.
var ErrFrameTooBig = errors.New("uilink: frame too big")

// WriteFrame writes m as one frame in a single Write, so a frame is never
// interleaved with another writer's (the Conn has one writer anyway).
func WriteFrame(w io.Writer, m Msg) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > MaxFrame {
		return ErrFrameTooBig
	}
	buf := make([]byte, 4+len(b))
	binary.BigEndian.PutUint32(buf, uint32(len(b)))
	copy(buf[4:], b)
	_, err = w.Write(buf)
	return err
}

// ReadFrame reads one frame. io.EOF means the peer closed between frames;
// io.ErrUnexpectedEOF means it closed inside one.
func ReadFrame(r io.Reader) (Msg, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Msg{}, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > MaxFrame {
		return Msg{}, ErrFrameTooBig
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return Msg{}, err
	}
	var m Msg
	if err := json.Unmarshal(b, &m); err != nil {
		return Msg{}, fmt.Errorf("uilink: bad frame: %w", err)
	}
	return m, nil
}

// Hello is the UI's first call ("hello") and the engine's answer.
type Hello struct {
	Proto   int    `json:"proto"`
	Name    string `json:"name"`              // "sqlswift", "godeep"
	Version string `json:"version,omitempty"` // build version
}
