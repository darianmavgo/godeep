package hostipc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"

	"google.golang.org/protobuf/proto"
)

// SpawnFunc launches a supervised goroutine (such as proc.Proc.Go) and reports
// whether the process is still alive to run it.
type SpawnFunc func(fn func(context.Context)) bool

// Stream gives a server handler access to bidirectional FrameData, FrameResize,
// and cooperative cancellation for one client-initiated StreamID.
type Stream struct {
	ID      uint32
	in      chan []byte
	resizes chan TermSize
	w       *connWriter
	closed  atomic.Bool
}

// WriteData sends a FrameData chunk to the client on this stream.
func (s *Stream) WriteData(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	return s.w.write(Frame{StreamID: s.ID, Kind: FrameData, Payload: p})
}

// WriteMessage sends one protobuf message as a single FrameData payload.
func (s *Stream) WriteMessage(m proto.Message) error {
	b, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	return s.WriteData(b)
}

// Write implements io.Writer by forwarding chunks as FrameData.
func (s *Stream) Write(p []byte) (int, error) {
	// Chunk large writes to stay under MaxFrameSize.
	total := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > MaxFrameSize {
			chunk = chunk[:MaxFrameSize]
		}
		if err := s.WriteData(chunk); err != nil {
			return total, err
		}
		total += len(chunk)
		p = p[len(chunk):]
	}
	return total, nil
}

// SendResponse sends a FrameResponse on this stream. result is nil or a
// protobuf message; its bytes are ResponseHeader.Result.
func (s *Stream) SendResponse(ok bool, result proto.Message, errMsg string) error {
	var raw []byte
	if result != nil {
		b, err := proto.Marshal(result)
		if err != nil {
			return err
		}
		raw = b
	}
	payload, err := proto.Marshal(&ResponseHeader{Ok: ok, Result: raw, Error: errMsg})
	if err != nil {
		return err
	}
	return s.w.write(Frame{StreamID: s.ID, Kind: FrameResponse, Payload: payload})
}

// SendClose notifies the client that no more FrameData will be sent on this stream.
func (s *Stream) SendClose() error {
	return s.w.write(Frame{StreamID: s.ID, Kind: FrameClose})
}

// Input returns incoming client FrameData payloads until client FrameClose or cancellation.
func (s *Stream) Input() <-chan []byte { return s.in }

// TermSize is a decoded FrameResize. Cols and Rows are copied out of the
// protobuf message so the value can move on a channel.
type TermSize struct {
	Cols int
	Rows int
}

// Resizes returns incoming client FrameResize events.
func (s *Stream) Resizes() <-chan TermSize { return s.resizes }

func (s *Stream) closeInput() {
	if s.closed.CompareAndSwap(false, true) {
		close(s.in)
	}
}

// Handler processes one multiplexed request/stream. params is the protobuf
// encoding of that method's parameter message (empty when it takes none).
// A successful result must be a proto.Message or nil. Return
// ErrAlreadyResponded, with a nil error, when the handler already sent its
// own FrameResponse.
type Handler func(ctx context.Context, method string, params []byte, st *Stream) (any, error)

type connWriter struct {
	mu   sync.Mutex
	conn net.Conn
}

func (w *connWriter) write(f Frame) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var buf bytes.Buffer
	buf.Grow(frameHeaderLen + len(f.Payload))
	if err := WriteFrame(&buf, f); err != nil {
		return err
	}
	_, err := w.conn.Write(buf.Bytes())
	return err
}

type activeStream struct {
	st     *Stream
	cancel context.CancelFunc
}

// Serve accepts connections on ln until ctx is canceled, dispatching requests
// to h via spawn (proc.Proc.Go).
func Serve(ctx context.Context, ln net.Listener, spawn SpawnFunc, h Handler) error {
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()

	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		if !spawn(func(cctx context.Context) {
			ServeConn(cctx, c, spawn, h)
		}) {
			_ = c.Close()
			return nil
		}
	}
}

