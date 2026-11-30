package qlink

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"testing"
	"time"
)

func TestQlinkMTLSAndServerPinning(t *testing.T) {
	srvPub, srvPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cliPub, cliPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, badPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	srvPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("udp loopback unavailable in sandbox: %v", err)
	}
	defer srvPC.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = ServeWithConfig(ctx, srvPC, ServerConfig{
			HostKey:        srvPriv,
			AuthorizedKeys: []ed25519.PublicKey{cliPub},
		}, Handlers{
			Exec: func(_ context.Context, cmd string, out io.Writer) error {
				_, err := io.WriteString(out, "ok:"+cmd)
				return err
			},
		})
	}()

	addr := srvPC.LocalAddr().String()

	// 1. Authorized client with pinned server key succeeds.
	cliPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer cliPC.Close()

	dctx, dcancel := context.WithTimeout(ctx, 3*time.Second)
	defer dcancel()
	cl, err := DialWithConfig(dctx, cliPC, addr, ClientConfig{
		ClientKey: cliPriv,
		ServerKey: srvPub,
	})
	if err != nil {
		t.Fatalf("authorized DialWithConfig failed: %v", err)
	}
	out, err := cl.Exec(dctx, "ping")
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if string(out) != "ok:ping" {
		t.Fatalf("Exec got %q, want ok:ping", string(out))
	}
	cl.Close()

	// 2. Unauthorized client is rejected by mTLS (either during Dial or on first stream).
	badPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer badPC.Close()
	if badCl, err := DialWithConfig(dctx, badPC, addr, ClientConfig{
		ClientKey: badPriv,
		ServerKey: srvPub,
	}); err == nil {
		defer badCl.Close()
		if out, err := badCl.Exec(dctx, "ping"); err == nil {
			t.Fatalf("expected unauthorized client to be rejected, but Exec succeeded: %q", string(out))
		}
	}
}
