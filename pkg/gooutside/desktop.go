package gooutside

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// DesktopMsgKind identifies a length-prefixed control/frame message on StreamDesktop.
type DesktopMsgKind byte

const (
	DesktopMsgConfig DesktopMsgKind = 1 // client -> server: DesktopConfig JSON
	DesktopMsgFrame  DesktopMsgKind = 2 // server -> client: DesktopFrame header JSON + raw bytes
	DesktopMsgAck    DesktopMsgKind = 3 // client -> server: DesktopAck JSON (pacing)
	DesktopMsgInput  DesktopMsgKind = 4 // client -> server: DesktopInput JSON
)

const MaxDesktopFrameBytes = 32 << 20

// DesktopConfig negotiates resolution, HiDPI scale, FPS cap, and codec preference
// for Apple-Screen-Sharing-grade remote desktop sessions over GoOutside.
type DesktopConfig struct {
	Width     int      `json:"width,omitempty"`
	Height    int      `json:"height,omitempty"`
	Scale     float32  `json:"scale,omitempty"`
	MaxFPS    int      `json:"max_fps,omitempty"`
	Codecs    []string `json:"codecs,omitempty"` // e.g. ["h264", "hevc", "tiles", "jpeg"]
	Clipboard bool     `json:"clipboard,omitempty"`
	// Program says that a program gives this stream's input, not a person.
	Program bool `json:"program,omitempty"`
}

