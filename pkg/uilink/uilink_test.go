//go:build unix && !godeep

package uilink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// socketpair is the transport the UI and godeep-hosted really use.
func socketpair(t *testing.T) (ui, engine *os.File) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := func(fd int, name string) *os.File {
		syscall.SetNonblock(fd, true) // pollable: Close wakes a blocked Read
		return os.NewFile(uintptr(fd), name)
	}
	ui, engine = f(fds[0], "ui"), f(fds[1], "engine")
	t.Cleanup(func() { ui.Close(); engine.Close() })
	return ui, engine
}

func goFn(f func()) bool { go f(); return true }

type link struct {
	c      *Client
	served chan error
	cancel context.CancelFunc
}

func start(t *testing.T, srv *Server) *link {
	t.Helper()
	ui, engine := socketpair(t)
	ctx, cancel := context.WithCancel(context.Background())
	srv.Go = goFn
	if srv.Name == "" {
		srv.Name = "godeep"
	}
	c, err := NewClient(ui, goFn)
	if err != nil {
		t.Fatal(err)
	}
	l := &link{c: c, served: make(chan error, 1), cancel: cancel}
	go func() { l.served <- srv.Serve(ctx, engine) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-l.served:
		case <-time.After(5 * time.Second):
			t.Error("Serve did not return after cancel")
		}
	})
	return l
}

func (l *link) hello(t *testing.T) {
	t.Helper()
	h, err := l.c.Hello(context.Background(), "test", "")
	if err != nil {
		t.Fatal(err)
	}
	if h.Proto != Proto || h.Name != "godeep" {
		t.Fatalf("hello = %+v", h)
	}
}

func TestFrameRoundTrip(t *testing.T) {
	var b bytes.Buffer
	in := Msg{T: TCall, ID: 7, M: "exec", P: json.RawMessage(`{"cmd":"ps"}`)}
	if err := WriteFrame(&b, in); err != nil {
		t.Fatal(err)
	}
	out, err := ReadFrame(&b)
	if err != nil {
		t.Fatal(err)
	}
	if out.T != in.T || out.ID != in.ID || out.M != in.M || string(out.P) != string(in.P) {
		t.Fatalf("got %+v", out)
	}
	if _, err := ReadFrame(&b); err != io.EOF {
		t.Fatalf("empty: %v", err)
	}
}

func TestFrameLimits(t *testing.T) {
	if _, err := ReadFrame(bytes.NewReader([]byte{0xff, 0xff, 0xff, 0xff})); !errors.Is(err, ErrFrameTooBig) {
		t.Fatalf("huge length: %v", err)
	}
	if _, err := ReadFrame(bytes.NewReader([]byte{0, 0, 0, 9, '{'})); err != io.ErrUnexpectedEOF {
		t.Fatalf("short body: %v", err)
	}
	if _, err := ReadFrame(bytes.NewReader([]byte{0, 0, 0, 1, '{'})); err == nil {
		t.Fatal("bad JSON accepted")
	}
	big := Msg{T: TEvent, P: json.RawMessage(`"` + strings.Repeat("x", MaxFrame) + `"`)}
	if err := WriteFrame(io.Discard, big); !errors.Is(err, ErrFrameTooBig) {
		t.Fatalf("write huge: %v", err)
	}
}

func TestHelloFirstAndVersion(t *testing.T) {
	l := start(t, &Server{Handlers: map[string]Handler{
		"ping": func(context.Context, *Call) (any, error) { return "pong", nil },
	}})
	ctx := context.Background()
	if err := l.c.Call(ctx, "ping", nil, nil, nil); err == nil || !strings.Contains(err.Error(), "hello first") {
		t.Fatalf("call before hello: %v", err)
	}
	if err := l.c.Call(ctx, "hello", Hello{Proto: Proto + 1}, nil, nil); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("wrong proto: %v", err)
	}
	l.hello(t)
	var s string
	if err := l.c.Call(ctx, "ping", nil, &s, nil); err != nil || s != "pong" {
		t.Fatalf("ping = %q, %v", s, err)
	}
	var re *RemoteError
	if err := l.c.Call(ctx, "nope", nil, nil, nil); !errors.As(err, &re) {
		t.Fatalf("unknown method: %v", err)
	}
}

// Events of a call arrive in order and before its reply.
func TestStreamOrder(t *testing.T) {
	const n = 500
	l := start(t, &Server{Handlers: map[string]Handler{
		"count": func(ctx context.Context, c *Call) (any, error) {
			for i := 0; i < n; i++ {
				if err := c.Emit(ctx, "n", i); err != nil {
					return nil, err
				}
			}
			return n, nil
		},
	}})
	l.hello(t)
	var got []int
	var total int
	err := l.c.Call(context.Background(), "count", nil, &total, func(m string, p json.RawMessage) {
		var i int
		json.Unmarshal(p, &i)
		got = append(got, i) // read loop only: no lock needed
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != n || len(got) != n {
		t.Fatalf("total %d, %d events", total, len(got))
	}
	for i, v := range got {
		if v != i {
			t.Fatalf("event %d = %d", i, v)
		}
	}
}

// Many calls at once: each gets its own reply.
func TestConcurrentCalls(t *testing.T) {
	l := start(t, &Server{Handlers: map[string]Handler{
		"echo": func(ctx context.Context, c *Call) (any, error) {
			var s string
			return s, c.Decode(&s)
		},
	}})
	l.hello(t)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			want := strings.Repeat("a", i)
			var got string
			if err := l.c.Call(context.Background(), "echo", want, &got, nil); err != nil || got != want {
				t.Errorf("echo %d: %q, %v", i, got, err)
			}
		}()
	}
	wg.Wait()
}

