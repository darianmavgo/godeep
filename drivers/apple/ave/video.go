package ave

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync/atomic"
)

// Picture is 8-bit 4:2:0, video range: rows of luma, then rows of CbCr pairs
// at half the height.
type Picture struct {
	Y, CbCr          []byte
	YStride, CStride int
}

// session is one video the firmware has open.
type session struct {
	p        params
	b        *buffers
	client   uint32
	token    uint64
	n        uint32 // pictures sent
	forceKey atomic.Bool
	qps      [frameSlots]int
	change   func(c command, start bool) // nil: nothing to change
}

func (s *session) nextToken() uint64 {
	s.token += tokenStep
	return s.token
}

// Video is an open video. Its methods may not be called concurrently.
type Video struct {
	e *Encoder
	s *session
}

// ErrBusy is Open while another video is open: the firmware takes one.
var ErrBusy = errors.New("ave: another video is being encoded")

// Open starts a video.
func (e *Encoder) Open(ctx context.Context, in Params) (*Video, error) { return e.open(ctx, in, nil) }

// open is Open with a chance to change Start and every Process before they
// are sent (TestWords).
func (e *Encoder) open(ctx context.Context, in Params, change func(c command, start bool)) (*Video, error) {
	p, err := in.resolve()
	if err != nil {
		return nil, err
	}
	s := &session{p: p, token: tokenBase, change: change}
	return &Video{e: e, s: s}, e.ask(ctx, func() error {
		if e.session != nil {
			return ErrBusy
		}
		if err := e.boot(); err != nil {
			return err
		}
		var err error
		if s.b, err = p.allocate(e.alloc); err != nil {
			if herr := e.halt(); herr != nil {
				return e.fail(herr)
			}
			return err
		}
		e.clients += 10
		s.client, e.session = e.clients, s
		l := e.link
		if err := l.scalarCodec("open", cmdOpen, p.codec, scalarSize, s.client, s.nextToken(), subOpen, nil); err != nil {
			return e.fail(err)
		}
		op, sz := uint16(cmdStart), startSize
		if p.codec == CodecHEVC {
			op, sz = cmdStartHEVC, hevcStartSize
		}
		c := command(l.ipc.Bytes[startAt : startAt+sz])
		clear(c)
		if p.codec == CodecHEVC {
			p.startHEVC(c, s.b, s.client, s.nextToken())
		} else {
			p.start(c, s.b, s.client, s.nextToken())
		}
		if change != nil {
			change(c, true)
		}
		if err := l.call("start", op, startAt, sz, startLimit, startTimeout); err != nil {
			return e.fail(err)
		}
		return nil
	})
}

// load copies pic into slot n's input buffer.
func (s *session) load(n int, pic *Picture) error {
	p := &s.p
	rows := p.h / 2
	if pic.YStride < p.w || pic.CStride < p.w || len(pic.Y) < pic.YStride*(p.h-1)+p.w || len(pic.CbCr) < pic.CStride*(rows-1)+p.w {
		return fmt.Errorf("ave: the picture is smaller than %dx%d", p.w, p.h)
	}
	in := s.b.slots[n].in.Bytes
	for y := 0; y < p.h; y++ {
		copy(in[y*p.w:], pic.Y[y*pic.YStride:][:p.w])
	}
	for y := 0; y < rows; y++ {
		copy(in[(p.h+y)*p.w:], pic.CbCr[y*pic.CStride:][:p.w])
	}
	return nil
}

// submit sends the next picture, whose slot holds it already.
func (s *session) submit(e *Encoder) error {
	at := int(s.n % frameSlots)
	sl := &s.b.slots[at]
	l := e.link
	off := processAt + at*processRoom
	if err := l.wait("a free picture buffer", replyTimeout, func() bool { return !l.unacked[off] }); err != nil {
		return err
	}
	clear(sl.result.Bytes) // so old results aren't taken for new
	sz := processSize
	if s.p.codec == CodecHEVC {
		sz = hevcProcessSize
	}
	c := command(l.ipc.Bytes[off : off+sz])
	clear(c)
	qp := s.p.qp
	fk := s.forceKey.Swap(false)
	s.qps[at] = qp
	if s.p.codec == CodecHEVC {
		s.p.processHEVC(c, s.b, s.client, s.nextToken(), s.n, qp, fk)
	} else {
		s.p.processEx(c, s.b, s.client, s.nextToken(), s.n, qp, fk)
	}
	if s.change != nil {
		s.change(c, false)
	}
	sl.busy, sl.status = true, 0
	s.n++
	return l.post(off, sz, processLimit)
}

