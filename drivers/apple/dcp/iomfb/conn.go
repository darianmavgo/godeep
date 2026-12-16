package iomfb

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Handler answers one callback: in is the firmware's input, out (already
// zeroed) is where the answer goes. It runs on the Conn's goroutine and may
// make calls of its own (c.Call); the callback is acknowledged when it
// returns.
type Handler func(ctx context.Context, c *Conn, in, out []byte)

// Conn is the AP's side of IOMFB. One goroutine owns it: the one running
// Serve. Others hand it work with Do.
type Conn struct {
	shm  []byte
	send func(context.Context, uint64) error
	recv <-chan uint64
	logf func(string, ...any)

	handlers map[int]Handler
	stack    [8][]int // per context: the end offset of each packet in flight
	unknown  map[int]bool
	work     chan func(context.Context)
	inited   chan struct{}
	initOnce sync.Once
	dead     error
	slowest  time.Duration

	// CallTimeout bounds each call (Linux waits up to 8.5 s for a modeset).
	CallTimeout time.Duration

	mu    sync.Mutex
	stats Stats
}

// Stats counts traffic, for lsdev.
type Stats struct {
	Calls, Callbacks, Acks, Unknown int
	LastCall, LastCallback          string
	Slowest                         time.Duration // longest the firmware waited for a callback's answer
	SlowestCallback                 string
	Err                             error
}

// New makes a Conn over the shared buffer (ShmemSize bytes, already handed
// to the firmware with SET_SHMEM by the caller) and endpoint 0x37's
// channels.
func New(shm []byte, send func(context.Context, uint64) error, recv <-chan uint64, logf func(string, ...any)) *Conn {
	return &Conn{shm: shm, send: send, recv: recv, logf: logf,
		handlers: map[int]Handler{}, unknown: map[int]bool{},
		work: make(chan func(context.Context)), inited: make(chan struct{}),
		CallTimeout: 10 * time.Second}
}

// Handle sets the handler for callback id (before Serve).
func (c *Conn) Handle(id int, h Handler) { c.handlers[id] = h }

// Initialized is closed when the firmware reports IOMFB initialized.
func (c *Conn) Initialized() <-chan struct{} { return c.inited }

// Stats returns a copy of the counters.
func (c *Conn) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

func (c *Conn) count(f func(*Stats)) {
	c.mu.Lock()
	f(&c.stats)
	c.mu.Unlock()
}

// Serve owns the endpoint until ctx ends or the protocol breaks: it answers
// callbacks that arrive on their own (async, hotplug, swap complete) and
// runs work from Do.
func (c *Conn) Serve(ctx context.Context) error {
	for {
		if c.dead != nil {
			return c.dead
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case v := <-c.recv:
			if err := c.dispatch(ctx, v, -1); err != nil && !errors.Is(err, errAck) {
				c.fail(err)
			}
		case f := <-c.work:
			f(ctx)
		}
	}
}

