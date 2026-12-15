package godev

import (
	"runtime"
)

// Hosted programs: the kernel as an ordinary process, the clipboard bridge,
// the log receiver, and the GoOutside client. The menu-bar and desktop apps
// live in macui.go, linux.go, windows.go and ios.go.

func init() {
	add("hosted-run", "run godeep as an ordinary program here (sshd on 127.0.0.1:$SSH_PORT); on macOS also bin/darwin-*/GoDeep.app and godeep.dmg", func(r *Run, _ []string) error {
		if err := r.Need("keys", "hosted"); err != nil {
			return err
		}
		bin := hostBin() + "/godeep" + exe(runtime.GOOS)
		if runtime.GOOS == "darwin" {
			if err := macApp(r, bin); err != nil {
				return err
			}
			if err := macDMG(r); err != nil {
				return err
			}
		}
		return r.Cmd(nil, r.Path(bin))
	})
	alias("macapp", "hosted-run")
	add("clipd", "macOS clipboard bridge for godeep (:5641)", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "clipd")
	})
	add("logrecv", "receive godeep's real-time logs, stacks and MJPEG", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "logrecv")
	})
	gooutside := func(sub string) func(r *Run, _ []string) error {
		return func(r *Run, _ []string) error {
			if sub == "" {
				sub = r.V("GOOUTSIDE_SUB")
			}
			args := []string{"run", "./cmd/godeep", "gooutside", r.V("GOOUTSIDE_ADDR"), sub}
			if sub == "exec" {
				cmd := r.V("CMD")
				if cmd == "" {
					cmd = "ps"
				}
				args = append(args, cmd)
			}
			return r.Go(nil, args...)
		}
	}
	add("gooutside", "godeep-hosted gooutside $GOOUTSIDE_SUB on $GOOUTSIDE_ADDR (exec: CMD, default ps)", gooutside(""))
	add("gooutside-view", "godeep-hosted gooutside view", gooutside("view"))
	add("gooutside-demo", "godeep-hosted gooutside demo", gooutside("demo"))
}