// collect waits for picture n and returns its stream.
func (s *session) collect(e *Encoder, n uint32) ([]byte, error) {
	sl := &s.b.slots[n%frameSlots]
	if err := e.link.wait(fmt.Sprintf("picture %d", n), cmp.Or(e.patience, replyTimeout), func() bool { return !sl.busy }); err != nil {
		return nil, err
	}
	if sl.status != statusOK {
		return nil, fmt.Errorf("ave: picture %d: the firmware's status is %#x: %s", n, sl.status, e.state())
	}
	e.pictures.Add(1)
	return s.result(n)
}

// ForceKeyFrame requests an immediate IDR key frame on the next Encode call.
func (v *Video) ForceKeyFrame() {
	if v != nil && v.s != nil {
		v.s.forceKey.Store(true)
	}
}

func (s *session) key(n uint32) bool { return n%uint32(s.p.gop) == 0 }

// result reads picture n's stream as the firmware describes it.
func (s *session) result(n uint32) ([]byte, error) {
	sl := &s.b.slots[n%frameSlots]
	r, le := sl.result.Bytes, binary.LittleEndian
	coded := int(le.Uint32(r[0x180:]))
	trim := int(r[0x38c])
	shdr := 0
	if s.p.codec == CodecHEVC {
		shdr = int(le.Uint32(r[hevcSliceHdrOffset:]))
	}
	sets := (int(le.Uint32(r[0x98:])) + 7) / 8
	if coded <= trim || coded > s.p.codedCap || sets > paramSetSize || shdr > hevcShdrStride || shdr > len(sl.stats.Bytes) || le.Uint32(r[0x10c:]) != n {
		return nil, fmt.Errorf("ave: picture %d: the firmware reports %d bytes less %d, %d of parameter sets, %d of slice header, picture %d, type %d",
			n, coded, trim, sets, shdr, le.Uint32(r[0x10c:]), le.Uint32(r[0x110:]))
	}
	coded -= trim
	out := make([]byte, sets+shdr+coded)
	copy(out, s.b.paramSets.Bytes[:sets])
	if shdr > 0 {
		copy(out[sets:], sl.stats.Bytes[:shdr])
	}
	copy(out[sets+shdr:], sl.coded.Bytes[:coded])
	if !bytes.HasPrefix(out, []byte{0, 0, 1}) && !bytes.HasPrefix(out, []byte{0, 0, 0, 1}) {
		return nil, fmt.Errorf("ave: picture %d isn't an Annex B stream (% x)", n, out[:min(16, len(out))])
	}
	return out, nil
}

// Encode compresses the next picture and returns its H.264 (Annex B, with
// SPS and PPS where the firmware puts them: in front of the first picture).
func (v *Video) Encode(ctx context.Context, pic *Picture) (out []byte, err error) {
	err = v.e.ask(ctx, func() error {
		s := v.s
		if v.e.session != s {
			return errors.New("ave: the video is closed")
		}
		if err := s.load(int(s.n%frameSlots), pic); err != nil {
			return err
		}
		n := s.n
		err := s.submit(v.e)
		if err == nil {
			out, err = s.collect(v.e, n)
		}
		if err != nil {
			return v.e.fail(err)
		}
		return nil
	})
	return out, err
}

// close ends the video and the firmware and frees their memory.
func (s *session) close(e *Encoder) error {
	l := e.link
	if err := l.scalarCodec("drain", cmdComplete, s.p.codec, scalarSize, s.client, s.nextToken(), subComplete, nil); err != nil {
		return err
	}
	if err := l.scalarCodec("stop", cmdStop, s.p.codec, scalarSize, s.client, s.nextToken(), subStop, nil); err != nil {
		return err
	}
	if err := l.scalarCodec("close", cmdClose, s.p.codec, closeSize, s.client, s.nextToken(), subClose, nil); err != nil {
		return err
	}
	if err := e.halt(); err != nil {
		return err
	}
	e.session = nil
	e.videos.Add(1)
	e.hangs = 0
	s.b.free()
	return nil
}

// Close ends the video.
func (v *Video) Close() error {
	return v.e.ask(context.Background(), func() error {
		if v.e.session != v.s {
			return nil
		}
		if err := v.s.close(v.e); err != nil {
			return v.e.fail(err)
		}
		return nil
	})
}
