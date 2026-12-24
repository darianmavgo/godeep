package gooutside

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// serveWith runs a server that shows host, and returns its address.
func serveWith(t *testing.T, host *HostCert) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ServeWithConfig(ctx, pc, ServerConfig{Host: host}, Handlers{Exec: func(_ context.Context, cmd string, out io.Writer) error {
			_, err := io.WriteString(out, "ok:"+cmd)
			return err
		}})
	}()
	t.Cleanup(func() { cancel(); <-done; pc.Close() })
	return pc.LocalAddr().String()
}

// asks runs a command there; a nil key is a client that doesn't check, as all
// were before servers kept theirs.
func asks(t *testing.T, addr string, key ed25519.PublicKey) error {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := DialWithConfig(ctx, pc, addr, ClientConfig{ServerKey: key})
	if err != nil {
		return err
	}
	defer c.Close()
	out, err := c.Exec(ctx, "hi")
	if err != nil {
		return err
	}
	if string(out) != "ok:hi" {
		t.Errorf("answer %q", out)
	}
	return nil
}

func TestServerKeepsItsKey(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	open := func(context.Context) (*settings.Store, error) { return st, nil }
	var log strings.Builder
	logf := func(f string, a ...any) { log.WriteString(f) }
	var first Identity
	for start := range 2 {
		h, err := NewHostCert()
		if err != nil {
			t.Fatal(err)
		}
		addr := serveWith(t, h)
		if err := asks(t, addr, nil); err != nil { // before the database is there
			t.Fatal(err)
		}
		if err := h.Keep(t.Context(), open, logf); err != nil {
			t.Fatal(err)
		}
		id, err := StoredIdentity(t.Context(), st)
		if err != nil {
			t.Fatal(err)
		}
		if start == 0 {
			first = id
		}
		if err := asks(t, addr, first.Pub); err != nil {
			t.Errorf("start %d: a client that knows the key: %v", start, err)
		}
		if err := asks(t, addr, nil); err != nil {
			t.Errorf("start %d: an old client: %v", start, err)
		}
	}
}

// A server without its database, or with a damaged identity, runs with a
// temporary key, and leaves what is stored alone.
func TestServerWithoutIdentity(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := st.Put(t.Context(), settings.GoShareConfig, "identity", storedIdentity{Pub: "00", Priv: "zz"}); err != nil {
		t.Fatal(err)
	}
	for name, open := range map[string]func(context.Context) (*settings.Store, error){
		"no volume": func(context.Context) (*settings.Store, error) { return nil, errors.New("not mounted") },
		"no store":  func(context.Context) (*settings.Store, error) { return nil, nil },
		"damaged":   func(context.Context) (*settings.Store, error) { return st, nil },
	} {
		h, err := NewHostCert()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		said := ""
		if h.Keep(ctx, open, func(f string, _ ...any) { said += f }) == nil || !strings.Contains(said, "temporary") {
			t.Errorf("%s: no error, or not said: %q", name, said)
		}
		cancel()
		if err := asks(t, serveWith(t, h), nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	var kept storedIdentity
	if ok, err := st.Get(t.Context(), settings.GoShareConfig, "identity", &kept); !ok || err != nil || kept.Priv != "zz" {
		t.Error("the stored identity was written over")
	}
}