// DesktopFrameHeader describes one pushed frame (or dirty rect) on StreamDesktop.
type DesktopFrameHeader struct {
	Seq         uint64 `json:"seq"`
	TimestampNs int64  `json:"timestamp_ns"`
	Codec       string `json:"codec"` // "jpeg", "tiles", "h264", "hevc"
	X           int    `json:"x,omitempty"`
	Y           int    `json:"y,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	KeyFrame    bool   `json:"key_frame,omitempty"`
	DataLen     int    `json:"data_len"`
}

// DesktopFrame combines the frame metadata and encoded payload.
type DesktopFrame struct {
	DesktopFrameHeader
	Data []byte
}

// DesktopAck acknowledges receipt/decode of a frame so the sender paces frames
// without building latency queues (Apple Screen Sharing style).
type DesktopAck struct {
	Seq        uint64 `json:"seq"`
	QueueDepth int    `json:"queue_depth,omitempty"`
}

// DesktopAbsMax is the top of a remote pointer's X and Y. It matches
// kernel/input.AbsMax, which is how an Absolute event is scaled onto the screen.
const DesktopAbsMax = 32767

// DesktopInput delivers pointer, wheel, keyboard, or resize events to the remote host.
type DesktopInput struct {
	Kind    string  `json:"kind"` // "move", "button", "wheel", "key", "resize"
	X       float32 `json:"x,omitempty"`
	Y       float32 `json:"y,omitempty"`
	DX      float32 `json:"dx,omitempty"`
	DY      float32 `json:"dy,omitempty"`
	Button  uint8   `json:"button,omitempty"`
	Down    bool    `json:"down,omitempty"`
	KeyCode uint16  `json:"key_code,omitempty"`
	Mods    byte    `json:"mods,omitempty"`
	Width   int     `json:"width,omitempty"`
	Height  int     `json:"height,omitempty"`
	Scale   float32 `json:"scale,omitempty"`
	Program bool    `json:"program,omitempty"` // a program's; the server sets it for all of a stream whose config says so
}

// WriteDesktopJSON writes a DesktopMsgConfig, DesktopMsgAck, or DesktopMsgInput message.
func WriteDesktopJSON(w io.Writer, kind DesktopMsgKind, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > MaxJSONFrame {
		return fmt.Errorf("gooutside: desktop json %d bytes over limit", len(b))
	}
	var hdr [5]byte
	hdr[0] = byte(kind)
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(b)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// WriteDesktopFrame writes a DesktopMsgFrame message ([kind][jsonLen][json][data]).
func WriteDesktopFrame(w io.Writer, f DesktopFrame) error {
	f.DataLen = len(f.Data)
	if f.DataLen > MaxDesktopFrameBytes {
		return fmt.Errorf("gooutside: desktop frame %d bytes over limit", f.DataLen)
	}
	meta, err := json.Marshal(f.DesktopFrameHeader)
	if err != nil {
		return err
	}
	if len(meta) > MaxJSONFrame {
		return fmt.Errorf("gooutside: desktop frame meta %d bytes over limit", len(meta))
	}
	var hdr [5]byte
	hdr[0] = byte(DesktopMsgFrame)
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(meta)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if _, err := w.Write(meta); err != nil {
		return err
	}
	if len(f.Data) > 0 {
		if _, err := w.Write(f.Data); err != nil {
			return err
		}
	}
	return nil
}

// ReadDesktopMsg reads the next message from a StreamDesktop stream.
// Exactly one of cfg, frame, ack, or input is non-nil on success.
func ReadDesktopMsg(r io.Reader) (kind DesktopMsgKind, cfg *DesktopConfig, frame *DesktopFrame, ack *DesktopAck, input *DesktopInput, err error) {
	var hdr [5]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, nil, nil, nil, err
	}
	kind = DesktopMsgKind(hdr[0])
	n := binary.BigEndian.Uint32(hdr[1:5])
	if n > MaxJSONFrame {
		return 0, nil, nil, nil, nil, fmt.Errorf("gooutside: desktop msg header %d exceeds limit", n)
	}
	meta := make([]byte, n)
	if _, err = io.ReadFull(r, meta); err != nil {
		return 0, nil, nil, nil, nil, err
	}
	switch kind {
	case DesktopMsgConfig:
		var v DesktopConfig
		if err = json.Unmarshal(meta, &v); err != nil {
			return 0, nil, nil, nil, nil, err
		}
		return kind, &v, nil, nil, nil, nil
	case DesktopMsgFrame:
		var fh DesktopFrameHeader
		if err = json.Unmarshal(meta, &fh); err != nil {
			return 0, nil, nil, nil, nil, err
		}
		if fh.DataLen < 0 || fh.DataLen > MaxDesktopFrameBytes {
			return 0, nil, nil, nil, nil, fmt.Errorf("gooutside: invalid desktop frame len %d", fh.DataLen)
		}
		data := make([]byte, fh.DataLen)
		if fh.DataLen > 0 {
			if _, err = io.ReadFull(r, data); err != nil {
				return 0, nil, nil, nil, nil, err
			}
		}
		return kind, nil, &DesktopFrame{DesktopFrameHeader: fh, Data: data}, nil, nil, nil
	case DesktopMsgAck:
		var v DesktopAck
		if err = json.Unmarshal(meta, &v); err != nil {
			return 0, nil, nil, nil, nil, err
		}
		return kind, nil, nil, &v, nil, nil
	case DesktopMsgInput:
		var v DesktopInput
		if err = json.Unmarshal(meta, &v); err != nil {
			return 0, nil, nil, nil, nil, err
		}
		return kind, nil, nil, nil, &v, nil
	default:
		return 0, nil, nil, nil, nil, fmt.Errorf("gooutside: unknown desktop msg kind %d", kind)
	}
}

// ServeDesktopFrames runs a paced StreamDesktop server loop: it reads initial
// DesktopConfig and subsequent DesktopAck / DesktopInput messages while pushing
// dirty/paced JPEG frames from captureFrame (bounded by acks so latency stays <2 frames).
func ServeDesktopFrames(ctx context.Context, st Stream, spawn SpawnFunc, captureFrame func(context.Context) []byte, onInput func(DesktopInput)) error {
	if captureFrame == nil {
		return errors.New("gooutside: desktop capture unavailable")
	}
	if spawn == nil {
		spawn = defaultSpawn
	}

	kind, cfg, _, _, _, err := ReadDesktopMsg(st)
	if err != nil {
		return err
	}
	if kind != DesktopMsgConfig || cfg == nil {
		return errors.New("gooutside: expected initial DesktopConfig")
	}
	fps := cfg.MaxFPS
	if fps <= 0 || fps > 120 {
		fps = 30
	}

	var ackMu sync.Mutex
	var lastAck uint64
	ackNotify := make(chan struct{}, 1)
	readDone := make(chan error, 1)

	if !spawn(func(_ context.Context) {
		defer close(readDone)
		for {
			k, _, _, ack, inp, rerr := ReadDesktopMsg(st)
			if rerr != nil {
				readDone <- rerr
				return
			}
			switch k {
			case DesktopMsgAck:
				if ack != nil {
					ackMu.Lock()
					if ack.Seq > lastAck {
						lastAck = ack.Seq
					}
					ackMu.Unlock()
					select {
					case ackNotify <- struct{}{}:
					default:
					}
				}
			case DesktopMsgInput:
				if inp != nil && onInput != nil {
					inp.Program = inp.Program || cfg.Program
					onInput(*inp)
				}
			}
		}
	}) {
		return errors.New("gooutside: process shutting down")
	}

	interval := time.Second / time.Duration(fps)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var seq uint64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case rerr := <-readDone:
			return rerr
		case <-ticker.C:
			ackMu.Lock()
			inFlight := seq - lastAck
			ackMu.Unlock()
			if inFlight >= 2 {
				select {
				case <-ackNotify:
				case <-ctx.Done():
					return ctx.Err()
				case rerr := <-readDone:
					return rerr
				case <-time.After(100 * time.Millisecond):
				}
			}
			data := captureFrame(ctx)
			if len(data) == 0 {
				continue
			}
			seq++
			if err := WriteDesktopFrame(st, DesktopFrame{
				DesktopFrameHeader: DesktopFrameHeader{
					Seq:         seq,
					TimestampNs: time.Now().UnixNano(),
					Codec:       "jpeg",
					KeyFrame:    seq == 1,
					DataLen:     len(data),
				},
				Data: data,
			}); err != nil {
				return err
			}
		}
	}
}

// OpenDesktopStream opens a persistent StreamDesktop session and sends the initial DesktopConfig.
func (c *Client) OpenDesktopStream(ctx context.Context, cfg DesktopConfig) (Stream, error) {
	st, err := c.sess.OpenStream(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := st.Write([]byte{StreamDesktop}); err != nil {
		_ = st.Close()
		return nil, err
	}
	if err := WriteDesktopJSON(st, DesktopMsgConfig, cfg); err != nil {
		_ = st.Close()
		return nil, err
	}
	return st, nil
}
