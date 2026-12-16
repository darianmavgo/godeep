package xhci

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"godeep/drivers/usb"
	"godeep/kernel/dma"
)

// A USB headset (Jabra and anything else that speaks USB Audio 1.0).
// The controller goroutine owns the transfer ring. The player fills q;
// poll drains it into isochronous OUT packets.

const (
	// audioAhead is the packets (1 ms each) queued on a stream's ring: the
	// driver polls every PollInterval (5 ms) and may be late.
	audioAhead = 24
	// audioStale: a packet queued this long ago was lost with no event.
	audioStale = 200 * time.Millisecond

	ccUnderrun = 14 // isochronous OUT: the ring ran empty (no packet's event)
	ccOverrun  = 15 // the same for IN
	ccMissed   = 23 // packets the controller was too late for
)

// isoStream is one direction of a headset: an isochronous endpoint with a
// packet a millisecond. The controller goroutine owns all but n.
type isoStream struct {
	slot, dci int
	packet    int // bytes a packet normally holds
	ring      *ring
	bufs      []*dma.Buffer
	next      int // the buffer the next packet uses; len(flight) before it are the controller's
	flight    []isoPacket
	n         isoCount // under headset.mu
}

type isoPacket struct {
	trb uint64
	buf int
	at  time.Time
}

// isoCount is what became of a stream's packets.
type isoCount struct {
	ok, failed, lost, dry int
	code                  int // of the last failure
}

func (h *hc) newIsoStream(ctx context.Context, d *device, p usb.Playback, typ int) (*isoStream, error) {
	st := &isoStream{slot: d.slot, packet: p.PacketBytes()}
	if st.packet < 1 {
		return nil, fmt.Errorf("audio: %d Hz x %d doesn't fit a %d-byte packet", p.Rate, p.Channels, p.EP.MaxPacket)
	}
	var err error
	if st.dci, st.ring, err = h.configureEP(ctx, d, p.EP, typ, [3]uint32{}); err != nil {
		return nil, err
	}
	for i := 0; i < audioAhead; i++ {
		b, err := h.alloc(max(p.EP.MaxPacket, st.packet), 64)
		if err != nil {
			return nil, err
		}
		st.bufs = append(st.bufs, b)
	}
	return st, nil
}

// queue hands the next buffer to the controller: n bytes, as soon as the
// schedule allows (SIA, bit 31). flags are the direction's.
func (h *hc) queue(st *isoStream, n int, flags uint32, now time.Time) {
	trb := st.ring.push(st.bufs[st.next].Bus, uint32(n), trbIsoch<<10|trbIOC|1<<31|flags)
	st.flight = append(st.flight, isoPacket{trb, st.next, now})
	st.next = (st.next + 1) % len(st.bufs)
}

// retire takes the packets e is about off the flight list: the one it
// names, and those before it, which the controller skipped without an event
// of their own. got is the named packet's buffer, -1 if e names none.
func (st *isoStream) retire(e event) (got int, c isoCount) {
	switch e.code() {
	case ccUnderrun, ccOverrun:
		return -1, isoCount{dry: 1}
	}
	for i, p := range st.flight {
		if p.trb != e.param {
			continue
		}
		st.flight = st.flight[i+1:]
		c.lost = i
		switch e.code() {
		case ccSuccess, ccShort:
			c.ok = 1
			return p.buf, c
		case ccMissed:
			c.lost++
		default:
			c.failed, c.code = 1, e.code()
		}
		return -1, c
	}
	return -1, c // a missed-service event names no packet: a later one tells
}

// stale drops packets that never got an event.
func (st *isoStream) stale(now time.Time) (lost int) {
	for len(st.flight) > 0 && now.Sub(st.flight[0].at) > audioStale {
		st.flight = st.flight[1:]
		lost++
	}
	return lost
}

func (c *isoCount) add(d isoCount) {
	c.ok, c.failed, c.lost, c.dry = c.ok+d.ok, c.failed+d.failed, c.lost+d.lost, c.dry+d.dry
	if d.code != 0 {
		c.code = d.code
	}
}

func (c isoCount) String() string {
	s := fmt.Sprintf("%d packets, %d lost, %d failed, ran dry %d times", c.ok, c.lost, c.failed, c.dry)
	if c.code != 0 {
		s += fmt.Sprintf(" (last code %d)", c.code)
	}
	return s
}

type headset struct {
	name           string
	dev            *device
	channels, rate int
	out            *isoStream
	in             *isoStream // nil: no microphone
	mic            usb.Playback
	micErr         error
	gone           chan struct{} // closed when unplugged or the controller stops

	micOpen bool // the microphone's interface is streaming (controller goroutine)

	mu     sync.Mutex
	q      []byte
	listen bool   // someone wants the microphone
	rec    []byte // what it heard, 16-bit little-endian
}

