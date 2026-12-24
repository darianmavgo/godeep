package sh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

type pipeNet struct {
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

func (p pipeNet) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	return p.dial(ctx, network, addr)
}

func (p pipeNet) Listen(_ context.Context, network, addr string) (net.Listener, error) {
	return nil, net.ErrClosed
}

// bufferedPipe returns a pair of in-memory net.Conns with a write buffer so
// synchronous SSH banner exchanges don't deadlock like unbuffered net.Pipe.
func bufferedPipe() (net.Conn, net.Conn) {
	a2b := newBufChan()
	b2a := newBufChan()
	return &bufConn{r: b2a, w: a2b}, &bufConn{r: a2b, w: b2a}
}

type bufChan struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    bytes.Buffer
	closed bool
}

func newBufChan() *bufChan {
	b := &bufChan{}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *bufChan) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.buf.Len() == 0 && !b.closed {
		b.cond.Wait()
	}
	if b.buf.Len() == 0 {
		return 0, io.EOF
	}
	return b.buf.Read(p)
}

func (b *bufChan) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	n, err := b.buf.Write(p)
	b.cond.Broadcast()
	return n, err
}

func (b *bufChan) Close() error {
	b.mu.Lock()
	b.closed = true
	b.cond.Broadcast()
	b.mu.Unlock()
	return nil
}

type bufConn struct {
	r, w *bufChan
}

func (c *bufConn) Read(p []byte) (int, error)         { return c.r.Read(p) }
func (c *bufConn) Write(p []byte) (int, error)        { return c.w.Write(p) }
func (c *bufConn) Close() error                       { c.r.Close(); return c.w.Close() }
func (c *bufConn) LocalAddr() net.Addr                { return &net.TCPAddr{} }
func (c *bufConn) RemoteAddr() net.Addr               { return &net.TCPAddr{} }
func (c *bufConn) SetDeadline(t time.Time) error      { return nil }
func (c *bufConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *bufConn) SetWriteDeadline(t time.Time) error { return nil }

func TestSSHClient(t *testing.T) {
	// Generate host key and client key.
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}

	clientPub, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSSHPub, err := ssh.NewPublicKey(clientPub)
	if err != nil {
		t.Fatal(err)
	}
	pemBlock, err := ssh.MarshalPrivateKey(clientPriv, "")
	if err != nil {
		t.Fatal(err)
	}
	clientKeyPEM := pem.EncodeToMemory(pemBlock)

	asked := 0 // for a password; one connection at a time
	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			asked++
			if c.User() == "alice" && string(pass) == "secret" {
				return nil, nil
			}
			return nil, ssh.ErrNoAuth
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == "alice" && bytes.Equal(key.Marshal(), clientSSHPub.Marshal()) {
				return nil, nil
			}
			return nil, ssh.ErrNoAuth
		},
	}
	serverCfg.AddHostKey(hostSigner)

	serveOne := func(serverConn net.Conn) {
		defer serverConn.Close()
		_, chans, reqs, err := ssh.NewServerConn(serverConn, serverCfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for newCh := range chans {
			if newCh.ChannelType() != "session" {
				newCh.Reject(ssh.UnknownChannelType, "unsupported")
				continue
			}
			ch, requests, err := newCh.Accept()
			if err != nil {
				continue
			}
			go func() {
				defer ch.Close()
				for req := range requests {
					if req.Type == "exec" && len(req.Payload) >= 4 {
						cmd := string(req.Payload[4:])
						req.Reply(true, nil)
						ch.Write([]byte("remote:" + cmd + "\n"))
						ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
						return
					}
					req.Reply(false, nil)
				}
			}()
		}
	}

	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ram := memfs.New("ram")
	if err := ram.WriteFile("id_ed25519", clientKeyPEM); err != nil {
		t.Fatal(err)
	}
	ns.Mount("ram", ram)
	ns.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	pn := pipeNet{
		dial: func(_ context.Context, _, _ string) (net.Conn, error) {
			c, s := bufferedPipe()
			go serveOne(s)
			return c, nil
		},
	}

	var out bytes.Buffer
	env := Env{
		Net: pn,
		FS:  ns,
		Sh:  NewState(),
		Out: &out,
	}

	// 1. Public-key auth + remote command.
	if err := runLine(ctx, env, nil, "ssh -i /ram/id_ed25519 alice@host.local echo hi"); err != nil {
		t.Fatalf("ssh key auth failed: %v (out=%q)", err, out.String())
	}
	if got := strings.TrimSpace(out.String()); !strings.HasPrefix(got, "ssh: host.local is new") || !strings.HasSuffix(got, "\nremote:echo hi") {
		t.Fatalf("ssh key output = %q, want %q", got, "remote:echo hi")
	}

	// 2. Password auth + remote command.
	out.Reset()
	if err := runLine(ctx, env, nil, "ssh -pw secret alice@host.local uname -a"); err != nil {
		t.Fatalf("ssh password auth failed: %v (out=%q)", err, out.String())
	}
	if got := strings.TrimSpace(out.String()); got != "remote:uname -a" {
		t.Fatalf("ssh password output = %q, want %q", got, "remote:uname -a")
	}
	if asked != 1 {
		t.Errorf("the server was given a password %d times", asked)
	}

	// 3. A server whose key has changed gets no password.
	if err := (&hostKeys{st: mustDB(t, ctx, env)}).change(ctx, func(string) string {
		return "host.local " + string(ssh.MarshalAuthorizedKey(clientSSHPub))
	}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err = runLine(ctx, env, nil, "ssh -pw secret alice@host.local uname -a")
	if err == nil || !strings.Contains(out.String(), "HAS CHANGED") || asked != 1 {
		t.Errorf("a changed server: %v, %q, asked %d times", err, out.String(), asked)
	}
	if err := runLine(ctx, env, nil, "ssh -R host.local"); err != nil {
		t.Error(err)
	}
	if err := runLine(ctx, env, nil, "ssh -pw secret alice@host.local uname -a"); err != nil {
		t.Errorf("after ssh -R: %v", err)
	}
}

func mustDB(t *testing.T, ctx context.Context, env Env) *settings.Store {
	t.Helper()
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	return st
}
