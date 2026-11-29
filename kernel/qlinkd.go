package kernel

import (
	"context"
	"fmt"
	"io"

	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/pkg/qlink"
	"godeep/programs/sh"
)

// startQlinkd starts godeep's unified QUIC peer server on UDP :5640 once the
// network stack is ready.
func startQlinkd(ctx context.Context, tab *proc.Table, mgr *dev.Manager, env sh.Env) {
	if env.Net == nil {
		return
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
			})
		},
	})
}
