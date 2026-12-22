package afk

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"testing"
)

// Messages from Linux's AOP boot on this Mac (testdata/linuxref/
// 20261202-215842-boot/rtkit/aop.boot.trace).
func TestMessages(t *testing.T) {
	if v := uint64(0x008900002800cafe); Opcode(v) != OpGetBuf || BufSize(v) != 0xa0000 {
		t.Errorf("GetBuf: %#x, %#x", Opcode(v), BufSize(v))
	}
	if v := Message(OpGetBufAck, 0xfffd8000); v != 0x00a10000fffd8000 {
		t.Errorf("GetBufAck = %#016x", v)
	}
	if off, size := RingPlace(0x008b25000300cafe); off != 0x94000 || size != 0xc000 {
		t.Errorf("InitRX: offset %#x, size %#x", off, size)
	}
	if v := Message(OpSend, 0x180); v != 0x00a2000000000180 {
		t.Errorf("Send = %#016x", v)
	}
}

// Whatever is put comes out again, in order, over many wraps, and a full
// ring refuses instead of overwriting.
func TestRing(t *testing.T) {
	r, err := NewRing(0x100, 0x400+3*0x40, 0x400, 0x1000)
	if err != nil {
		t.Fatal(err)
	}
	d := make([]byte, r.Size)
	var queued [][]byte
	rp, wp, full := 0, 0, 0
	for i := range 5000 {
		if rand.IntN(2) == 0 {
			body := make([]byte, rand.IntN(300))
			for j := range body {
				body[j] = byte(i + j)
			}
			n, err := r.Put(d, rp, wp, Frame{Channel: 7, Body: body})
			if errors.Is(err, ErrRingFull) {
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
			f, n, err := r.Next(d, rp)
			if err != nil {
				t.Fatal(err)
			}
			if f.Channel != 7 || !bytes.Equal(f.Body, queued[0]) {
				t.Fatalf("entry %d: got %d bytes on channel %d, want %d", i, len(f.Body), f.Channel, len(queued[0]))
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
	if _, err := NewRing(0, 0x100, 0x1000, 0x100); err == nil {
		t.Error("data larger than the ring")
	}
	r := Ring{Block: 0x40, Size: 0x400}
	d := make([]byte, r.Size)
	if _, _, err := r.Next(d, 0); err == nil {
		t.Error("no magic")
	}
	le.PutUint32(d, magicIOP)
	le.PutUint32(d[4:], 0xffffffff)
	if _, _, err := r.Next(d, 0); err == nil {
		t.Error("entry larger than the ring")
	}
}
