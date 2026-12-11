package proxy

import (
	"bufio"
	"net"
	"testing"
)

// Values from m1n1's checksum_block, computed by hand from its loop.
func TestChecksum(t *testing.T) {
	s := uint32(0xDEADBEEF)
	for _, c := range []byte("ab") {
		s = s*31337 + uint32(c^0x5A)
	}
	if Checksum([]byte("ab")) != s^0xADDEDBAD {
		t.Fatal("checksum")
	}
	if Checksum(nil) != 0xDEADBEEF^0xADDEDBAD {
		t.Fatal("empty checksum")
	}
}

func TestFrames(t *testing.T) {
	r := Request{Type: ReqProxy, Call: Call{Op: PGetChipID, Args: [6]uint64{1, 2, 3, 4, 5, 6}}}
	b := EncodeRequest(r)
	if len(b) != ReqSize {
		t.Fatal(len(b))
	}
	got, err := decodeRequest(b)
	if err != nil || got.Call != r.Call {
		t.Fatal(got, err)
	}
	b[20] ^= 1
	if _, err := decodeRequest(b); err == nil {
		t.Fatal("corrupt request accepted")
	}
	rep := Reply{Type: ReqProxy, Op: 5, CStatus: SError, Retval: 0x6000}
	d, err := DecodeReply(EncodeReply(rep))
	if err != nil || d != rep {
		t.Fatal(d, err)
	}
	if e := Event(1, []byte("hi"), false); len(e) != 14 {
		t.Fatal(len(e))
	}
}

// loopback starts a real Server on a TCP socket (no Target: nothing here
// stands in for a Mac) and a Client connected to it.
func loopback(t *testing.T, serial bool) *Client {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		s := &Server{RW: c, Serial: serial}
		s.Hello()
		s.Serve()
	}()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &Client{RW: rw{bufio.NewReader(c), c}}
}

func TestLoopback(t *testing.T) {
	c := loopback(t, false)
	// The Hello (REQ_BOOT) is skipped while waiting for the NOP reply.
	f, err := c.Nop(FeatDisableDataCsums)
	if err != nil || f != FeatDisableDataCsums || !c.NoCsums {
		t.Fatal(f, err)
	}
	if _, err := c.Call(PGetChipID); err == nil {
		t.Fatal("a call with no target succeeded")
	}
	if _, err := c.Read(0x1000, 16); err == nil {
		t.Fatal("a read with no target succeeded")
	}
	// Garbage before a frame is skipped by the server's sync search.
	c.RW.Write([]byte{1, 2, 3})
	if _, err := c.Nop(0); err != nil {
		t.Fatal(err)
	}
}

func TestSerialKeepsChecksums(t *testing.T) {
	c := loopback(t, true)
	if f, err := c.Nop(FeatDisableDataCsums); err != nil || f != 0 {
		t.Fatal(f, err)
	}
}

type rw struct {
	r *bufio.Reader
	c net.Conn
}

func (x rw) Read(p []byte) (int, error)  { return x.r.Read(p) }
func (x rw) Write(p []byte) (int, error) { return x.c.Write(p) }
