//go:build unix && !godeep

// Command uictl is the UI side of the UI link (docs/os/UILink.md) in Go:
// it starts godeep-hosted the way SqlSwift does, an AF_UNIX socketpair
// inherited as fd 3, then runs shell commands through the link.
//
//	uictl [-engine bin/darwin-arm64/godeep-hosted] [-host dir] 'ps' 'ls host:'
//
// It is the reference for native clients and the quick way to check the
// engine end without building the Swift app.
package uictl

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"github.com/darianmavgo/hostui/uilink"
)

func Main() {
	engine := flag.String("engine", "bin/"+runtime.GOOS+"-"+runtime.GOARCH+"/godeep", "godeep binary")
	host := flag.String("host", "", "directory mounted as host: (default: the current one)")
	timeout := flag.Duration("timeout", 30*time.Second, "per command")
	flag.Parse()
	if err := run(*engine, *host, *timeout, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "uictl:", err)
		os.Exit(1)
	}
}

func run(engine, host string, timeout time.Duration, cmds []string) error {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return err
	}
	// Our end must not leak into the child, or the child would hold its
	// own link open and never see us go.
	syscall.CloseOnExec(fds[0])
	syscall.SetNonblock(fds[0], true)
	ours := os.NewFile(uintptr(fds[0]), "ui")
	theirs := os.NewFile(uintptr(fds[1]), "engine")

	cmd := exec.Command(engine, "-headless", "-ui-fd", "3")
	cmd.ExtraFiles = []*os.File{theirs} // becomes fd 3
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if host != "" {
		cmd.Env = append(os.Environ(), "GODEEP_HOST_DIR="+host)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	theirs.Close() // the child has it now
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	c, err := uilink.NewClient(ours, func(f func()) bool { go f(); return true })
	if err != nil {
		return err
	}
	c.OnNotice = func(m string, p json.RawMessage) { fmt.Fprintf(os.Stderr, "notice %s %s\n", m, p) }

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	h, err := c.Hello(ctx, "uictl", "")
	cancel()
	if err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	fmt.Fprintf(os.Stderr, "uictl: linked to %s %s (protocol %d)\n", h.Name, h.Version, h.Proto)

	for _, line := range cmds {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		err := c.Call(ctx, "exec", map[string]string{"cmd": line}, nil, func(m string, p json.RawMessage) {
			var ev struct {
				Data string `json:"data"`
			}
			json.Unmarshal(p, &ev)
			fmt.Print(ev.Data)
		})
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "uictl: %s: %v\n", line, err)
		}
	}

	// Closing our end is the whole shutdown protocol: the engine sees EOF.
	start := time.Now()
	c.Close()
	select {
	case err := <-exited:
		fmt.Fprintf(os.Stderr, "uictl: engine exited %v after the link closed (%v)\n", time.Since(start).Round(time.Millisecond), err)
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		return fmt.Errorf("engine still running 10 s after the link closed")
	}
	return nil
}
