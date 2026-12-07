package uilink

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

// Client is the UI's end in Go: the reference for other languages'
// clients (SqlSwift's GoDeepLink follows it) and what the tests drive.
type Client struct {
	rw io.ReadWriteCloser

	wmu sync.Mutex // one frame at a time

	mu      sync.Mutex
	next    uint64
	pending map[uint64]*pending
	err     error         // why the link ended
	done    chan struct{} // closed when the read loop ends

	// OnNotice receives unsolicited events (id 0), on the read loop: it
	// must not block.
	OnNotice func(method string, params json.RawMessage)
}

type pending struct {
	onEvent func(method string, params json.RawMessage)
	reply   chan Msg // 1-buffered
}

// RemoteError is an error the engine replied with.
type RemoteError struct{ Msg string }

func (e *RemoteError) Error() string { return e.Msg }

// NewClient starts reading rw with goFn (in godeep: a wrapped p.Go) and
// returns. Set OnNotice before any notice can arrive, i.e. before the
// first call.
func NewClient(rw io.ReadWriteCloser, goFn func(func()) bool) (*Client, error) {
	c := &Client{rw: rw, pending: map[uint64]*pending{}, done: make(chan struct{})}
	if !goFn(c.readLoop) {
		return nil, errors.New("uilink: cannot start the client's reader")
	}
	return c, nil
}

func (c *Client) readLoop() {
	var err error
	for {
		var m Msg
		m, err = ReadFrame(c.rw)
		if err != nil {
			break
		}
		if m.T != TEvent && m.T != TReply {
			continue
		}
		if m.ID == 0 {
			if m.T == TEvent && c.OnNotice != nil {
				c.OnNotice(m.M, m.P)
			}
			continue
		}
		c.mu.Lock()
		p := c.pending[m.ID]
		if p != nil && m.T == TReply {
			delete(c.pending, m.ID)
		}
		c.mu.Unlock()
		if p == nil {
			continue // a call the caller gave up on
		}
		if m.T == TEvent {
			if p.onEvent != nil {
				p.onEvent(m.M, m.P)
			}
			continue
		}
		p.reply <- m
	}
	c.mu.Lock()
	if errors.Is(err, io.EOF) {
		err = ErrClosed
	}
	c.err = err
	c.mu.Unlock()
	close(c.done)
}

// Hello must be the first call.
func (c *Client) Hello(ctx context.Context, name, version string) (Hello, error) {
	var h Hello
	err := c.Call(ctx, "hello", Hello{Proto: Proto, Name: name, Version: version}, &h, nil)
	return h, err
}

// Call runs method with params, decodes the result into result (nil:
// ignore it) and passes the call's events to onEvent, on the read loop.
// If ctx ends first, the engine is told to cancel and Call returns ctx's
// error at once.
func (c *Client) Call(ctx context.Context, method string, params, result any, onEvent func(string, json.RawMessage)) error {
	var p json.RawMessage
	if params != nil {
		var err error
		if p, err = json.Marshal(params); err != nil {
			return err
		}
	}
	pd := &pending{onEvent: onEvent, reply: make(chan Msg, 1)}
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.next++
	id := c.next
	c.pending[id] = pd
	c.mu.Unlock()

	if err := c.write(Msg{T: TCall, ID: id, M: method, P: p}); err != nil {
		c.forget(id)
		return err
	}
	select {
	case m := <-pd.reply:
		if m.E != "" {
			return &RemoteError{m.E}
		}
		if result != nil && len(m.R) > 0 {
			return json.Unmarshal(m.R, result)
		}
		return nil
	case <-ctx.Done():
		c.forget(id)
		c.write(Msg{T: TCancel, ID: id})
		return ctx.Err()
	case <-c.done:
		c.mu.Lock()
		err := c.err
		c.mu.Unlock()
		return err
	}
}

func (c *Client) forget(id uint64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Client) write(m Msg) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return WriteFrame(c.rw, m)
}

// Close closes the link; the engine sees EOF.
func (c *Client) Close() error { return c.rw.Close() }

// Done is closed when the link has ended (Err says why).
func (c *Client) Done() <-chan struct{} { return c.done }

// Err is why the link ended (nil while it is up).
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}