// Do runs f on the Conn's goroutine and waits for it.
func (c *Conn) Do(ctx context.Context, f func(ctx context.Context) error) error {
	done := make(chan error, 1)
	select {
	case c.work <- func(sctx context.Context) {
		ctx, cancel := mergeCancel(ctx, sctx)
		defer cancel()
		done <- f(ctx)
	}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// mergeCancel is a context that ends when either does.
func mergeCancel(a, b context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(a)
	stop := context.AfterFunc(b, cancel)
	return ctx, func() { stop(); cancel() }
}

func (c *Conn) fail(err error) {
	if c.dead == nil {
		c.dead = err
		c.count(func(s *Stats) { s.Err = err })
		c.logf("iomfb: %v", err)
	}
}

// errAck is dispatch's way of saying "that was the ack for context want".
var errAck = errors.New("ack")

// Call makes a call into the firmware and waits for its ack, answering any
// callbacks that come first. It returns a copy of the call's output.
func (c *Conn) Call(ctx context.Context, m Method, in []byte) ([]byte, error) {
	if c.dead != nil {
		return nil, c.dead
	}
	if len(in) != m.In {
		return nil, fmt.Errorf("iomfb: %s: %d bytes of input, want %d", m.Name, len(in), m.In)
	}
	ctxID := CtxCmd
	if len(c.stack[CtxCmd]) > 0 {
		ctxID = CtxCB // a call made while a callback is being answered
	}
	start := 0
	if s := c.stack[ctxID]; len(s) > 0 {
		start = s[len(s)-1]
	}
	tx, _ := TxOffset(ctxID)
	length := headerSize + m.In + m.Out
	base := tx + start
	if start > 0xffff || base+length > len(c.shm) || start+align(length) > 0x8000 {
		return nil, fmt.Errorf("iomfb: %s: no room at %#x (%d bytes)", m.Name, base, length)
	}
	p := c.shm[base : base+length]
	PutHeader(p, m.Tag, m.In, m.Out)
	copy(p[headerSize:], in)
	clear(p[headerSize+m.In:])
	c.stack[ctxID] = append(c.stack[ctxID], start+align(length))
	c.count(func(s *Stats) { s.Calls++; s.LastCall = m.Tag + " " + m.Name })
	if err := c.send(ctx, Msg(ctxID, uint32(length), uint16(start))); err != nil {
		c.pop(ctxID)
		return nil, fmt.Errorf("iomfb: %s: %w", m.Name, err)
	}
	tctx, cancel := context.WithTimeout(ctx, c.CallTimeout)
	defer cancel()
	for {
		select {
		case <-tctx.Done():
			err := fmt.Errorf("iomfb: %s (%s) got no answer: %w", m.Tag, m.Name, tctx.Err())
			c.fail(err) // the stacks no longer match the firmware's
			return nil, err
		case v := <-c.recv:
			err := c.dispatch(ctx, v, int(ctxID))
			if errors.Is(err, errAck) {
				out := make([]byte, m.Out)
				copy(out, c.shm[base+headerSize+m.In:base+length])
				return out, nil
			}
			if err != nil {
				c.fail(err)
				return nil, err
			}
			if c.dead != nil {
				return nil, c.dead
			}
		}
	}
}

func (c *Conn) pop(ctxID Context) {
	if s := c.stack[ctxID]; len(s) > 0 {
		c.stack[ctxID] = s[:len(s)-1]
	}
}

// dispatch handles one mailbox word. It returns errAck when the word is
// the ack for context want (a call in flight there).
func (c *Conn) dispatch(ctx context.Context, v uint64, want int) error {
	w := Decode(v)
	switch w.Type {
	case TypeInitialized:
		c.initOnce.Do(func() { close(c.inited) })
		c.logf("iomfb: firmware initialized")
		return nil
	case TypeMsg:
	default:
		c.logf("iomfb: ignoring message %#x (%s)", v, w)
		return nil
	}
	if int(w.Ctx) >= len(c.stack) {
		return fmt.Errorf("iomfb: message on context %d", w.Ctx)
	}
	if w.Ack {
		c.count(func(s *Stats) { s.Acks++ })
		if len(c.stack[w.Ctx]) == 0 {
			c.logf("iomfb: ack on %s with nothing in flight", w.Ctx)
			return nil
		}
		c.pop(w.Ctx)
		if int(w.Ctx) == want {
			return errAck
		}
		c.logf("iomfb: ack on %s while waiting on %s", w.Ctx, Context(want))
		return nil
	}
	return c.callback(ctx, w)
}

// callback answers one callback from the firmware.
func (c *Conn) callback(ctx context.Context, w Word) error {
	rx, ok := RxOffset(w.Ctx)
	if !ok {
		return fmt.Errorf("iomfb: callback on context %s", w.Ctx)
	}
	base := rx + int(w.Offset)
	if base+headerSize > len(c.shm) || int(w.Length) < headerSize || base+int(w.Length) > len(c.shm) {
		return fmt.Errorf("iomfb: callback at %#x+%#x outside the shared buffer", base, w.Length)
	}
	tag, inLen, outLen := Header(c.shm[base:])
	if headerSize+inLen+outLen > int(w.Length) || inLen < 0 || outLen < 0 {
		return fmt.Errorf("iomfb: callback %s: in %d + out %d past its length %d", tag, inLen, outLen, w.Length)
	}
	in := c.shm[base+headerSize : base+headerSize+inLen]
	out := c.shm[base+headerSize+inLen : base+headerSize+inLen+outLen]
	clear(out)
	id := CallbackID(tag)
	c.stack[w.Ctx] = append(c.stack[w.Ctx], int(w.Offset)+align(int(w.Length)))
	name := CallbackNames[id]
	c.count(func(s *Stats) { s.Callbacks++; s.LastCallback = tag + " " + name })
	t0 := time.Now()
	if h := c.handlers[id]; h != nil {
		h(ctx, c, in, out)
	} else {
		c.count(func(s *Stats) { s.Unknown++ })
		if !c.unknown[id] {
			c.unknown[id] = true
			c.logf("iomfb: unanswered callback %s (%s, in %d, out %d): acked with zeroes", tag, name, inLen, outLen)
		}
	}
	if c.dead != nil {
		return c.dead
	}
	c.pop(w.Ctx)
	err := c.send(ctx, Ack(w.Ctx))
	// Nested calls count: D120 makes six of its own before it answers.
	if d := time.Since(t0); d > c.slowest {
		c.slowest = d
		c.count(func(s *Stats) { s.Slowest, s.SlowestCallback = d, tag+" "+name })
	}
	return err
}
