package aop

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"testing"
)

// Messages from Linux's AOP boot on this Mac (testdata/linuxref/
// 20261202-215842-boot/rtkit/aop.boot.trace).
func TestMessages(t *testing.T) {
	if v := uint64(0x008900002800cafe); opcode(v) != opGetBuf || bufSize(v) != 0xa0000 {
		t.Errorf("GetBuf: %#x, %#x", opcode(v), bufSize(v))
	}
	if v := message(opGetBufAck, 0xfffd8000); v != 0x00a10000fffd8000 {
		t.Errorf("GetBufAck = %#016x", v)
	}
	if off, size := ringPlace(0x008b25000300cafe); off != 0x94000 || size != 0xc000 {
		t.Errorf("InitRX: offset %#x, size %#x", off, size)
	}
	if v := message(opSend, 0x180); v != 0x00a2000000000180 {
		t.Errorf("Send = %#016x", v)
	}
}

// Whatever is put comes out again, in order, over many wraps, and a full
// ring refuses instead of overwriting.
func TestRing(t *testing.T) {
	r, err := newRing(0x100, 0x400+3*0x40, 0x400, 0x1000)
	if err != nil {
		t.Fatal(err)
	}
	d := make([]byte, r.size)
	var queued [][]byte
	rp, wp, full := 0, 0, 0
	for i := range 5000 {
		if rand.IntN(2) == 0 {
			body := make([]byte, rand.IntN(300))
			for j := range body {
				body[j] = byte(i + j)
			}
			n, err := r.put(d, rp, wp, frame{channel: 7, body: body})
			if errors.Is(err, errRingFull) {
				full++
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if n == rp {
				t.Fatalf("a full ring looks empty at %#x", n)
			}
			wp = n
			queued = append(queued, body)
		} else if len(queued) > 0 {
			f, n, err := r.next(d, rp)
			if err != nil {
				t.Fatal(err)
			}
			if f.channel != 7 || !bytes.Equal(f.body, queued[0]) {
				t.Fatalf("entry %d: got %d bytes on channel %d, want %d", i, len(f.body), f.channel, len(queued[0]))
			}
			rp, queued = n, queued[1:]
			if (rp == wp) != (len(queued) == 0) {
				t.Fatalf("pointers %#x %#x with %d queued", rp, wp, len(queued))
			}
		}
	}
	if full == 0 {
		t.Error("the ring was never full")
	}
}

func TestRingGarbage(t *testing.T) {
	if _, err := newRing(0, 0x100, 0x1000, 0x100); err == nil {
		t.Error("data larger than the ring")
	}
	r := ring{block: 0x40, size: 0x400}
	d := make([]byte, r.size)
	if _, _, err := r.next(d, 0); err == nil {
		t.Error("no magic")
	}
	le.PutUint32(d, magicIOP)
	le.PutUint32(d[4:], 0xffffffff)
	if _, _, err := r.next(d, 0); err == nil {
		t.Error("entry larger than the ring")
	}
}

func TestEPIC(t *testing.T) {
	in := epic{seq: 3, subtype: subSetProperty, tag: 2, category: catNotify, data: []byte("data")}
	b := in.encode()
	if len(b) != 44 || b[0] != 2 || b[20] != 2 {
		t.Errorf("encoded % x", b)
	}
	out, err := decodeEPIC(b)
	if err != nil || out.seq != 3 || out.subtype != subSetProperty || out.tag != 2 || out.category != catNotify || string(out.data) != "data" {
		t.Errorf("decoded %+v, %v", out, err)
	}
	if _, err := decodeEPIC(b[:39]); err == nil {
		t.Error("short header")
	}
	a := make([]byte, 44)
	copy(a, "las")
	a[32] = 5
	if n, c, err := decodeAnnounce(a); n != "las" || c != 5 || err != nil {
		t.Errorf("announce: %q %d %v", n, c, err)
	}
}

func TestPatchArgs(t *testing.T) {
	arg := func(k string, v ...byte) []byte {
		b := make([]byte, 8)
		le.PutUint32(b, fourcc(k))
		le.PutUint32(b[4:], uint32(len(v)))
		return append(b, v...)
	}
	b := append(append(arg("EC0p", 1, 1, 1, 1), arg("keep", 9, 9)...), arg("alig", 0, 0, 0, 0, 0, 0, 0, 1)...)
	found, err := patchArgs(b, map[uint32]uint64{fourcc("EC0p"): 0x20000, fourcc("alig"): 64, fourcc("none"): 1})
	want := append(append(arg("EC0p", 0, 0, 2, 0), arg("keep", 9, 9)...), arg("alig", 64, 0, 0, 0, 0, 0, 0, 0)...)
	if err != nil || len(found) != 2 || !bytes.Equal(b, want) {
		t.Errorf("found %x, %v\n% x\n% x", found, err, b, want)
	}
	if _, err := patchArgs(b[:len(b)-1], nil); err == nil {
		t.Error("truncated value")
	}
}
