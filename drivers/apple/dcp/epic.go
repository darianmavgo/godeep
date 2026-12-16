package dcp

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"godeep/drivers/apple/afk"
	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/dcp/iomfb"
	"godeep/kernel/dma"
	"godeep/kernel/proc"
	"godeep/kernel/rtkit"
)

// EPIC on the DCP: the messages in an AFK endpoint's rings (Asahi's afk.c).
// The firmware announces services, each on a channel. Either side calls the
// other: the AP's calls carry the bus addresses of a request and a reply
// buffer, the firmware's are answered in the ring.
const (
	epicNotify    = 0 // entry kinds
	epicCommand   = 3
	epicReply     = 4
	epicNotifyAck = 8

	epicCatReport  = 0x00
	epicCatNotify  = 0x10
	epicCatReply   = 0x20
	epicCatCommand = 0x30

	epicAnnounce   = 0x30 // subtypes
	epicTeardown   = 0x32
	epicStdService = 0xc0

	epicHeader      = 40 // epic_hdr (16) and epic_sub_hdr (24)
	epicCmdSize     = 30
	epicCallHeader  = 64 // a service call's header, AP to firmware
	epicAPCallHead  = 68 // and firmware to AP
	epicCallMagic   = 0x69706378
	epicNameSize    = 32
	epicMaxCalls    = 16
	epicCallTimeout = 2 * time.Second
)

var le = binary.LittleEndian

type epicMsg struct {
	category uint8
	subtype  uint16
	tag      uint16
	data     []byte
}

func (m epicMsg) encode(seq uint16) []byte {
	b := make([]byte, epicHeader+len(m.data))
	b[0] = 2
	le.PutUint16(b[1:], seq)
	le.PutUint32(b[16:], uint32(len(m.data)))
	b[20], b[21] = 4, m.category
	le.PutUint16(b[22:], m.subtype)
	le.PutUint16(b[32:], m.tag)
	if m.category == epicCatReply {
		le.PutUint32(b[36:], uint32(len(m.data)-4))
	}
	copy(b[epicHeader:], m.data)
	return b
}

func decodeEPIC(b []byte) (epicMsg, error) {
	if len(b) < epicHeader {
		return epicMsg{}, fmt.Errorf("EPIC message of %d bytes", len(b))
	}
	return epicMsg{category: b[21], subtype: le.Uint16(b[22:]), tag: le.Uint16(b[32:]), data: b[epicHeader:]}, nil
}

// epicService is one announced service.
type epicService struct {
	Channel     uint32
	Name, Class string
	Unit        int64
	gone        bool
	serial      int // counts the endpoint's announcements: a channel can be announced again
}

// parseAnnounce reads a service announcement: its name, then (firmware 13)
// a property dictionary with the class and unit.
func parseAnnounce(channel uint32, b []byte) (epicService, error) {
	s := epicService{Channel: channel, Unit: -1}
	if len(b) < epicNameSize {
		return s, fmt.Errorf("service announcement of %d bytes", len(b))
	}
	s.Name = cstring(b[:epicNameSize])
	s.Class = s.Name
	props := b[epicNameSize:]
	if len(props) <= 36 {
		return s, nil
	}
	v, err := iomfb.ParseDict(props)
	if err != nil {
		return s, fmt.Errorf("service %s: %w", s.Name, err)
	}
	m, _ := v.(map[string]iomfb.Value)
	if n, ok := m["EPICName"].(string); ok {
		s.Name = n
	}
	if c, ok := m["EPICProviderClass"].(string); ok {
		s.Class = c
	}
	if u, ok := m["EPICUnit"].(int64); ok {
		s.Unit = u
	}
	return s, nil
}

// serviceCall is the request of a call to a firmware service: the header
// and n bytes of arguments, data first.
func serviceCall(group uint16, command uint32, data []byte, n int) []byte {
	b := make([]byte, epicCallHeader+max(n, len(data)))
	le.PutUint16(b[2:], group)
	le.PutUint32(b[4:], command)
	le.PutUint32(b[8:], uint32(len(b)-epicCallHeader))
	le.PutUint32(b[12:], epicCallMagic)
	copy(b[epicCallHeader:], data)
	return b
}

// serviceReply checks a reply buffer against its call and returns the data.
func serviceReply(b []byte, group uint16, command uint32) ([]byte, error) {
	if len(b) < epicCallHeader || le.Uint32(b[12:]) != epicCallMagic || le.Uint16(b[2:]) != group || le.Uint32(b[4:]) != command {
		return nil, fmt.Errorf("reply to call %d/%d isn't one (% x)", group, command, b[:min(len(b), 16)])
	}
	n := min(int(le.Uint32(b[8:])), len(b)-epicCallHeader)
	return b[epicCallHeader : epicCallHeader+n], nil
}

