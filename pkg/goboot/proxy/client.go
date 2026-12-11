package proxy

import (
	"encoding/binary"
	"fmt"
	"io"
)

// Client talks to a GoBoot or m1n1 proxy over a stream (a USB serial
// device, a socket).
type Client struct {
	RW      io.ReadWriter
	NoCsums bool
	// Events receives REQ_EVENT payloads seen while waiting for a reply.
	Events func(kind uint16, data []byte)
}

// readReply skips bytes until a frame of type want (or an event, handed to
// Events) starts, and returns the decoded reply.
func (c *Client) readReply(want uint32) (Reply, error) {
	var w [4]byte
	n := 0
	for {
		var b [1]byte
		if _, err := io.ReadFull(c.RW, b[:]); err != nil {
			return Reply{}, err
		}
		copy(w[:], w[1:])
		w[3] = b[0]
		if n++; n < 4 {
			continue
		}
		t := binary.LittleEndian.Uint32(w[:])
		switch t {
		case want:
			buf := make([]byte, ReplySize)
			copy(buf, w[:])
			if _, err := io.ReadFull(c.RW, buf[4:]); err != nil {
				return Reply{}, err
			}
			return DecodeReply(buf)
		case ReqEvent:
			var h [4]byte
			if _, err := io.ReadFull(c.RW, h[:]); err != nil {
				return Reply{}, err
			}
			ln, kind := binary.LittleEndian.Uint16(h[:]), binary.LittleEndian.Uint16(h[2:])
			data := make([]byte, int(ln)+4)
			if _, err := io.ReadFull(c.RW, data); err != nil {
				return Reply{}, err
			}
			if c.Events != nil {
				c.Events(kind, data[:ln])
			}
			n = 0
		}
	}
}

func (c *Client) do(r Request) (Reply, error) {
	if _, err := c.RW.Write(EncodeRequest(r)); err != nil {
		return Reply{}, err
	}
	rep, err := c.readReply(r.Type)
	if err != nil {
		return rep, err
	}
	if rep.Status != StOK {
		return rep, fmt.Errorf("proxy: request %#x: status %d", r.Type, rep.Status)
	}
	return rep, nil
}

// Nop checks the link and asks for features; it returns those granted.
func (c *Client) Nop(features uint64) (uint64, error) {
	rep, err := c.do(Request{Type: ReqNOP, Features: features})
	if err == nil {
		c.NoCsums = rep.Features&FeatDisableDataCsums != 0
	}
	return rep.Features, err
}

// Call runs a proxy call and returns its retval.
func (c *Client) Call(op uint64, args ...uint64) (uint64, error) {
	if len(args) > 6 {
		return 0, fmt.Errorf("proxy: %d arguments", len(args))
	}
	var cl Call
	cl.Op = op
	copy(cl.Args[:], args)
	rep, err := c.do(Request{Type: ReqProxy, Call: cl})
	if err != nil {
		return 0, err
	}
	if rep.CStatus != SOK {
		return rep.Retval, fmt.Errorf("proxy: call %#x: status %d", op, rep.CStatus)
	}
	return rep.Retval, nil
}

// Read reads n bytes of the target's memory.
func (c *Client) Read(addr uint64, n int) ([]byte, error) {
	rep, err := c.do(Request{Type: ReqMemRead, Addr: addr, Size: uint64(n)})
	if err != nil || n == 0 {
		return nil, err
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(c.RW, data); err != nil {
		return nil, err
	}
	if c.NoCsums {
		var t [4]byte
		if _, err := io.ReadFull(c.RW, t[:]); err != nil {
			return nil, err
		}
		if binary.LittleEndian.Uint32(t[:]) != EndSentinel {
			return nil, fmt.Errorf("proxy: read %#x: data lost", addr)
		}
	} else if Checksum(data) != rep.DSum {
		return nil, fmt.Errorf("proxy: read %#x: checksum mismatch", addr)
	}
	return data, nil
}

// Write writes data to the target's memory.
func (c *Client) Write(addr uint64, data []byte) error {
	sum := uint32(CsumSentinel)
	if !c.NoCsums {
		sum = Checksum(data)
	}
	out := append(EncodeRequest(Request{Type: ReqMemWrite, Addr: addr, Size: uint64(len(data)), DSum: sum}), data...)
	if c.NoCsums {
		out = binary.LittleEndian.AppendUint32(out, EndSentinel)
	}
	if _, err := c.RW.Write(out); err != nil {
		return err
	}
	rep, err := c.readReply(ReqMemWrite)
	if err != nil {
		return err
	}
	if rep.Status != StOK {
		return fmt.Errorf("proxy: write %#x: status %d", addr, rep.Status)
	}
	return nil
}
