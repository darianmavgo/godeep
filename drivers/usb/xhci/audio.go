package xhci

import (
	"context"
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	"godeep/drivers/usb"
	"godeep/kernel/dma"
)

// A USB headset (Jabra and anything else that speaks USB Audio 1.0).
// The controller goroutine owns the transfer ring. The player fills q;
// poll drains it into isochronous OUT packets.

const audioAhead = 6 // packets queued on the ring

type headset struct {
	name              string
	slot, dci         int
	mps               int
	channels, rate    int
	ring              *ring
	bufs              []*dma.Buffer
	nextBuf, inflight int

	mu sync.Mutex
	q  []byte
	on bool
}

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

func (h *hc) newHeadset(ctx context.Context, d *device, p usb.Playback) (string, error) {
	for _, hs := range h.audio {
		if hs.slot == d.slot {
			return hs.name, nil // one playback interface per device
		}
	}
	name := h.productName(ctx, d)
	if _, err := h.control(ctx, d, usb.Setup{RequestType: 0x01, Request: usb.ReqSetInterface, Value: uint16(p.Alt), Index: uint16(p.Iface)}, nil); err != nil {
		return "", fmt.Errorf("set interface %d alt %d: %w", p.Iface, p.Alt, err)
	}
	if p.Rate > 0 {
		rate := []byte{byte(p.Rate), byte(p.Rate >> 8), byte(p.Rate >> 16)}
		buf, err := h.alloc(len(rate), 64)
		if err != nil {
			return "", err
		}
		copy(buf.Bytes, rate)
		// UAC1 SET_CUR sampling frequency. A device that has only one
		// rate refuses this; the format descriptor already named it.
		_, _ = h.control(ctx, d, usb.Setup{RequestType: 0x22, Request: 0x01, Value: 0x0100, Index: uint16(p.EP.Address), Length: 3}, buf)
	}
	_, ring, err := h.configureEP(ctx, d, p.EP, epIsochOut, [3]uint32{})
	if err != nil {
		return "", err
	}
	dci := 2 * p.EP.Num()
	hs := &headset{name: name, slot: d.slot, dci: dci, mps: p.PacketBytes(), channels: p.Channels, rate: p.Rate, ring: ring}
	if hs.mps < 1 {
		return "", fmt.Errorf("audio packet size 0")
	}
	for i := 0; i < audioAhead; i++ {
		b, err := h.alloc(hs.mps, 64)
		if err != nil {
			return "", err
		}
		hs.bufs = append(hs.bufs, b)
	}
	h.audio = append(h.audio, hs)
	h.svc.mu.Lock()
	h.svc.headsets = append(h.svc.headsets, hs)
	h.svc.mu.Unlock()
	return name, nil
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
	hs.mu.Lock()
	hs.on = false
	hs.mu.Unlock()
}

func (hs *headset) play(ctx context.Context, next func() (float64, float64, bool)) error {
	frame := hs.mps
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
		queued := len(hs.q) + hs.inflight*hs.mps
		hs.mu.Unlock()
		if !ok {
			return nil
		}
		if queued > hs.mps*24 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Millisecond):
			}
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

func (hs *headset) done() {
	hs.mu.Lock()
	if hs.inflight > 0 {
		hs.inflight--
	}
	hs.mu.Unlock()
}

// pumpAudio keeps a few isochronous packets in flight. One doorbell per
// packet; the host schedules each with SIA (as soon as the interval allows).
func (h *hc) pumpAudio() {
	for _, hs := range h.audio {
		hs.mu.Lock()
		for hs.inflight < audioAhead && len(hs.q) >= hs.mps && hs.nextBuf < len(hs.bufs) {
			bi := hs.nextBuf
			copy(hs.bufs[bi].Bytes[:hs.mps], hs.q[:hs.mps])
			hs.q = append([]byte(nil), hs.q[hs.mps:]...)
			hs.nextBuf = (hs.nextBuf + 1) % len(hs.bufs)
			hs.inflight++
			hs.mu.Unlock()
			// SIA (bit 31): the controller picks the next frame.
			hs.ring.push(hs.bufs[bi].Bus, uint32(hs.mps), trbIsoch<<10|trbIOC|1<<31)
			h.r.Write32(h.db+4*uint64(hs.slot), uint32(hs.dci))
			hs.mu.Lock()
		}
		hs.mu.Unlock()
	}
}
