package kernel

import (
	"context"
	"io"
	"unicode/utf8"

	"godeep/apps/sh"
	"godeep/kernel/proc"
	"github.com/darianmavgo/hostui/uilink"
)

// startUILink serves the native UI's link (docs/os/UILink.md) in the
// uilinkd Proc. gone is closed when the link ends: the UI exited or
// crashed, and the engine does not outlive its UI.
func startUILink(ctx context.Context, tab *proc.Table, env sh.Env, rw io.ReadWriteCloser) (gone <-chan struct{}) {
	g := make(chan struct{})
	tab.Spawn(ctx, 0, proc.Spec{
		Name: "uilinkd",
		Main: func(pctx context.Context, p *proc.Proc) error {
			defer close(g)
			srv := &uilink.Server{
				Name:    "godeep",
				Version: Version,
				Go: func(f func()) bool {
					return p.Go(func(context.Context) { f() })
				},
				Handlers: uiHandlers(tab, env),
			}
			err := srv.Serve(pctx, rw)
			if env.Log != nil {
				env.Log.Printf("uilinkd: link closed: %v", err)
			}
			return nil
		},
	})
	return g
}

// uiHandlers are the engine's methods. Add one per thing the UI asks of
// the engine; keep params and results plain JSON objects so a field can be
// added without a protocol bump.
func uiHandlers(tab *proc.Table, env sh.Env) map[string]uilink.Handler {
	return map[string]uilink.Handler{
		"ping": func(context.Context, *uilink.Call) (any, error) {
			return struct{}{}, nil
		},
		// exec runs one shell command line. Its output streams as "out"
		// events ({"data": text}); the reply is {"ok": true} or the error.
		"exec": func(ctx context.Context, c *uilink.Call) (any, error) {
			var req struct {
				Cmd string `json:"cmd"`
			}
			if err := c.Decode(&req); err != nil {
				return nil, err
			}
			out := &eventWriter{ctx: ctx, c: c}
			cmdEnv := env
			cmdEnv.TTY = nil
			cmdEnv.Out = out
			s := tab.Spawn(ctx, 0, proc.Spec{
				Name:   "ui-sh",
				Args:   []string{"-c", req.Cmd},
				Stdout: out,
				Main:   sh.Main(cmdEnv),
			})
			if err := s.Wait(ctx); err != nil {
				return nil, err
			}
			out.flush()
			return struct {
				OK bool `json:"ok"`
			}{true}, nil
		},
		"logs": func(context.Context, *uilink.Call) (any, error) {
			var text string
			if env.Log != nil {
				text = string(env.Log.Bytes())
			}
			return struct {
				Text string `json:"text"`
			}{text}, nil
		},
	}
}

// eventWriter turns a command's output into "out" events. JSON strings
// must be valid UTF-8, so a rune split across writes is held back for the
// next one.
type eventWriter struct {
	ctx  context.Context
	c    *uilink.Call
	tail []byte
}

func (w *eventWriter) Write(b []byte) (int, error) {
	buf := append(w.tail, b...)
	n := completeRunes(buf)
	w.tail = append([]byte(nil), buf[n:]...)
	if n > 0 {
		if err := w.emit(buf[:n]); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

// completeRunes is how much of b can be sent without splitting a UTF-8
// sequence: all of it, unless it ends inside one.
func completeRunes(b []byte) int {
	for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
		if utf8.RuneStart(b[len(b)-i]) {
			if !utf8.FullRune(b[len(b)-i:]) {
				return len(b) - i
			}
			break
		}
	}
	return len(b)
}

func (w *eventWriter) flush() {
	if len(w.tail) > 0 {
		w.emit(w.tail)
		w.tail = nil
	}
}

func (w *eventWriter) emit(b []byte) error {
	return w.c.Emit(w.ctx, "out", struct {
		Data string `json:"data"`
	}{string(b)})
}