var errHeadsetGone = errors.New("usb audio: the headset was unplugged")

// Headsets is the names the audio menu can choose. The built-in speakers
// are not in this list.
func (s *Service) Headsets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.headsets))
	for i, hs := range s.headsets {
		out[i] = hs.name
	}
	return out
}

// PlayHeadset streams 48 kHz stereo samples to the named headset.
// next returns ok false at the end of the track.
func (s *Service) PlayHeadset(ctx context.Context, name string, next func() (float64, float64, bool)) error {
	s.mu.Lock()
	var hs *headset
	for _, h := range s.headsets {
		if h.name == name {
			hs = h
			break
		}
	}
	s.mu.Unlock()
	if hs == nil {
		return fmt.Errorf("usb audio: %s is not connected", name)
	}
	return hs.play(ctx, next)
}

func (h *hc) newHeadset(ctx context.Context, d *device, p, mic usb.Playback) (string, error) {
	for _, hs := range h.audio {
		if hs.dev == d {
			return hs.name, nil // one playback interface per device
		}
	}
	hs := &headset{name: h.productName(ctx, d), dev: d, channels: p.Channels, rate: p.Rate, mic: mic, gone: make(chan struct{})}
	if p.Bits != 16 {
		return "", fmt.Errorf("%d-bit samples", p.Bits)
	}
	if err := h.openPCM(ctx, d, p); err != nil {
		return "", err
	}
	var err error
	if hs.out, err = h.newIsoStream(ctx, d, p, epIsochOut); err != nil {
		return "", err
	}
	if mic.EP.MaxPacket > 0 && mic.Bits == 16 {
		// Without it the headset still plays.
		hs.in, hs.micErr = h.newIsoStream(ctx, d, mic, epIsochIn)
	}
	h.audio = append(h.audio, hs)
	h.svc.mu.Lock()
	h.svc.headsets = append(h.svc.headsets, hs)
	h.svc.mu.Unlock()
	return hs.name, nil
}

// openPCM selects p's alternate setting and sample rate.
func (h *hc) openPCM(ctx context.Context, d *device, p usb.Playback) error {
	if _, err := h.control(ctx, d, usb.Setup{RequestType: 0x01, Request: usb.ReqSetInterface, Value: uint16(p.Alt), Index: uint16(p.Iface)}, nil); err != nil {
		return fmt.Errorf("set interface %d alt %d: %w", p.Iface, p.Alt, err)
	}
	buf, err := h.dma.Alloc(3, 64)
	if err != nil {
		return err
	}
	defer buf.Free()
	copy(buf.Bytes, []byte{byte(p.Rate), byte(p.Rate >> 8), byte(p.Rate >> 16)})
	// UAC1 SET_CUR sampling frequency. A device that has only one rate
	// refuses this; the format descriptor already named it.
	_, _ = h.control(ctx, d, usb.Setup{RequestType: 0x22, Request: 0x01, Value: 0x0100, Index: uint16(p.EP.Address), Length: 3}, buf)
	return nil
}

func (h *hc) productName(ctx context.Context, d *device) string {
	if d.desc.StrProduct == 0 {
		return usb.HeadsetName(d.desc.Vendor, "")
	}
	buf, err := h.alloc(128, 64)
	if err != nil {
		return usb.HeadsetName(d.desc.Vendor, "")
	}
	b, err := h.control(ctx, d, usb.Setup{RequestType: usb.ReqTypeIn, Request: usb.ReqGetDescriptor,
		Value: uint16(usb.DescString)<<8 | uint16(d.desc.StrProduct), Index: 0x0409, Length: 128}, buf)
	if err != nil {
		return usb.HeadsetName(d.desc.Vendor, "")
	}
	s, err := usb.ParseString(b)
	if err != nil {
		return usb.HeadsetName(d.desc.Vendor, "")
	}
	return usb.HeadsetName(d.desc.Vendor, s)
}

func (s *Service) dropHeadset(hs *headset) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := s.headsets[:0]
	for _, h := range s.headsets {
		if h != hs {
			keep = append(keep, h)
		}
	}
	s.headsets = keep
	select {
	case <-hs.gone:
	default:
		close(hs.gone)
	}
}

