package kernel

import (
	"context"
	"fmt"
	"io"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/input"
	"godeep/kernel/proc"
	"godeep/pkg/qlink"
	"godeep/programs/sh"
)

const qlinkInputCompat = "godeep,qlink-input"

func init() {
	dev.Register(dev.Driver{
		Compatible: qlinkInputCompat,
		Run: func(ctx context.Context, d *dev.Device) error {
			b, ok := d.Node.Config.(*input.Broadcaster)
			if !ok || b == nil {
				b = &input.Broadcaster{}
			}
			d.Ready(b)
			<-ctx.Done()
			return nil
		},
	})
}

type byteTyper interface {
	TypeBytes([]byte)
}

// startQlinkd starts godeep's unified QUIC peer server on UDP :5640 once the
// network stack is ready.
func startQlinkd(ctx context.Context, tab *proc.Table, mgr *dev.Manager, env sh.Env, conInput InputHandler, qKeys *input.Broadcaster) {
	if env.Net == nil {
		return
	}
	var typer byteTyper
	if t, ok := conInput.(byteTyper); ok {
		typer = t
	}

	tab.Spawn(ctx, 0, proc.Spec{
		Name: "qlinkd",
		Main: func(pctx context.Context, _ *proc.Proc) error {
			n, err := cap.Ready(pctx, env.Net)
			if err != nil {
				return nil
			}
			pc, err := cap.ListenPacket(pctx, n, "udp", fmt.Sprintf(":%d", qlink.DefaultPort))
			if err != nil {
				if env.Log != nil {
					env.Log.Printf("qlinkd: listen udp :%d: %v", qlink.DefaultPort, err)
				}
				return err
			}
			defer pc.Close()
			if env.Log != nil {
				env.Log.Printf("qlinkd: listening on udp :%d (QUIC ALPN %s)", qlink.DefaultPort, qlink.ALPN)
			}

			dbg := newDebugRecorder(DebugConfig{Enabled: true}, mgr, env.FS, env.Log, nil)
			return qlink.Serve(pctx, pc, qlink.Handlers{
				Exec: func(ectx context.Context, cmd string, out io.Writer) error {
					cmdEnv := env
					cmdEnv.TTY = nil
					cmdEnv.Out = out
					s := tab.Spawn(ectx, 0, proc.Spec{
						Name:   "qlink-sh",
						Args:   []string{"-c", cmd},
						Stdout: out,
						Main:   sh.Main(cmdEnv),
					})
					return s.Wait(ectx)
				},
				Logs: func(context.Context) []byte {
					if env.Log == nil {
						return nil
					}
					return env.Log.Bytes()
				},
				Frame: func(context.Context) []byte {
					dbg.lastHash = 0 // always return fresh frame on demand
					b, _ := dbg.captureFrame()
					return b
				},
				Type: func(b []byte) {
					if typer != nil {
						typer.TypeBytes(b)
					}
				},
				Key: func(code uint16, mods byte) {
					now := time.Now()
					qKeys.Send(input.Event{Kind: input.KeyDown, Code: code, Mods: mods, Time: now})
					qKeys.Send(input.Event{Kind: input.KeyUp, Code: code, Mods: mods, Time: now})
				},
			})
		},
	})
}
