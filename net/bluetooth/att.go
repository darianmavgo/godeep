package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// ATT opcodes.
const (
	attErrorRsp       = 0x01
	attMTUReq         = 0x02
	attMTURsp         = 0x03
	attFindInfoReq    = 0x04
	attFindInfoRsp    = 0x05
	attFindByTypeReq  = 0x06
	attFindByTypeRsp  = 0x07
	attReadByTypeReq  = 0x08
	attReadByTypeRsp  = 0x09
	attReadReq        = 0x0a
	attReadRsp        = 0x0b
	attReadBlobReq    = 0x0c
	attReadBlobRsp    = 0x0d
	attReadByGroupReq = 0x10
	attReadByGroupRsp = 0x11
	attWriteReq       = 0x12
	attWriteRsp       = 0x13
	attNotify         = 0x1b
	attIndicate       = 0x1d
	attConfirm        = 0x1e
	attWriteCmd       = 0x52
)

// ATT error codes.
const (
	attErrInvalidHandle   = 0x01
	attErrNotSupported    = 0x06
	attErrNotFound        = 0x0a
	attErrInsufficientEnc = 0x0f
	attErrInsufficientAut = 0x05
)

// attTimeout is ATT's transaction timeout.
const attTimeout = 30 * time.Second

// ATTError is an Error Response from the peer.
type ATTError struct {
	Req    byte
	Handle uint16
	Code   byte
}

func (e *ATTError) Error() string {
	return fmt.Sprintf("att: request %#02x handle %#04x: error %#02x", e.Req, e.Handle, e.Code)
}

// NotFound reports whether the peer said there's nothing (more) to find.
func (e *ATTError) NotFound() bool { return e.Code == attErrNotFound }

// attIn handles an ATT PDU from the peer. It runs on the reader.
func (c *Conn) attIn(p []byte) {
	if len(p) == 0 {
		return
	}
	op := p[0]
	switch {
	case op == attNotify || op == attIndicate:
		if len(p) < 3 {
			return
		}
		handle := binary.LittleEndian.Uint16(p[1:])
		c.mu.Lock()
		fn := c.notify[handle]
		c.mu.Unlock()
		if fn != nil {
			fn(p[3:])
		}
		if op == attIndicate {
			c.h.later(func(ctx context.Context) { c.send(ctx, cidATT, []byte{attConfirm}) })
		}
	case op == attMTUReq:
		c.h.later(func(ctx context.Context) { c.send(ctx, cidATT, []byte{attMTURsp, 23, 0}) })
	case op&1 == 1 || op == attErrorRsp || op == attConfirm:
		// a response (odd opcodes) or Error Response: the client's
		select {
		case c.att <- append([]byte(nil), p...):
		default:
		}
	case op&0x40 != 0:
		// a command (Write Command, Signed Write): no response
	default:
		// A request to our GATT server: this host has none. Answering
		// keeps the peer's ATT bearer from stalling for 30 seconds.
		code := byte(attErrNotSupported)
		switch op {
		case attFindInfoReq, attFindByTypeReq, attReadByTypeReq, attReadByGroupReq:
			code = attErrNotFound
		case attReadReq, attReadBlobReq, attWriteReq:
			code = attErrInvalidHandle
		}
		var handle uint16
		if len(p) >= 3 {
			handle = binary.LittleEndian.Uint16(p[1:])
		}
		rsp := []byte{attErrorRsp, op, byte(handle), byte(handle >> 8), code}
		c.h.later(func(ctx context.Context) { c.send(ctx, cidATT, rsp) })
	}
}

// request sends an ATT request and returns the matching response (whose
// opcode is the request's plus one), or the peer's *ATTError.
func (c *Conn) request(ctx context.Context, req []byte) ([]byte, error) {
	c.attMu.Lock()
	defer c.attMu.Unlock()
	for { // drop a stale response from a request that timed out
		select {
		case <-c.att:
			continue
		default:
		}
		break
	}
	if err := c.send(ctx, cidATT, req); err != nil {
		return nil, err
	}
	t := time.NewTimer(attTimeout)
	defer t.Stop()
	for {
		select {
		case rsp := <-c.att:
			if rsp[0] == attErrorRsp && len(rsp) >= 5 && rsp[1] == req[0] {
				return nil, &ATTError{Req: rsp[1], Handle: binary.LittleEndian.Uint16(rsp[2:]), Code: rsp[4]}
			}
			if rsp[0] == req[0]+1 {
				return rsp[1:], nil
			}
		case <-c.closed:
			return nil, c.Err()
		case <-t.C:
			return nil, errors.New("att: no response")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Read reads an attribute's whole value (Read, then Read Blob while the
// value fills the response).
func (c *Conn) Read(ctx context.Context, handle uint16) ([]byte, error) {
	v, err := c.request(ctx, []byte{attReadReq, byte(handle), byte(handle >> 8)})
	if err != nil {
		return nil, err
	}
	out := append([]byte(nil), v...)
	for len(v) == c.mtu-1 && len(out) < 4096 {
		req := []byte{attReadBlobReq, byte(handle), byte(handle >> 8), byte(len(out)), byte(len(out) >> 8)}
		v, err = c.request(ctx, req)
		var ae *ATTError
		if errors.As(err, &ae) && (ae.Code == 0x07 || ae.Code == 0x0b) { // invalid offset / not long
			break
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v...)
	}
	return out, nil
}

// Write writes an attribute (Write Request).
func (c *Conn) Write(ctx context.Context, handle uint16, value []byte) error {
	req := append([]byte{attWriteReq, byte(handle), byte(handle >> 8)}, value...)
	_, err := c.request(ctx, req)
	return err
}

// OnNotify sets the handler for notifications and indications of the
// attribute handle. It runs on the reader and must not block.
func (c *Conn) OnNotify(handle uint16, fn func(value []byte)) {
	c.mu.Lock()
	if c.notify == nil {
		c.notify = map[uint16]func([]byte){}
	}
	c.notify[handle] = fn
	c.mu.Unlock()
}
