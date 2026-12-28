//go:build linux || darwin

package godev

import (
	"context"
	"fmt"
	"net"
	"time"

	"godeep/board/hosted"
	"github.com/darianmavgo/hostui/hostipc"
)

// stopDaemon asks a running godeep --tray to shut down, so the app opened
// next starts the godeep just built. Everything it keeps is in godeep.db,
// so nothing is lost; a native window open on it reconnects.
func stopDaemon() error {
	path, err := hosted.ControlSocketPath()
	if err != nil {
		return nil // no runtime dir: no daemon
	}
	ping := func() (*hostipc.PingResult, bool) {
		conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
		if err != nil {
			return nil, false
		}
		c := hostipc.NewClient(conn, func(fn func(context.Context)) bool { go fn(context.Background()); return true })
		defer c.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var p hostipc.PingResult
		if err := c.Call(ctx, "daemon.ping", nil, &p); err != nil {
			return nil, false
		}
		return &p, true
	}
	p, up := ping()
	if !up {
		return nil
	}
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err != nil {
		return nil
	}
	c := hostipc.NewClient(conn, func(fn func(context.Context)) bool { go fn(context.Background()); return true })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = c.Call(ctx, "daemon.shutdown", nil, nil) // it may close the connection before answering
	cancel()
	c.Close()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if _, up := ping(); !up {
			fmt.Printf("stopped godeep --tray (pid %d)\n", p.HostPid)
			return nil
		}
	}
	return fmt.Errorf("godeep --tray (pid %d) did not stop within 10 s; stop it and try again", p.HostPid)
}
