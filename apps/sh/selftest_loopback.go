package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"godeep/kernel/proc"
)

// testLoopback serves on 127.0.0.1 and calls there, through the shell's network
// and through Go's own net package, and by the address that other computers
// use, where nobody may answer.
func testLoopback(ctx context.Context, env Env) error {
	if env.Net == nil {
		return skipf("no network capability")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	l, err := env.Net.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer l.Close()
	const hello = "from this machine\n"
	server := env.Table.Spawn(ctx, 0, proc.Spec{Name: "loopbackTest", Main: func(context.Context, *proc.Proc) error {
		for {
			c, err := l.Accept()
			if err != nil {
				return nil
			}
			_, _ = io.WriteString(c, hello)
			_ = c.Close()
		}
	}})
	defer server.Kill()
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		return err
	}
	var std net.Dialer
	for name, dial := range map[string]func(context.Context, string, string) (net.Conn, error){"the shell's network": env.Net.Dial, "package net": std.DialContext} {
		for _, host := range []string{"127.0.0.1", "localhost"} {
			c, err := dial(ctx, "tcp", net.JoinHostPort(host, port))
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			b, err := io.ReadAll(c)
			_ = c.Close()
			if string(b) != hello {
				return fmt.Errorf("%s: %s says %q, %v", name, host, b, err)
			}
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ip, ok := a.(*net.IPNet)
		if !ok || ip.IP.To4() == nil || ip.IP.IsLoopback() {
			continue
		}
		dctx, stop := context.WithTimeout(ctx, 3*time.Second)
		c, err := env.Net.Dial(dctx, "tcp", net.JoinHostPort(ip.IP.String(), port))
		stop()
		if err == nil {
			_ = c.Close()
			return errors.New("what listens on 127.0.0.1 answers at " + ip.IP.String())
		}
	}
	return nil
}
