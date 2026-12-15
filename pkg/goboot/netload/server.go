package netload

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
)

// ErrBooted is returned from Serve after a successful reboot request so the
// accept loop can exit cleanly (the machine is about to reset).
var ErrBooted = errors.New("netload: reboot requested")

// Server answers netload requests on one connection.
type Server struct {
	Store  Store
	Booter Booter
	Listen string // advertised in Status
}

// ServeConn handles one client until EOF or a fatal framing error.
func (s *Server) ServeConn(rw io.ReadWriter) error {
	for {
		h, body, err := ReadFrame(rw)
		if err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		rep, boot, err := s.handle(h, body)
		if err != nil {
			_ = WriteFrame(rw, CmdReply, 0, EncodeReply(Reply{Status: StatusIO, Message: err.Error()}))
			return err
		}
		if err := WriteFrame(rw, CmdReply, 0, EncodeReply(rep)); err != nil {
			return err
		}
		if boot && s.Booter != nil {
			if err := s.Booter.Boot(); err != nil {
				return err
			}
			return ErrBooted
		}
	}
}

func (s *Server) handle(h Header, body []byte) (Reply, bool, error) {
	switch h.Cmd {
	case CmdHello:
		return Reply{Status: StatusOK, Message: fmt.Sprintf("goboot-netload/%d", Version)}, false, nil
	case CmdPut:
		return s.put(h.Flags, body)
	case CmdSelect:
		slot, err := DecodeSelectBody(body)
		if err != nil {
			return Reply{Status: StatusBadSlot, Message: err.Error()}, false, nil
		}
		if err := s.Store.Select(slot); err != nil {
			return Reply{Status: StatusIO, Message: err.Error()}, false, nil
		}
		return Reply{Status: StatusOK, Message: "selected " + string(slot)}, h.Flags&FlagBootAfter != 0, nil
	case CmdStatus:
		st, err := s.Store.Status()
		if err != nil {
			return Reply{Status: StatusIO, Message: err.Error()}, false, nil
		}
		if st.Listen == "" {
			st.Listen = s.Listen
		}
		return Reply{Status: StatusOK, Message: FormatStatus(st)}, false, nil
	case CmdBoot:
		if s.Booter == nil {
			return Reply{Status: StatusBusy, Message: "reboot not available"}, false, nil
		}
		return Reply{Status: StatusOK, Message: "booting"}, true, nil
	default:
		return Reply{Status: StatusBadReq, Message: fmt.Sprintf("unknown cmd %d", h.Cmd)}, false, nil
	}
}

func (s *Server) put(flags uint32, body []byte) (Reply, bool, error) {
	p, err := DecodePutBody(body)
	if err != nil {
		return Reply{Status: StatusBadReq, Message: err.Error()}, false, nil
	}
	gz, raw, err := PrepareImage(p.Image)
	if err != nil {
		return Reply{Status: StatusBadImg, Message: err.Error()}, false, nil
	}
	p.Image = gz
	sum := sha256.Sum256(p.Image)
	info := InfoText(p.Slot, raw, len(p.Image), sum, p.Built, p.From)
	if err := s.Store.WriteSlot(p.Slot, p.Image, info); err != nil {
		return Reply{Status: StatusIO, Message: err.Error()}, false, nil
	}
	msg := fmt.Sprintf("wrote %s (%d bytes)", p.Slot, len(p.Image))
	if flags&FlagSelectAfter != 0 {
		if err := s.Store.Select(p.Slot); err != nil {
			return Reply{Status: StatusIO, Message: err.Error()}, false, nil
		}
		msg += "; selected"
	}
	return Reply{Status: StatusOK, Message: msg}, flags&FlagBootAfter != 0, nil
}

// Serve accepts connections on ln one at a time until Accept fails.
// One client at a time is enough for a bootloader push; no goroutines.
func (s *Server) Serve(ln net.Listener) error {
	if s.Listen == "" {
		s.Listen = ln.Addr().String()
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		err = s.ServeConn(c)
		c.Close()
		if err == nil {
			continue
		}
		if errors.Is(err, ErrBooted) {
			return nil
		}
		return err
	}
}
