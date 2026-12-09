// Package hostipc implements the framed multiplexed IPC protocol between a
// host native UI process and a running godeep kernel over any net.Listener /
// net.Conn (a Unix socket, a Windows named pipe, or an inherited socketpair).
// Structured payloads are protobuf (hostipc.proto). Shell, exec and dmesg
// data frames stay raw bytes.
package hostipc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// MaxFrameSize bounds a single IPC frame payload (16 MiB).
const MaxFrameSize = 16 << 20

// FrameKind identifies the role of a frame on a stream.
type FrameKind byte

const (
	FrameRequest  FrameKind = 1 // protobuf RequestHeader (client -> server)
	FrameResponse FrameKind = 2 // protobuf ResponseHeader (server -> client)
	FrameData     FrameKind = 3 // raw bytes, or one protobuf event (bidirectional)
	FrameResize   FrameKind = 4 // protobuf ResizePayload for interactive TTY streams (client -> server)
	FrameCancel   FrameKind = 5 // Cooperative cancellation of StreamID's context (client -> server)
	FrameClose    FrameKind = 6 // Half-close / EOF of stream input (bidirectional)
)

const frameHeaderLen = 9

// Frame is one multiplexed wire message: [uint32be Length][uint32be StreamID][uint8 Kind][Payload].
type Frame struct {
	StreamID uint32
	Kind     FrameKind
	Payload  []byte
}

// WriteFrame writes f to w atomically if w serializes writes (see frameWriter).
func WriteFrame(w io.Writer, f Frame) error {
	if len(f.Payload) > MaxFrameSize {
		return fmt.Errorf("hostipc: payload %d exceeds max %d", len(f.Payload), MaxFrameSize)
	}
	var hdr [frameHeaderLen]byte
	binary.BigEndian.PutUint32(hdr[0:4], uint32(len(f.Payload)))
	binary.BigEndian.PutUint32(hdr[4:8], f.StreamID)
	hdr[8] = byte(f.Kind)
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(f.Payload) > 0 {
		if _, err := w.Write(f.Payload); err != nil {
			return err
		}
	}
	return nil
}

// ReadFrame reads the next frame from r.
func ReadFrame(r io.Reader) (Frame, error) {
	var hdr [frameHeaderLen]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Frame{}, err
	}
	length := binary.BigEndian.Uint32(hdr[0:4])
	if length > MaxFrameSize {
		return Frame{}, fmt.Errorf("hostipc: frame length %d exceeds max %d", length, MaxFrameSize)
	}
	f := Frame{
		StreamID: binary.BigEndian.Uint32(hdr[4:8]),
		Kind:     FrameKind(hdr[8]),
	}
	if length > 0 {
		f.Payload = make([]byte, length)
		if _, err := io.ReadFull(r, f.Payload); err != nil {
			return Frame{}, err
		}
	}
	return f, nil
}

// SSHForwardPort is where another computer reaches this service through
// godeep's sshd: `ssh -N -L 127.0.0.1:5643:localhost:5643 root@HOST`, then
// connect to 127.0.0.1:5643 (or forward a Unix socket: -L /tmp/g.sock:…).
// sshd hands the forward to the service in-process; nothing listens on 5643.
const SSHForwardPort = 5643

var ErrClosed = errors.New("hostipc: connection closed")