// ServeConn serves a single framed IPC connection until EOF or ctx cancellation.
func ServeConn(ctx context.Context, conn net.Conn, spawn SpawnFunc, h Handler) {
	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()
	stop := context.AfterFunc(connCtx, func() { _ = conn.Close() })
	defer stop()

	cw := &connWriter{conn: conn}
	var mu sync.Mutex
	streams := map[uint32]*activeStream{}

	defer func() {
		mu.Lock()
		for _, as := range streams {
			as.cancel()
			as.st.closeInput()
		}
		streams = map[uint32]*activeStream{}
		mu.Unlock()
		_ = conn.Close()
	}()

	for {
		f, err := ReadFrame(conn)
		if err != nil {
			return
		}
		switch f.Kind {
		case FrameRequest:
			var req RequestHeader
			if err := proto.Unmarshal(f.Payload, &req); err != nil {
				st := &Stream{ID: f.StreamID, w: cw}
				_ = st.SendResponse(false, nil, fmt.Sprintf("invalid request protobuf: %v", err))
				continue
			}
			sctx, scancel := context.WithCancel(connCtx)
			st := &Stream{
				ID:      f.StreamID,
				in:      make(chan []byte, 64),
				resizes: make(chan TermSize, 8),
				w:       cw,
			}
			as := &activeStream{st: st, cancel: scancel}
			mu.Lock()
			if prev, exists := streams[f.StreamID]; exists {
				prev.cancel()
				prev.st.closeInput()
			}
			streams[f.StreamID] = as
			mu.Unlock()

			ok := spawn(func(_ context.Context) {
				defer func() {
					scancel()
					mu.Lock()
					if streams[f.StreamID] == as {
						delete(streams, f.StreamID)
					}
					mu.Unlock()
				}()
				res, herr := h(sctx, req.Method, req.Params, st)
				if herr != nil {
					_ = st.SendResponse(false, nil, herr.Error())
				} else if res != ErrAlreadyResponded {
					msg, _ := res.(proto.Message)
					if res != nil && msg == nil {
						_ = st.SendResponse(false, nil, fmt.Sprintf("internal: %T is not a protobuf message", res))
					} else {
						_ = st.SendResponse(true, msg, "")
					}
				}
			})
			if !ok {
				scancel()
				mu.Lock()
				delete(streams, f.StreamID)
				mu.Unlock()
				return
			}

		case FrameData:
			mu.Lock()
			as := streams[f.StreamID]
			mu.Unlock()
			if as != nil && !as.st.closed.Load() {
				select {
				case as.st.in <- f.Payload:
				case <-connCtx.Done():
					return
				}
			}

		case FrameResize:
			mu.Lock()
			as := streams[f.StreamID]
			mu.Unlock()
			if as != nil {
				var rp ResizePayload
				if proto.Unmarshal(f.Payload, &rp) == nil {
					select {
					case as.st.resizes <- TermSize{Cols: int(rp.Cols), Rows: int(rp.Rows)}:
					default:
					}
				}
			}

		case FrameClose:
			mu.Lock()
			as := streams[f.StreamID]
			mu.Unlock()
			if as != nil {
				as.st.closeInput()
			}

		case FrameCancel:
			mu.Lock()
			as := streams[f.StreamID]
			delete(streams, f.StreamID)
			mu.Unlock()
			if as != nil {
				as.cancel()
				as.st.closeInput()
			}
		}
	}
}

// ErrAlreadyResponded may be returned as the result (with nil error) by a
// streaming handler (such as tty.open or telemetry.subscribe) that already
// sent its own FrameResponse header before streaming FrameData.
var ErrAlreadyResponded = errors.New("already responded")

// UIHub coordinates foreground/navigation notifications between a system tray
// loop and any connected native UI window(s) listening on "ui.listen".
type UIHub struct {
	mu   sync.Mutex
	subs map[chan *UIEvent]struct{}
}

func NewUIHub() *UIHub {
	return &UIHub{subs: map[chan *UIEvent]struct{}{}}
}

// Subscribe registers a UI event listener until ctx ends.
func (h *UIHub) Subscribe(ctx context.Context) <-chan *UIEvent {
	ch := make(chan *UIEvent, 16)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	context.AfterFunc(ctx, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	})
	return ch
}

// Connected reports whether at least one UI window is actively subscribed.
func (h *UIHub) Connected() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs) > 0
}

// Notify broadcasts ev to connected UI windows and returns true if at least
// one connected UI received it (so the tray knows whether to spawn a new UI).
func (h *UIHub) Notify(ev *UIEvent) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	sent := false
	for ch := range h.subs {
		select {
		case ch <- ev:
			sent = true
		default:
			sent = true
		}
	}
	return sent
}

// Client is a Go IPC client (used by CLI helpers, secondary UI instance handoff, and tests).
type Client struct {
	conn   net.Conn
	w      *connWriter
	nextID atomic.Uint32
	done   chan struct{}

	mu      sync.Mutex
	pending map[uint32]*clientStream
}

type clientStream struct {
	respCh chan *ResponseHeader
	dataCh chan []byte
	closed atomic.Bool
}

func (cs *clientStream) closeData() {
	if cs.closed.CompareAndSwap(false, true) {
		close(cs.dataCh)
	}
}

