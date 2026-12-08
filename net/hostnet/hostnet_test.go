package hostnet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"godeep/kernel/cap"
)

func TestHostAddr(t *testing.T) {
	for in, want := range map[string]string{":22": "[::1]:2222", "0.0.0.0:8080": "[::1]:8080", ":0": "[::1]:0"} {
		if got, err := HostAddr(in); err != nil || got != want {
			t.Errorf("HostAddr(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestListenPacketEphemeralWildcard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Outbound ephemeral UDP socket must not be trapped on ::1.
	pc, err := Net{}.ListenPacket(ctx, "udp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if ip := pc.LocalAddr().(*net.UDPAddr).IP; ip.IsLoopback() {
		t.Fatalf("ListenPacket(\":0\") bound loopback %v; outbound peers would be unreachable", ip)
	}

	// Explicit loopback ephemeral and fixed ports remain confined to loopback.
	lp, err := Net{}.ListenPacket(ctx, "udp", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lp.Close()
	if ip := lp.LocalAddr().(*net.UDPAddr).IP; !ip.IsLoopback() || ip.To4() != nil {
		t.Fatalf("ListenPacket(\"[::1]:0\") bound %v; want ::1", ip)
	}
}

func TestListenPacketKeepsExplicitUnicast(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 2001:db8::/32 (documentation) is not a local address. Binding it must
	// fail because the socket asked for that address. Success would mean the
	// host was rewritten to loopback.
	pc, err := Net{}.ListenPacket(ctx, "udp", "[2001:db8::1]:9")
	if err == nil {
		pc.Close()
		t.Fatal(`ListenPacket("[2001:db8::1]:9") succeeded; the host was rewritten to loopback`)
	}

	// A wildcard fixed port stays on loopback. ":0" is the outbound exception.
	free, err := net.ListenPacket("udp6", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.LocalAddr().(*net.UDPAddr).Port
	free.Close()
	lp, err := Net{}.ListenPacket(ctx, "udp", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer lp.Close()
	if ip := lp.LocalAddr().(*net.UDPAddr).IP; !ip.IsLoopback() {
		t.Fatalf("ListenPacket(0.0.0.0:%d) bound %v; wildcard fixed ports stay on loopback", port, ip)
	}
}

func TestListenClosesWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	l, err := Net{}.Listen(ctx, "tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Net{}.Dial(context.Background(), "tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	done := make(chan struct{})
	go func() { l.Accept(); l.Accept(); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Accept still blocked")
	}
}

func TestListenAddrInUse(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	l1, err := Net{}.Listen(ctx, "tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l1.Close()

	l2, err := Net{}.Listen(ctx, "tcp", l1.Addr().String())
	if err == nil {
		l2.Close()
		t.Fatalf("second Listen(%s) succeeded", l1.Addr())
	}
	if !errors.Is(err, cap.ErrAddrInUse) {
		t.Fatalf("second Listen(%s) err = %v, want cap.ErrAddrInUse", l1.Addr(), err)
	}
}

func TestListenPacketAddrInUse(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pc1, err := Net{}.ListenPacket(ctx, "udp", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc1.Close()

	pc2, err := Net{}.ListenPacket(ctx, "udp", pc1.LocalAddr().String())
	if err == nil {
		pc2.Close()
		t.Fatalf("second ListenPacket(%s) succeeded", pc1.LocalAddr())
	}
	if !errors.Is(err, cap.ErrAddrInUse) {
		t.Fatalf("second ListenPacket(%s) err = %v, want cap.ErrAddrInUse", pc1.LocalAddr(), err)
	}
}

func TestIPv4Refused(t *testing.T) {
	ctx := context.Background()
	for _, try := range []func() error{
		func() error { _, err := Net{}.Listen(ctx, "tcp4", ":0"); return err },
		func() error { _, err := Net{}.Listen(ctx, "tcp", "127.0.0.1:0"); return err },
		func() error { _, err := Net{}.Dial(ctx, "tcp", "127.0.0.1:9"); return err },
		func() error { _, err := Net{}.Dial(ctx, "udp", "[::ffff:127.0.0.1]:9"); return err },
		func() error { _, err := Net{}.ListenPacket(ctx, "udp", "127.0.0.1:0"); return err },
		func() error { _, err := Net{}.ListenPacket(ctx, "udp4", ":0"); return err },
	} {
		if err := try(); !errors.Is(err, ErrIPv4) {
			t.Errorf("err = %v, want ErrIPv4", err)
		}
	}
}
