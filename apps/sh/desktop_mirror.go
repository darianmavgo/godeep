package sh

import (
	"context"
	"fmt"
	"io"
	"time"

	"godeep/kernel/ipc"
	"godeep/kernel/proc"
	"godeep/kernel/vt"
)

// DesktopMirrorPort is the ipc.Namespace port published by a running desktop
// so remote sessions (such as apps/sshd) can open a live mirrored terminal
// window on the GoDeep screen.
const DesktopMirrorPort = "desktop.mirror"

// MirrorRequest asks the desktop to open a live terminal window mirroring a
// remote session's output (and optionally accepting local keyboard input).
type MirrorRequest struct {
	Title string
	In    chan byte // optional; keyboard input from the desktop window goes here
}

// MirrorResponse returns the io.Writer that paints into the desktop window
// and a Close function that closes the window when the remote session ends.
type MirrorResponse struct {
	Out   io.Writer
	Close func()
}

// OpenDesktopMirror asks a running desktop on ports to open a live mirrored
// terminal window. It returns ok=false cleanly if no desktop is running.
func OpenDesktopMirror(ctx context.Context, ports *ipc.Namespace, title string, in chan byte) (io.Writer, func(), bool) {
	if ports == nil {
		return nil, nil, false
	}
	port, err := ipc.Lookup[MirrorRequest, MirrorResponse](ports, DesktopMirrorPort)
	if err != nil {
		return nil, nil, false
	}
	cctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	resp, err := port.Call(cctx, MirrorRequest{Title: title, In: in})
	if err != nil || resp.Out == nil {
		return nil, nil, false
	}
	closeFn := resp.Close
	if closeFn == nil {
		closeFn = func() {}
	}
	return resp.Out, closeFn, true
}

// startMirrorPort publishes DesktopMirrorPort on dk.env.Ports while the
// desktop is running and serves MirrorRequests by opening live vt.Term windows.
func (dk *desktop) startMirrorPort(ctx context.Context) func() {
	if dk.env.Ports == nil {
		return func() {}
	}
	port := ipc.NewPort[MirrorRequest, MirrorResponse](DesktopMirrorPort)
	unpub, err := dk.env.Ports.Publish(port)
	if err != nil {
		return func() {}
	}
	dk.parent.Go(func(pctx context.Context) {
		_ = port.Serve(pctx, func(_ context.Context, req MirrorRequest) (MirrorResponse, error) {
			return dk.openMirrorWindow(req)
		})
	})
	return unpub
}

func (dk *desktop) openMirrorWindow(req MirrorRequest) (MirrorResponse, error) {
	winCtx, winCancel := context.WithCancel(dk.ctx)
	sz := dk.m.Size()
	st := dk.style.Load()
	pad, th := st.pad, st.theme
	cw, ch := st.mono.Advance, st.mono.Height
	availW := sz.X - 2*th.GapsOut - 2*th.BorderW
	availH := sz.Y - th.TopBarH - 2*th.GapsOut - 2*th.BorderW - th.TitleH
	cols := max(20, (availW-2*pad)/cw)
	rows := max(5, (availH-2*pad)/ch)
	if !th.Tiling {
		cols, rows = min(cols, 100), min(rows, 30)
		availW, availH = cols*cw+2*pad, rows*ch+2*pad
	}
	w, h := max(1, availW), max(1, availH)
	title := req.Title
	if title == "" {
		title = "ssh"
	}
	win, err := dk.m.NewWindowOn(winCtx, title, w, h, 0)
	if err != nil {
		winCancel()
		return MirrorResponse{}, err
	}
	screen := vt.New(cols, rows)
	in := req.In
	if in == nil {
		in = make(chan byte, 64)
	}
	t := &terminal{p: dk.parent, in: in, win: win, screen: screen}
	dk.mu.Lock()
	dk.n++
	name := fmt.Sprintf("ssh%d", dk.n)
	dk.terms[win] = t
	dk.mu.Unlock()

	dk.env.Table.Spawn(winCtx, dk.parent.PID, proc.Spec{Name: name, Main: func(pctx context.Context, p *proc.Proc) error {
		defer func() {
			dk.mu.Lock()
			delete(dk.terms, win)
			dk.mu.Unlock()
			winCancel()
		}()
		p.Go(func(context.Context) { dk.render(pctx, t, win, screen, name, func(int, int) {}) })
		select {
		case <-win.CloseRequests():
		case <-pctx.Done():
		}
		return nil
	}})

	return MirrorResponse{
		Out:   &safeMirrorWriter{w: screen},
		Close: winCancel,
	}, nil
}

// safeMirrorWriter wraps vt.Term so writes from an SSH session never fail the
// SSH channel if the desktop mirror window closes early.
type safeMirrorWriter struct {
	w io.Writer
}

func (s *safeMirrorWriter) Write(p []byte) (int, error) {
	_, _ = s.w.Write(p)
	return len(p), nil
}