// NewClient wraps an established net.Conn using spawn to run its read demux loop.
func NewClient(conn net.Conn, spawn SpawnFunc) *Client {
	c := &Client{
		conn:    conn,
		w:       &connWriter{conn: conn},
		done:    make(chan struct{}),
		pending: map[uint32]*clientStream{},
	}
	c.nextID.Store(1)
	spawn(func(_ context.Context) {
		c.readLoop()
	})
	return c
}

func (c *Client) Close() error {
	return c.conn.Close()
}

func (c *Client) allocID() uint32 {
	for {
		cur := c.nextID.Load()
		next := cur + 2
		if c.nextID.CompareAndSwap(cur, next) {
			return cur
		}
	}
}

func (c *Client) readLoop() {
	defer func() {
		close(c.done)
		c.mu.Lock()
		for _, cs := range c.pending {
			cs.closeData()
		}
		c.pending = map[uint32]*clientStream{}
		c.mu.Unlock()
	}()
	for {
		f, err := ReadFrame(c.conn)
		if err != nil {
			return
		}
		c.mu.Lock()
		cs := c.pending[f.StreamID]
		c.mu.Unlock()
		if cs == nil {
			continue
		}
		switch f.Kind {
		case FrameResponse:
			rh := &ResponseHeader{}
			if err := proto.Unmarshal(f.Payload, rh); err != nil {
				rh = &ResponseHeader{Ok: false, Error: err.Error()}
			}
			select {
			case cs.respCh <- rh:
			default:
			}
		case FrameData:
			if !cs.closed.Load() {
				select {
				case cs.dataCh <- f.Payload:
				case <-c.done:
					return
				}
			}
		case FrameClose:
			cs.closeData()
		}
	}
}

// Call performs a unary RPC. params and out are protobuf messages; out may be nil.
func (c *Client) Call(ctx context.Context, method string, params proto.Message, out proto.Message) error {
	_, rh, err := c.open(ctx, method, params, false)
	if err != nil {
		return err
	}
	if !rh.Ok {
		if rh.Error == "" {
			return errors.New("hostipc: call failed")
		}
		return errors.New(rh.Error)
	}
	if out != nil && len(rh.Result) > 0 {
		return proto.Unmarshal(rh.Result, out)
	}
	return nil
}

// OpenStream starts a streaming or bidirectional RPC and returns the stream ID,
// incoming FrameData channel, initial/final response channel, and write helpers.
func (c *Client) OpenStream(ctx context.Context, method string, params proto.Message) (id uint32, data <-chan []byte, resp <-chan *ResponseHeader, err error) {
	id = c.allocID()
	var raw []byte
	if params != nil {
		b, merr := proto.Marshal(params)
		if merr != nil {
			return 0, nil, nil, merr
		}
		raw = b
	}
	payload, err := proto.Marshal(&RequestHeader{Method: method, Params: raw})
	if err != nil {
		return 0, nil, nil, err
	}
	cs := &clientStream{
		respCh: make(chan *ResponseHeader, 2),
		dataCh: make(chan []byte, 128),
	}
	c.mu.Lock()
	c.pending[id] = cs
	c.mu.Unlock()

	context.AfterFunc(ctx, func() {
		_ = c.w.write(Frame{StreamID: id, Kind: FrameCancel})
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		cs.closeData()
	})

	if err := c.w.write(Frame{StreamID: id, Kind: FrameRequest, Payload: payload}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		cs.closeData()
		return 0, nil, nil, err
	}
	return id, cs.dataCh, cs.respCh, nil
}

func (c *Client) SendData(id uint32, p []byte) error {
	return c.w.write(Frame{StreamID: id, Kind: FrameData, Payload: p})
}

func (c *Client) SendResize(id uint32, cols, rows int) error {
	b, err := proto.Marshal(&ResizePayload{Cols: int32(cols), Rows: int32(rows)})
	if err != nil {
		return err
	}
	return c.w.write(Frame{StreamID: id, Kind: FrameResize, Payload: b})
}

func (c *Client) SendClose(id uint32) error {
	return c.w.write(Frame{StreamID: id, Kind: FrameClose})
}

func (c *Client) open(ctx context.Context, method string, params proto.Message, keep bool) (uint32, *ResponseHeader, error) {
	id, _, respCh, err := c.OpenStream(ctx, method, params)
	if err != nil {
		return 0, nil, err
	}
	if !keep {
		defer func() {
			c.mu.Lock()
			if cs := c.pending[id]; cs != nil {
				delete(c.pending, id)
				cs.closeData()
			}
			c.mu.Unlock()
		}()
	}
	select {
	case rh := <-respCh:
		return id, rh, nil
	case <-c.done:
		return 0, nil, ErrClosed
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}