func (hs *headset) play(ctx context.Context, next func() (float64, float64, bool)) error {
	frame := hs.out.packet
	scratch := make([]byte, frame)
	bps := 2
	if hs.channels < 1 {
		hs.channels = 2
	}
	// The player is 48 kHz. A 16 kHz call endpoint takes every third sample.
	step := 1
	if hs.rate > 0 && hs.rate < 48000 {
		step = 48000 / hs.rate
		if step < 1 {
			step = 1
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			hs.mu.Lock()
			hs.q = nil
			hs.mu.Unlock()
			return err
		}
		clear(scratch)
		n := frame / (hs.channels * bps)
		if n < 1 {
			n = 1
		}
		ok := true
		filled := 0
		for i := 0; i < n && ok; i++ {
			var l, r float64
			for s := 0; s < step; s++ {
				var more bool
				l, r, more = next()
				if !more {
					ok = false
					break
				}
			}
			if !ok {
				break
			}
			off := i * hs.channels * bps
			if off+bps > len(scratch) {
				break
			}
			packSample(scratch[off:], hs.channels, l, r)
			filled++
		}
		if filled == 0 {
			return nil
		}
		hs.mu.Lock()
		hs.q = append(hs.q, scratch...)
		queued := len(hs.q)
		hs.mu.Unlock()
		if !ok {
			return nil
		}
		for queued > frame*audioAhead {
			select {
			case <-ctx.Done():
				hs.mu.Lock()
				hs.q = nil
				hs.mu.Unlock()
				return ctx.Err()
			case <-hs.gone:
				return errHeadsetGone
			case <-time.After(time.Millisecond):
			}
			hs.mu.Lock()
			queued = len(hs.q)
			hs.mu.Unlock()
		}
	}
}

// packSample writes one PCM frame. channels is 1 or 2.
func packSample(dst []byte, channels int, left, right float64) {
	if channels < 1 || len(dst) < 2 {
		return
	}
	binary.LittleEndian.PutUint16(dst, uint16(int16(clamp(left))))
	if channels > 1 && len(dst) >= 4 {
		binary.LittleEndian.PutUint16(dst[2:], uint16(int16(clamp(right))))
	}
}

func clamp(s float64) int32 {
	v := int32(s * 32767)
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return v
}

// event books a transfer event if it is one of hs's packets.
func (hs *headset) event(e event, now time.Time) {
	if e.slot() != hs.dev.slot {
		return
	}
	switch {
	case e.ep() == hs.out.dci:
		_, c := hs.out.retire(e)
		hs.mu.Lock()
		hs.out.n.add(c)
		hs.mu.Unlock()
	case hs.in != nil && e.ep() == hs.in.dci:
		got, c := hs.in.retire(e)
		hs.mu.Lock()
		hs.in.n.add(c)
		if got >= 0 && hs.listen && len(hs.rec) < maxRecord {
			b := hs.in.bufs[got].Bytes
			hs.rec = append(hs.rec, b[:max(0, len(b)-e.residual())]...)
		}
		hs.mu.Unlock()
	}
}

// maxRecord bounds what the microphone keeps for a listener that stopped
// reading: 20 s of 48 kHz mono.
const maxRecord = 20 * 48000 * 2

// pumpAudio keeps audioAhead packets with the controller: what players
// queued going out, empty buffers for a microphone someone listens to.
func (h *hc) pumpAudio(ctx context.Context, now time.Time) {
	for _, hs := range h.audio {
		hs.mu.Lock()
		hs.out.n.lost += hs.out.stale(now)
		queued := false
		for len(hs.out.flight) < audioAhead && len(hs.q) >= hs.out.packet {
			n := copy(hs.out.bufs[hs.out.next].Bytes, hs.q[:hs.out.packet])
			hs.q = hs.q[hs.out.packet:]
			h.queue(hs.out, n, 0, now)
			queued = true
		}
		if len(hs.q) == 0 {
			hs.q = nil // let go of what was played
		}
		listen := hs.listen
		if hs.in != nil {
			hs.in.n.lost += hs.in.stale(now)
		}
		hs.mu.Unlock()
		if queued {
			h.r.Write32(h.db+4*uint64(hs.out.slot), uint32(hs.out.dci))
		}
		if hs.in == nil {
			continue
		}
		switch {
		case listen && !hs.micOpen:
			if err := h.openPCM(ctx, hs.dev, hs.mic); err != nil {
				hs.mu.Lock()
				hs.listen, hs.micErr = false, err
				hs.mu.Unlock()
				continue
			}
			hs.micOpen = true
		case !listen && hs.micOpen && len(hs.in.flight) == 0:
			hs.micOpen = false // alternate 0: the headset's microphone is off
			h.control(ctx, hs.dev, usb.Setup{RequestType: 0x01, Request: usb.ReqSetInterface, Index: uint16(hs.mic.Iface)}, nil)
		}
		if !listen || !hs.micOpen {
			continue
		}
		queued = false
		for len(hs.in.flight) < audioAhead {
			h.queue(hs.in, len(hs.in.bufs[0].Bytes), trbISP, now)
			queued = true
		}
		if queued {
			h.r.Write32(h.db+4*uint64(hs.in.slot), uint32(hs.in.dci))
		}
	}
}