// Cancelling a call cancels the handler's context.
func TestCancel(t *testing.T) {
	stopped := make(chan error, 1)
	l := start(t, &Server{Handlers: map[string]Handler{
		"block": func(ctx context.Context, c *Call) (any, error) {
			<-ctx.Done()
			stopped <- ctx.Err()
			return nil, ctx.Err()
		},
	}})
	l.hello(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := l.c.Call(ctx, "block", nil, nil, nil); err != context.DeadlineExceeded {
		t.Fatalf("call: %v", err)
	}
	select {
	case err := <-stopped:
		if err != context.Canceled {
			t.Fatalf("handler saw %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("handler not cancelled")
	}
	if err := l.c.Call(context.Background(), "hello", Hello{Proto: Proto}, nil, nil); err == nil {
		t.Fatal("second hello should be an unknown method")
	}
}

func TestPanicIsAnError(t *testing.T) {
	l := start(t, &Server{Handlers: map[string]Handler{
		"boom": func(context.Context, *Call) (any, error) { panic("bad") },
		"ok":   func(context.Context, *Call) (any, error) { return 1, nil },
	}})
	l.hello(t)
	if err := l.c.Call(context.Background(), "boom", nil, nil, nil); err == nil || !strings.Contains(err.Error(), "panic: bad") {
		t.Fatalf("boom: %v", err)
	}
	if err := l.c.Call(context.Background(), "ok", nil, nil, nil); err != nil {
		t.Fatalf("link died after a panic: %v", err)
	}
}

func TestNotices(t *testing.T) {
	notices := make(chan Notice)
	l := start(t, &Server{Notices: notices, Handlers: map[string]Handler{}})
	got := make(chan string, 3)
	l.c.OnNotice = func(m string, p json.RawMessage) { got <- m + " " + string(p) }
	l.hello(t)
	for _, n := range []Notice{{"a", 1}, {"b", "x"}, {"c", nil}} {
		notices <- n
	}
	for _, want := range []string{"a 1", `b "x"`, "c null"} {
		select {
		case g := <-got:
			if g != want {
				t.Fatalf("notice %q, want %q", g, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("notice lost")
		}
	}
}

// The UI going away (its end closed: exit or crash) ends Serve with EOF
// and cancels the calls in flight.
func TestUIGone(t *testing.T) {
	stopped := make(chan struct{})
	l := start(t, &Server{Handlers: map[string]Handler{
		"block": func(ctx context.Context, c *Call) (any, error) {
			<-ctx.Done()
			close(stopped)
			return nil, nil
		},
	}})
	l.hello(t)
	go l.c.Call(context.Background(), "block", nil, nil, nil)
	time.Sleep(10 * time.Millisecond)
	l.c.Close()
	select {
	case err := <-l.served:
		if err != io.EOF {
			t.Fatalf("Serve: %v", err)
		}
		l.served <- err // for Cleanup
	case <-time.After(5 * time.Second):
		t.Fatal("Serve still running after the UI closed")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("call not cancelled when the UI left")
	}
}

// The engine going away ends every waiting call on the UI side.
func TestEngineGone(t *testing.T) {
	l := start(t, &Server{Handlers: map[string]Handler{
		"block": func(ctx context.Context, c *Call) (any, error) { <-ctx.Done(); return nil, nil },
	}})
	l.hello(t)
	errc := make(chan error, 1)
	go func() { errc <- l.c.Call(context.Background(), "block", nil, nil, nil) }()
	time.Sleep(10 * time.Millisecond)
	l.cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("call: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call still waiting after the engine left")
	}
	<-l.c.Done()
}

// A refused goroutine (Proc at its limit) is a "busy" reply, not a hang.
func TestGoRefused(t *testing.T) {
	var mu sync.Mutex
	allowed := 1 // the writer only
	ui, engine := socketpair(t)
	srv := &Server{Name: "godeep", Handlers: map[string]Handler{
		"ping": func(context.Context, *Call) (any, error) { return nil, nil },
	}, Go: func(f func()) bool {
		mu.Lock()
		defer mu.Unlock()
		if allowed == 0 {
			return false
		}
		allowed--
		go f()
		return true
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx, engine) }()
	c, _ := NewClient(ui, goFn)
	if _, err := c.Hello(ctx, "test", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Call(ctx, "ping", nil, nil, nil); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("ping: %v", err)
	}
	cancel()
	<-served
}
