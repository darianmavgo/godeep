// Package proxy is m1n1's proxy protocol (src/uartproxy.c, proxy.c), wire
// compatible with Asahi's Python proxyclient: 64-byte requests that start
// with a sync word ending 0xAA55FF, 36-byte replies, checksums
// (sum = sum*31337 + (byte^0x5A) from 0xDEADBEEF, finished ^ 0xADDEDBAD),
// memory reads and writes as raw data after the frame, and events.
//
// The Server runs on GoBoot over any byte stream; what it does to the
// machine is its Target's. The Client is the host side (godeep goboot
// proxy).
package proxy

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Frame types (REQ_*).
const (
	ReqNOP      = 0x00AA55FF
	ReqProxy    = 0x01AA55FF
	ReqMemRead  = 0x02AA55FF
	ReqMemWrite = 0x03AA55FF
	ReqBoot     = 0x04AA55FF
	ReqEvent    = 0x05AA55FF

	ReqSize   = 64
	ReplySize = 36
)

// Frame status (ST_*).
const (
	StOK      = 0
	StBadCmd  = -1
	StInval   = -2
	StXfrErr  = -3
	StCsumErr = -4
)

// Proxy call status (S_*).
const (
	SOK     = 0
	SBadCmd = -1
	SError  = -2
)

// Features (PROXY_FEAT_*).
const FeatDisableDataCsums = 0x01

// Checksum constants.
const (
	csumInit     = 0xDEADBEEF
	csumFinal    = 0xADDEDBAD
	CsumSentinel = 0xD0DECADE
	EndSentinel  = 0xB0CACC10
)

// Some proxy opcodes (proxy.h). The rest pass through to Target.Call.
const (
	PNop         = 0x000
	PExit        = 0x001
	PCall        = 0x002
	PGetBootArgs = 0x003
	PGetBase     = 0x004
	PUDelay      = 0x006
	PReboot      = 0x010
	PGetChipID   = 0x013
	PWrite64     = 0x100
	PWrite32     = 0x101
	PRead64      = 0x104
	PRead32      = 0x105
	PKbootBoot   = 0x700
)

func sumBlock(b []byte, s uint32) uint32 {
	for _, c := range b {
		s = s*31337 + uint32(c^0x5A)
	}
	return s
}

// Checksum is m1n1's checksum of b.
func Checksum(b []byte) uint32 { return sumBlock(b, csumInit) ^ csumFinal }

// Call is a REQ_PROXY body: opcode and six arguments.
type Call struct {
	Op   uint64
	Args [6]uint64
}

// Request is a decoded request frame.
type Request struct {
	Type     uint32
	Call     Call   // ReqProxy
	Addr     uint64 // ReqMemRead, ReqMemWrite
	Size     uint64
	DSum     uint32
	Features uint64 // ReqNOP
}

// EncodeRequest builds a 64-byte request frame: type, a 56-byte body,
// and the checksum of the 60 bytes before it. (m1n1's UartRequest has a
// _pad word first only to align the body in memory; it isn't sent.)
func EncodeRequest(r Request) []byte {
	b := make([]byte, ReqSize)
	le := binary.LittleEndian
	le.PutUint32(b, r.Type)
	switch r.Type {
	case ReqProxy:
		le.PutUint64(b[4:], r.Call.Op)
		for i, a := range r.Call.Args {
			le.PutUint64(b[12+8*i:], a)
		}
	case ReqMemRead, ReqMemWrite:
		le.PutUint64(b[4:], r.Addr)
		le.PutUint64(b[12:], r.Size)
		le.PutUint32(b[20:], r.DSum)
	case ReqNOP:
		le.PutUint64(b[4:], r.Features)
	}
	le.PutUint32(b[60:], Checksum(b[:60]))
	return b
}

// decodeRequest checks and decodes a whole 64-byte frame.
func decodeRequest(b []byte) (Request, error) {
	le := binary.LittleEndian
	r := Request{Type: le.Uint32(b)}
	if Checksum(b[:60]) != le.Uint32(b[60:]) {
		return r, errCsum
	}
	switch r.Type {
	case ReqProxy:
		r.Call.Op = le.Uint64(b[4:])
		for i := range r.Call.Args {
			r.Call.Args[i] = le.Uint64(b[12+8*i:])
		}
	case ReqMemRead, ReqMemWrite:
		r.Addr, r.Size, r.DSum = le.Uint64(b[4:]), le.Uint64(b[12:]), le.Uint32(b[20:])
	case ReqNOP:
		r.Features = le.Uint64(b[4:])
	}
	return r, nil
}

var errCsum = errors.New("proxy: request checksum mismatch")

// Reply is a decoded reply frame.
type Reply struct {
	Type   uint32
	Status int32
	// ReqProxy: opcode, status, retval. ReqMemRead/Write: DSum. ReqNOP:
	// Features. ReqBoot: Reason, Code (start message).
	Op       uint64
	CStatus  int64
	Retval   uint64
	DSum     uint32
	Features uint64
	Reason   uint32
	Code     uint32
}

// EncodeReply builds a 36-byte reply frame.
func EncodeReply(r Reply) []byte {
	b := make([]byte, ReplySize)
	le := binary.LittleEndian
	le.PutUint32(b, r.Type)
	le.PutUint32(b[4:], uint32(r.Status))
	switch r.Type {
	case ReqProxy:
		le.PutUint64(b[8:], r.Op)
		le.PutUint64(b[16:], uint64(r.CStatus))
		le.PutUint64(b[24:], r.Retval)
	case ReqMemRead, ReqMemWrite:
		le.PutUint32(b[8:], r.DSum)
	case ReqNOP:
		le.PutUint64(b[8:], r.Features)
	case ReqBoot:
		le.PutUint32(b[8:], r.Reason)
		le.PutUint32(b[12:], r.Code)
	}
	le.PutUint32(b[32:], Checksum(b[:32]))
	return b
}

