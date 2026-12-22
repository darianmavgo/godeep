package gooutside

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// eachLoopback runs fn over IPv4 loopback and IPv6 loopback; the IPv6 run is
// skipped on a host without ::1.
func eachLoopback(t *testing.T, fn func(t *testing.T, host string)) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			pc, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
			if err != nil {
				t.Skipf("udp %s loopback unavailable: %v", host, err)
			}
			pc.Close()
			fn(t, host)
		})
	}
}

func TestGoOutsideMTLSAndServerPinning(t *testing.T) {
	eachLoopback(t, testGoOutsideMTLSAndServerPinning)
}

func testGoOutsideMTLSAndServerPinning(t *testing.T, host string) {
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

	srvPC, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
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
	cliPC, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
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
	badPC, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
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

func TestPut(t *testing.T) { eachLoopback(t, testPut) }

func testPut(t *testing.T, host string) {
	srvPC, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("udp loopback unavailable in sandbox: %v", err)
	}
	defer srvPC.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan []byte, 1)
	go func() {
		_ = Serve(ctx, srvPC, Handlers{
			Put: func(_ context.Context, path string, size int64, r io.Reader) error {
				if path == "bad:x" {
					return errors.New("read-only volume")
				}
				if path == "short:x" { // a handler that stops early yet says it stored the file
					_, err := io.ReadFull(r, make([]byte, size/2))
					return err
				}
				b, err := io.ReadAll(r)
				got <- append([]byte(path+"="), b...)
				return err
			},
		})
	}()
	cliPC, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer cliPC.Close()
	dctx, dcancel := context.WithTimeout(ctx, 5*time.Second)
	defer dcancel()
	cl, err := Dial(dctx, cliPC, srvPC.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	data := make([]byte, 3<<20+7) // several flow-control windows
	rand.Read(data)
	if err := cl.Put(dctx, "GODEEPDATA:/godeep/latest/Image.gz", bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if b := <-got; !bytes.Equal(b, append([]byte("GODEEPDATA:/godeep/latest/Image.gz="), data...)) {
		t.Fatalf("stored %d bytes, not what was sent", len(b))
	}
	if err := cl.Put(dctx, "bad:x", bytes.NewReader(data[:10]), 10); err == nil || !strings.Contains(err.Error(), "read-only volume") {
		t.Fatalf("want the handler's error, got %v", err)
	}
	if err := cl.Put(dctx, "short:x", bytes.NewReader(data[:10]), 10); err == nil || !strings.Contains(err.Error(), "stored 5 of 10") {
		t.Fatalf("want stored 5 of 10, got %v", err)
	}
	if err := cl.Put(dctx, "x:y", bytes.NewReader(data[:10]), 11); err == nil || !strings.Contains(err.Error(), "read 10 of 11") {
		t.Fatalf("want a short-read error, got %v", err)
	}
	if err := cl.Put(dctx, "x:y", bytes.NewReader(nil), MaxPut+1); err == nil {
		t.Fatal("sent over MaxPut")
	}
}

func TestAgentStream(t *testing.T) { eachLoopback(t, testAgentStream) }

func testAgentStream(t *testing.T, host string) {
	srvPC, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("udp loopback unavailable in sandbox: %v", err)
	}
	defer srvPC.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = Serve(ctx, srvPC, Handlers{
			Agent: func(_ context.Context, req AgentRequest, send func(AgentEvent) error) error {
				if req.Prompt == "fail" {
					return errors.New("host agy failed")
				}
				if err := send(AgentEvent{Kind: "text", Text: "hello "}); err != nil {
					return err
				}
				return send(AgentEvent{Kind: "text", Text: req.Agent + ":" + req.Prompt})
			},
		})
	}()

	cliPC, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer cliPC.Close()
	dctx, dcancel := context.WithTimeout(ctx, 5*time.Second)
	defer dcancel()
	cl, err := Dial(dctx, cliPC, srvPC.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	var got strings.Builder
	if err := cl.Agent(dctx, AgentRequest{Agent: "agy", Prompt: "ping"}, func(ev AgentEvent) {
		if ev.Kind == "text" {
			got.WriteString(ev.Text)
		}
	}); err != nil {
		t.Fatalf("Agent: %v", err)
	}
	if got.String() != "hello agy:ping" {
		t.Fatalf("streamed = %q, want %q", got.String(), "hello agy:ping")
	}
	if err := cl.Agent(dctx, AgentRequest{Agent: "agy", Prompt: "fail"}, nil); err == nil || !strings.Contains(err.Error(), "host agy failed") {
		t.Fatalf("want remote error, got %v", err)
	}
}

func TestSecretsStream(t *testing.T) { eachLoopback(t, testSecretsStream) }

func testSecretsStream(t *testing.T, host string) {
	srvPub, srvPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cliPub, cliPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srvPC, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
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
			Secrets: func(_ context.Context, peer PeerInfo, req SecretsRequest) (SecretsBundle, error) {
				if len(peer.PubKey) == 0 {
					return SecretsBundle{}, errors.New("unauthenticated peer")
				}
				if req.Provider == "denied" {
					return SecretsBundle{}, errors.New("provider denied")
				}
				return SecretsBundle{
					Secrets: map[string]SecretItem{
						"GEMINI_API_KEY": {Value: "AIzaPeerSecret123456", Source: "peer", Updated: time.Unix(1_700_000_000, 0).UTC()},
					},
					Config: map[string]map[string]string{
						"antigravity": {"project": "peer-proj"},
					},
				}, nil
			},
		})
	}()

	cliPC, err := net.ListenPacket("udp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer cliPC.Close()
	dctx, dcancel := context.WithTimeout(ctx, 5*time.Second)
	defer dcancel()
	cl, err := DialWithConfig(dctx, cliPC, srvPC.LocalAddr().String(), ClientConfig{
		ClientKey: cliPriv,
		ServerKey: srvPub,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	bundle, err := cl.FetchSecrets(dctx, SecretsRequest{Provider: "antigravity"})
	if err != nil {
		t.Fatalf("FetchSecrets: %v", err)
	}
	if bundle.Secrets["GEMINI_API_KEY"].Value != "AIzaPeerSecret123456" || bundle.Config["antigravity"]["project"] != "peer-proj" {
		t.Fatalf("unexpected bundle: %+v", bundle)
	}
	if _, err := cl.FetchSecrets(dctx, SecretsRequest{Provider: "denied"}); err == nil || !strings.Contains(err.Error(), "provider denied") {
		t.Fatalf("expected denied error, got %v", err)
	}
}