type epicCall struct {
	channel uint32
	in, out *dma.Buffer
	n       int // bytes in each
	done    chan epicResult
}

type epicResult struct {
	code uint32
	data []byte
	err  error
}

// epicEndpoint is one AFK endpoint. run owns the rings and the calls in
// flight; mu guards the list of services.
type epicEndpoint struct {
	id    uint8
	alloc *dma.Allocator
	logf  func(string, ...any)
	send  func(context.Context, uint64) error
	recv  <-chan uint64
	// answer handles a call from the firmware, on run's goroutine: the
	// reply has the request's size. nil: the call stays unanswered.
	answer func(s epicService, group uint16, call uint32, req []byte) []byte

	buf            *dma.Buffer
	rx, tx         afk.Ring
	haveRX, haveTX bool
	born           time.Time
	received       int // data messages
	seq            uint16
	tags           uint8
	pending        [epicMaxCalls]*epicCall
	tagOf          [epicMaxCalls]uint16

	calls   chan *epicCall
	started chan struct{}

	mu       sync.Mutex
	services []epicService
	changed  chan struct{}
	seen     []string // the first things that happened, for errors
}

// note logs what happened on the endpoint and keeps it for Service's error.
func (e *epicEndpoint) note(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	e.logf("endpoint %#x: %s", e.id, s)
	e.mu.Lock()
	if len(e.seen) < 12 {
		e.seen = append(e.seen, s)
	}
	e.mu.Unlock()
}

