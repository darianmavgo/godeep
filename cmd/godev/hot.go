package godev

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"time"
)

// Hot reload is air (github.com/air-verse/air, a tool in go.mod: go tool
// air), each target with its .air*.toml. godev only fills in what differs
// by host: the binary's name (.exe) and its arguments.
func init() {
	add("parallels-hot", "rebuild and reboot the Parallels VM whenever a .go/.s/.c/.h changes, under air (.air.toml; starts clipd)", func(r *Run, _ []string) error {
		startClipd(r)
		return r.Go(nil, "tool", "air", "-c", ".air.toml")
	})
	alias("hot", "parallels-hot")
	add("gofar-hot", "godeep gofar --gui on 127.0.0.1:8088 under air (.air.gofar.toml): rebuilt and restarted when apps/gofar or cmd/gofar changes", func(r *Run, _ []string) error {
		return airGodeep(r, ".air.gofar.toml", "bin/air-gofar/godeep", "gofar", "--gui", "--no-open", "-addr", "127.0.0.1:8088")
	})
	alias("hot-gofar", "gofar-hot")
	add("hosted-hot", "godeep under air (.air.hosted.toml): rebuilt and restarted whenever a .go/.s changes", func(r *Run, _ []string) error {
		return airGodeep(r, ".air.hosted.toml", "bin/air-hosted/godeep")
	})
	alias("hot-hosted", "hosted-hot")
	add("gooutside-hot", "godeep gooutside ($GOOUTSIDE_ADDR $GOOUTSIDE_SUB [CMD]) under air (.air.gooutside.toml): rerun when the client changes", func(r *Run, _ []string) error {
		args := []string{"gooutside", r.V("GOOUTSIDE_ADDR"), r.V("GOOUTSIDE_SUB")}
		if r.V("GOOUTSIDE_SUB") == "exec" {
			cmd := r.V("CMD")
			if cmd == "" {
				cmd = "ps"
			}
			args = append(args, cmd)
		}
		return airGodeep(r, ".air.gooutside.toml", "bin/air-gooutside/godeep", args...)
	})
	add("logrecv-hot", "godeep logrecv under air (.air.logrecv.toml): rebuilt and restarted whenever tools/logrecv changes", func(r *Run, _ []string) error {
		return airGodeep(r, ".air.logrecv.toml", "bin/air-logrecv/godeep", "logrecv")
	})
}

// airGodeep runs air with config, building ./cmd/godeep to out and running
// it with args.
func airGodeep(r *Run, config, out string, args ...string) error {
	bin := out + exe(runtime.GOOS)
	build := "go build -o " + bin + " ./cmd/godeep"
	if sha := gitShortCommit(r.root); sha != "" {
		build = "go build -ldflags \"-X godeep/kernel.Commit=" + sha + "\" -o " + bin + " ./cmd/godeep"
	}
	a := []string{"tool", "air", "-c", config, "-build.cmd", build, "-build.entrypoint", bin}
	if len(args) > 0 {
		a = append(a, "-build.args_bin", strings.Join(args, ","))
	}
	return r.Go(nil, a...)
}

// startClipd runs the clipboard bridge for the session unless something
// already listens on :5641. It ends with godev.
func startClipd(r *Run) {
	if c, err := net.DialTimeout("tcp", "127.0.0.1:5641", 200*time.Millisecond); err == nil {
		c.Close()
		return
	}
	c := r.cmdIn(r.root, "go", "run", "./cmd/godeep", "clipd")
	if err := c.Start(); err == nil {
		fmt.Fprintln(os.Stderr, "hot: clipd on :5641")
	}
}
