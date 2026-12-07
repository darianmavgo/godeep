package uilink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Handler answers one call. Its ctx ends when the UI cancels the call or
// the link closes; a handler must return promptly then (kernel rule).
// The result is marshalled to JSON as the reply's R.
type Handler func(ctx context.Context, c *Call) (any, error)

// Call is one request being served.
type Call struct {
	ID     uint64
	Method string
	Params json.RawMessage
	s      *session
}

// Decode unmarshals the call's params into v ("no params" leaves v as is).
func (c *Call) Decode(v any) error {
	if len(c.Params) == 0 {
		return nil
	}
	if err := json.Unmarshal(c.Params, v); err != nil {
		return fmt.Errorf("%s: bad params: %w", c.Method, err)
	}
	return nil
}

// Emit sends an event that belongs to this call (a piece of a stream). It
// blocks while the link's send queue is full, which is the backpressure:
// a producer that can drop or merge updates should do so before Emit.
func (c *Call) Emit(ctx context.Context, method string, v any) error {
	p, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.s.send(ctx, Msg{T: TEvent, ID: c.ID, M: method, P: p})
}

// Notice is an unsolicited event (id 0) for the UI.
type Notice struct {
	Method string
	Params any
}

// Server serves one UI link.
type Server struct {
	Name, Version string
	Handlers      map[string]Handler
	// Notices, if set, are forwarded to the UI as id-0 events, in order.
	Notices <-chan Notice
	// Go starts a goroutine: the writer, the notice forwarder and each
	// call. In godeep it wraps the serving Proc's p.Go, so the goroutines
	// are accounted to it; false means it refused (the Proc is dying or at
	// its goroutine limit). Required.
	Go func(func()) bool
}

// ErrClosed is returned by sends after the link is gone.
var ErrClosed = errors.New("uilink: link closed")

type session struct {
	out  chan Msg
	done <-chan struct{} // the link's context: closed when Serve stops

	mu    sync.Mutex
	calls map[uint64]context.CancelFunc
}

func (s *session) send(ctx context.Context, m Msg) error {
	select {
	case s.out <- m:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return ErrClosed
	}
}

// Serve runs the link on rw until the UI closes it (io.EOF: the UI is
// gone, which is how its exit or crash is seen), a read or write fails, or
// ctx ends. It closes rw when it returns, and waits for its calls.
func (srv *Server) Serve(ctx context.Context, rw io.ReadWriteCloser) error {
	if srv.Go == nil {
		return errors.New("uilink: Server.Go is nil")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// A blocked read returns only when rw closes: that is how cancel stops it.
	stop := context.AfterFunc(ctx, func() { rw.Close() })
	defer stop()
	defer rw.Close()

	s := &session{out: make(chan Msg, 64), done: ctx.Done(), calls: map[uint64]context.CancelFunc{}}
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel() // runs before wg.Wait: ends the calls and the writer

	var writeErr error
	wg.Add(1)
	if !srv.Go(func() {
		defer wg.Done()
		for {
			select {
			case m := <-s.out:
				if err := WriteFrame(rw, m); err != nil {
					writeErr = err
					cancel()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}) {
		wg.Done()
		return errors.New("uilink: cannot start the writer")
	}
	if srv.Notices != nil {
		wg.Add(1)
		if !srv.Go(func() {
			defer wg.Done()
			for {
				select {
				case n, ok := <-srv.Notices:
					if !ok {
						return
					}
					p, err := json.Marshal(n.Params)
					if err != nil {
						continue
					}
					if s.send(ctx, Msg{T: TEvent, M: n.Method, P: p}) != nil {
						return
					}
				case <-ctx.Done():
					return
				}
			}
		}) {
			wg.Done()
			return errors.New("uilink: cannot start the notice forwarder")
		}
	}

	helloDone := false
	for {
		m, err := ReadFrame(rw)
		if err != nil {
			if ctx.Err() != nil {
				wg.Wait() // writeErr is set before the writer's Done
				if writeErr != nil {
					return writeErr
				}
				return ctx.Err()
			}
			return err
		}
		switch m.T {
		case TCall:
			if m.ID == 0 {
				continue // nowhere to send the reply
			}
			if !helloDone {
				if m.M != "hello" {
					s.send(ctx, Msg{T: TReply, ID: m.ID, E: "hello first"})
					continue
				}
				var h Hello
				if err := json.Unmarshal(m.P, &h); err != nil || h.Proto != Proto {
					s.send(ctx, Msg{T: TReply, ID: m.ID, E: fmt.Sprintf("protocol %d not supported (engine speaks %d)", h.Proto, Proto)})
					continue
				}
				helloDone = true
				r, _ := json.Marshal(Hello{Proto: Proto, Name: srv.Name, Version: srv.Version})
				s.send(ctx, Msg{T: TReply, ID: m.ID, R: r})
				continue
			}
			srv.start(ctx, s, &wg, m)
		case TCancel:
			s.mu.Lock()
			if c := s.calls[m.ID]; c != nil {
				c()
			}
			s.mu.Unlock()
		default:
			// Unknown types are ignored so a newer UI can add some.
		}
	}
}

func (srv *Server) start(ctx context.Context, s *session, wg *sync.WaitGroup, m Msg) {
	h := srv.Handlers[m.M]
	if h == nil {
		s.send(ctx, Msg{T: TReply, ID: m.ID, E: "unknown method " + m.M})
		return
	}
	cctx, ccancel := context.WithCancel(ctx)
	s.mu.Lock()
	if _, dup := s.calls[m.ID]; dup {
		s.mu.Unlock()
		ccancel()
		s.send(ctx, Msg{T: TReply, ID: m.ID, E: "call id in use"})
		return
	}
	s.calls[m.ID] = ccancel
	s.mu.Unlock()

	done := func() {
		s.mu.Lock()
		delete(s.calls, m.ID)
		s.mu.Unlock()
		ccancel()
	}
	c := &Call{ID: m.ID, Method: m.M, Params: m.P, s: s}
	wg.Add(1)
	ok := srv.Go(func() {
		defer wg.Done()
		defer done()
		res, err := run(cctx, h, c)
		reply := Msg{T: TReply, ID: m.ID}
		if err == nil {
			reply.R, err = json.Marshal(res)
		}
		if err != nil {
			reply.R, reply.E = nil, err.Error()
		}
		// The reply goes out even after a cancel (the UI waits for it), but
		// not after the link is gone.
		s.send(ctx, reply)
	})
	if !ok {
		wg.Done()
		done()
		s.send(ctx, Msg{T: TReply, ID: m.ID, E: "engine busy: too many calls"})
	}
}

// run calls h, turning a panic into the call's error: one bad request must
// not take down the link (and with it the UI's view of the engine).
func run(ctx context.Context, h Handler, c *Call) (res any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: panic: %v", c.Method, r)
		}
	}()
	return h(ctx, c)
}