// startEPIC starts an endpoint and waits for its rings (Linux's afk_start).
func startEPIC(ctx context.Context, p *proc.Proc, rk *rtkit.RTKit, alloc *dma.Allocator, id uint8, logf func(string, ...any),
	answer func(epicService, uint16, uint32, []byte) []byte) (*epicEndpoint, error) {
	recv, send, err := rk.Endpoint(ctx, id)
	if err != nil {
		return nil, err
	}
	e := &epicEndpoint{id: id, alloc: alloc, logf: logf, send: send, recv: recv, answer: answer, born: time.Now(),
		calls: make(chan *epicCall), started: make(chan struct{}), changed: make(chan struct{})}
	p.Go(func(ctx context.Context) {
		if err := e.run(ctx); err != nil && ctx.Err() == nil {
			e.note("stopped: %v", err)
		}
	})
	if err := send(ctx, afk.Message(afk.OpInit, 0)); err != nil {
		return nil, err
	}
	select {
	case <-e.started:
		return e, nil
	case <-time.After(time.Second):
		return nil, fmt.Errorf("endpoint %#x: its rings never started", id)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *epicEndpoint) run(ctx context.Context) (err error) {
	defer func() {
		for _, c := range e.pending {
			if c != nil {
				c.done <- epicResult{err: fmt.Errorf("endpoint %#x stopped", e.id)}
			}
		}
	}()
	for {
		select {
		case v := <-e.recv:
			if err := e.handle(ctx, v); err != nil {
				return err
			}
		case c := <-e.calls:
			if err := e.start(ctx, c); err != nil {
				c.done <- epicResult{err: err}
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (e *epicEndpoint) handle(ctx context.Context, v uint64) error {
	switch op := afk.Opcode(v); op {
	case afk.OpGetBuf:
		if e.buf != nil {
			return errors.New("a second buffer request")
		}
		b, err := e.alloc.Alloc(afk.BufSize(v), dart.PageSize)
		if err != nil {
			return err
		}
		clear(b.Bytes)
		e.buf = b
		return e.send(ctx, afk.Message(afk.OpGetBufAck, b.Bus))
	case afk.OpInitTX, afk.OpInitRX:
		if e.buf == nil {
			return errors.New("a ring before its buffer")
		}
		off, total := afk.RingPlace(v)
		if off+4 > len(e.buf.Bytes) {
			return fmt.Errorf("ring at %#x of %#x", off, len(e.buf.Bytes))
		}
		r, err := afk.NewRing(off, total, int(e.buf.Load32(off)), len(e.buf.Bytes))
		if err != nil {
			return err
		}
		if op == afk.OpInitTX {
			e.tx, e.haveTX = r, true
		} else {
			e.rx, e.haveRX = r, true
		}
		if e.haveTX && e.haveRX {
			return e.send(ctx, afk.Message(afk.OpStart, 0))
		}
	case afk.OpStartAck:
		select {
		case <-e.started:
		default:
			close(e.started)
		}
	case afk.OpRecv:
		if e.received++; e.received == 1 {
			e.note("first data, after %v", time.Since(e.born).Round(time.Microsecond))
		}
		if !e.haveRX {
			return errors.New("data before its ring")
		}
		return e.receive(ctx)
	case afk.OpInitAck, afk.OpInitUnknown, afk.OpShutdownAck:
	default:
		e.note("unknown message %#016x", v)
	}
	return nil
}

func (e *epicEndpoint) receive(ctx context.Context) error {
	data := e.buf.Bytes[e.rx.Data() : e.rx.Data()+e.rx.Size]
	rptr := int(e.buf.Load32(e.rx.RPtr()))
	for rptr != int(e.buf.Load32(e.rx.WPtr())) {
		f, next, err := e.rx.Next(data, rptr)
		if err != nil {
			return err
		}
		rptr = next
		e.buf.Store32(e.rx.RPtr(), uint32(rptr))
		m, err := decodeEPIC(f.Body)
		if err != nil {
			return err
		}
		if err := e.message(ctx, f, m); err != nil {
			return err
		}
	}
	return nil
}

// isReport: firmware 13.5 sends its announcements as replies (boot 20),
// though nobody asked; Linux takes both kinds.
func isReport(f afk.Frame, m epicMsg) bool {
	return (f.Kind == epicNotify || f.Kind == epicReply) && m.category == epicCatReport
}

func (e *epicEndpoint) message(ctx context.Context, f afk.Frame, m epicMsg) error {
	switch {
	case isReport(f, m) && m.subtype == epicAnnounce:
		s, err := parseAnnounce(f.Channel, m.data)
		if err != nil {
			e.note("%v: % x", err, m.data)
		}
		e.note("service %s (%s) unit %d on channel %d", s.Class, s.Name, s.Unit, s.Channel)
		e.mu.Lock()
		s.serial = len(e.services) + 1
		e.services = append(e.services, s)
		close(e.changed)
		e.changed = make(chan struct{})
		e.mu.Unlock()
	case isReport(f, m) && m.subtype == epicTeardown:
		e.mu.Lock()
		for i := range e.services {
			if e.services[i].Channel == f.Channel {
				e.services[i].gone = true
			}
		}
		e.mu.Unlock()
		e.note("channel %d torn down", f.Channel)
	case f.Kind == epicReply && m.category == epicCatReply:
		i := int(m.tag & 0xff)
		if i >= epicMaxCalls || e.pending[i] == nil || e.tagOf[i] != m.tag || e.pending[i].channel != f.Channel || len(m.data) < 4 {
			e.logf("endpoint %#x: reply with tag %#x on channel %d: nobody asked", e.id, m.tag, f.Channel)
			return nil
		}
		c := e.pending[i]
		e.pending[i] = nil
		c.done <- epicResult{code: le.Uint32(m.data), data: bytes.Clone(c.out.Bytes[:c.n])}
		c.in.Free()
		c.out.Free()
	case f.Kind == epicNotify && m.category == epicCatNotify && m.subtype == epicStdService:
		group, call, req, ok := parseAPCall(m.data)
		s, known := e.byChannel(f.Channel)
		if !ok || !known || s.gone || e.answer == nil {
			e.logf("endpoint %#x channel %d: a call of %d bytes left unanswered", e.id, f.Channel, len(m.data))
			return nil
		}
		reply := bytes.Clone(m.data)
		clear(reply[epicAPCallHead:])
		out := reply[epicAPCallHead : epicAPCallHead+len(req)]
		copy(out, e.answer(s, group, call, req))
		return e.put(ctx, f.Channel, epicNotifyAck, epicMsg{category: epicCatReply, subtype: epicStdService, tag: m.tag, data: reply})
	case isReport(f, m): // status reports: nothing needs them
	default:
		e.note("channel %d: kind %d category %#x subtype %#x, %d bytes", f.Channel, f.Kind, m.category, m.subtype, len(m.data))
	}
	return nil
}

// parseAPCall splits a call from the firmware: {u32, pad[2], u16
// group, u32 call, u32 len, u32 magic, pad[48]}, then len bytes.
func parseAPCall(b []byte) (group uint16, call uint32, req []byte, ok bool) {
	if len(b) < epicAPCallHead {
		return 0, 0, nil, false
	}
	n := uint64(le.Uint32(b[12:]))
	if n > uint64(len(b)-epicAPCallHead) {
		return 0, 0, nil, false
	}
	return le.Uint16(b[6:]), le.Uint32(b[8:]), b[epicAPCallHead : epicAPCallHead+n], true
}

func (e *epicEndpoint) byChannel(ch uint32) (epicService, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := len(e.services) - 1; i >= 0; i-- { // a channel can be announced again
		if e.services[i].Channel == ch {
			return e.services[i], true
		}
	}
	return epicService{}, false
}

func (e *epicEndpoint) put(ctx context.Context, channel, kind uint32, m epicMsg) error {
	if !e.haveTX {
		return fmt.Errorf("endpoint %#x has no rings yet", e.id)
	}
	data := e.buf.Bytes[e.tx.Data() : e.tx.Data()+e.tx.Size]
	w, err := e.tx.Put(data, int(e.buf.Load32(e.tx.RPtr())), int(e.buf.Load32(e.tx.WPtr())), afk.Frame{Channel: channel, Kind: kind, Body: m.encode(e.seq)})
	if err != nil {
		return err
	}
	e.seq++
	e.buf.Store32(e.tx.WPtr(), uint32(w))
	return e.send(ctx, afk.Message(afk.OpSend, uint64(w)))
}

func (e *epicEndpoint) start(ctx context.Context, c *epicCall) error {
	i := 0
	for i < epicMaxCalls && e.pending[i] != nil {
		i++
	}
	if i == epicMaxCalls {
		return fmt.Errorf("endpoint %#x: %d calls in flight", e.id, i)
	}
	tag := uint16(e.tags)<<8 | uint16(i)
	e.tags++
	b := make([]byte, epicCmdSize) // {u32 retcode, u64 rx, u64 tx, u32 rxlen, u32 txlen, u8, u8}
	le.PutUint64(b[4:], c.out.Bus)
	le.PutUint64(b[12:], c.in.Bus)
	le.PutUint32(b[20:], uint32(c.n))
	le.PutUint32(b[24:], uint32(c.n))
	if err := e.put(ctx, c.channel, epicCommand, epicMsg{category: epicCatCommand, subtype: epicStdService, tag: tag, data: b}); err != nil {
		c.in.Free()
		c.out.Free()
		return err
	}
	e.pending[i], e.tagOf[i] = c, tag
	return nil
}

// Call runs a command of a service: in is padded to n bytes, and the answer
// has at most n. The buffers belong to run until the firmware replies, so a
// call that timed out can't have its memory reused under it.
func (e *epicEndpoint) Call(ctx context.Context, s epicService, group uint16, command uint32, in []byte, n int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, epicCallTimeout)
	defer cancel()
	req := serviceCall(group, command, in, n)
	c := &epicCall{channel: s.Channel, n: len(req), done: make(chan epicResult, 1)}
	var err error
	// Whole pages each, as Linux's: the firmware maps the two buffers, and
	// with both in one page its AFKEndpointAdapter asserted (boot 22).
	const page = dart.PageSize
	if c.in, err = e.alloc.Alloc((len(req)+page-1)&^(page-1), page); err != nil {
		return nil, err
	}
	if c.out, err = e.alloc.Alloc((len(req)+page-1)&^(page-1), page); err != nil {
		c.in.Free()
		return nil, err
	}
	copy(c.in.Bytes, req)
	clear(c.out.Bytes)
	select {
	case e.calls <- c:
	case <-ctx.Done():
		c.in.Free()
		c.out.Free()
		return nil, ctx.Err()
	}
	select {
	case r := <-c.done:
		if r.err != nil {
			return nil, r.err
		}
		if r.code != 0 {
			return nil, fmt.Errorf("%s: call %d/%d: firmware error %#x", s.Class, group, command, r.code)
		}
		return serviceReply(r.data, group, command)
	case <-ctx.Done():
		return nil, fmt.Errorf("%s: call %d/%d: no answer: %w", s.Class, group, command, ctx.Err())
	}
}

// Service waits for a service of this class and unit to be announced.
func (e *epicEndpoint) Service(ctx context.Context, class string, unit int64) (epicService, error) {
	t0 := time.Now()
	for {
		e.mu.Lock()
		changed := e.changed
		for _, s := range e.services {
			if s.Class == class && s.Unit == unit && !s.gone {
				e.mu.Unlock()
				return s, nil
			}
		}
		e.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			e.mu.Lock()
			seen := strings.Join(e.seen, "; ")
			e.mu.Unlock()
			if seen == "" {
				seen = "its rings started, then nothing"
			}
			return epicService{}, fmt.Errorf("endpoint %#x never announced %s unit %d in %v (%v): %s", e.id, class, unit,
				time.Since(t0).Round(time.Millisecond), context.Cause(ctx), seen)
		}
	}
}

// current is the newest service of this name or class that is still there.
func (e *epicEndpoint) current(name string) (epicService, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := len(e.services) - 1; i >= 0; i-- {
		if s := e.services[i]; !s.gone && (s.Name == name || s.Class == name) {
			return s, true
		}
	}
	return epicService{}, false
}

// Services lists what the endpoint announced and still has.
func (e *epicEndpoint) Services() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, s := range e.services {
		if !s.gone {
			out = append(out, fmt.Sprintf("%s/%d", s.Class, s.Unit))
		}
	}
	return out
}