// DecodeReply checks and decodes a reply frame.
func DecodeReply(b []byte) (Reply, error) {
	if len(b) < ReplySize {
		return Reply{}, io.ErrUnexpectedEOF
	}
	le := binary.LittleEndian
	if Checksum(b[:32]) != le.Uint32(b[32:]) {
		return Reply{}, errors.New("proxy: reply checksum mismatch")
	}
	r := Reply{Type: le.Uint32(b), Status: int32(le.Uint32(b[4:]))}
	switch r.Type {
	case ReqProxy:
		r.Op, r.CStatus, r.Retval = le.Uint64(b[8:]), int64(le.Uint64(b[16:])), le.Uint64(b[24:])
	case ReqMemRead, ReqMemWrite:
		r.DSum = le.Uint32(b[8:])
	case ReqNOP:
		r.Features = le.Uint64(b[8:])
	case ReqBoot:
		r.Reason, r.Code = le.Uint32(b[8:]), le.Uint32(b[12:])
	}
	return r, nil
}

// Event encodes an event (uartproxy_send_event): header, data, checksum.
func Event(kind uint16, data []byte, noCsum bool) []byte {
	b := make([]byte, 8, 12+len(data))
	le := binary.LittleEndian
	le.PutUint32(b, ReqEvent)
	le.PutUint16(b[4:], uint16(len(data)))
	le.PutUint16(b[6:], kind)
	sum := uint32(CsumSentinel)
	if !noCsum {
		sum = sumBlock(data, sumBlock(b, csumInit)) ^ csumFinal
	}
	b = append(b, data...)
	return le.AppendUint32(b, sum)
}

// Target is what the proxy acts on: GoBoot's machine.
type Target interface {
	// Call runs one REQ_PROXY call; done ends the proxy loop (P_EXIT,
	// a kernel started).
	Call(c Call) (status int64, retval uint64, done bool)
	// Mem is n bytes of physical memory at addr, or an error if that range
	// may not be touched.
	Mem(addr, n uint64) ([]byte, error)
}

// Server is the GoBoot side of the protocol on one stream.
type Server struct {
	RW      io.ReadWriter
	Target  Target
	Serial  bool // a UART: data checksums can't be turned off (m1n1)
	noCsums bool
}

// Hello is the start message m1n1 sends when its proxy starts (REQ_BOOT).
func (s *Server) Hello() error {
	_, err := s.RW.Write(EncodeReply(Reply{Type: ReqBoot}))
	return err
}

// Serve answers requests until the Target says done or the stream ends.
func (s *Server) Serve() error {
	var one [1]byte
	var sync uint32
	for {
		if _, err := io.ReadFull(s.RW, one[:]); err != nil {
			return err
		}
		sync = sync>>8 | uint32(one[0])<<24
		if sync&0xffffff != 0xAA55FF {
			continue
		}
		buf := make([]byte, ReqSize)
		binary.LittleEndian.PutUint32(buf, sync)
		sync = 0
		if _, err := io.ReadFull(s.RW, buf[4:]); err != nil {
			return err
		}
		done, err := s.handle(buf)
		if err != nil || done {
			return err
		}
	}
}

func (s *Server) dataSum(b []byte) uint32 {
	if s.noCsums {
		return CsumSentinel
	}
	return Checksum(b)
}

func (s *Server) handle(buf []byte) (done bool, err error) {
	req, err := decodeRequest(buf)
	rep := Reply{Type: req.Type, Status: StOK}
	if err != nil {
		rep.Status = StCsumErr
		_, err = s.RW.Write(EncodeReply(rep))
		return false, err
	}
	var data []byte
	switch req.Type {
	case ReqNOP:
		f := req.Features & FeatDisableDataCsums
		if s.Serial {
			f = 0
		}
		s.noCsums = f != 0
		rep.Features = f
	case ReqProxy:
		rep.Op = req.Call.Op
		if s.Target == nil {
			rep.CStatus = SBadCmd
			break
		}
		rep.CStatus, rep.Retval, done = s.Target.Call(req.Call)
	case ReqMemRead:
		if req.Size == 0 {
			break
		}
		m, merr := s.mem(req.Addr, req.Size)
		if merr != nil {
			rep.Status = StXfrErr
			break
		}
		data = m
		rep.DSum = s.dataSum(m)
	case ReqMemWrite:
		m, merr := s.mem(req.Addr, req.Size)
		if merr != nil {
			rep.Status = StXfrErr
			break
		}
		if _, err := io.ReadFull(s.RW, m); err != nil {
			return false, err
		}
		rep.DSum = s.dataSum(m)
		if rep.DSum != req.DSum {
			rep.Status = StXfrErr
			break
		}
		if s.noCsums {
			var t [4]byte
			if _, err := io.ReadFull(s.RW, t[:]); err != nil {
				return false, err
			}
			if binary.LittleEndian.Uint32(t[:]) != EndSentinel {
				rep.Status = StXfrErr
			}
		}
	default:
		rep.Status = StBadCmd
	}
	out := EncodeReply(rep)
	if data != nil {
		out = append(out, data...)
		if s.noCsums {
			out = binary.LittleEndian.AppendUint32(out, EndSentinel)
		}
	}
	_, err = s.RW.Write(out)
	return done, err
}

func (s *Server) mem(addr, n uint64) ([]byte, error) {
	if s.Target == nil {
		return nil, errors.New("proxy: no target")
	}
	if n > 1<<30 {
		return nil, fmt.Errorf("proxy: %d bytes in one transfer", n)
	}
	return s.Target.Mem(addr, n)
}
