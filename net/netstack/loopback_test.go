package netstack

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// A machine without any network reaches itself, over TCP and UDP, by address and
// by name, and nothing else.
func TestLoopback(t *testing.T) {
	st, err := NewLocal()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	for _, c := range []struct {
		listen, dial string
		ok           bool
	}{
		{"127.0.0.1:80", "127.0.0.1:80", true},
		{"127.0.0.1:81", "localhost:81", true},
		{"localhost:82", "app.localhost:82", true},
		{":83", "127.0.0.1:83", true},
		{"0.0.0.0:84", "127.0.0.1:84", true},
		{"[::1]:85", "[::1]:85", true},
		{"127.0.0.1:86", "127.0.0.1:87", false}, // nobody there
		{"127.0.0.1:88", "[::1]:88", false},
		{"127.0.0.1:89", "192.0.2.1:89", false}, // no network
	} {
		l, err := st.Listen(ctx, "tcp", c.listen)
		if err != nil {
			t.Errorf("listen on %s: %v", c.listen, err)
			continue
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "from "+r.RemoteAddr) })}
		go srv.Serve(l)
		client := &http.Client{Transport: &http.Transport{DialContext: st.Dial, DisableKeepAlives: true}, Timeout: 3 * time.Second}
		res, err := client.Get("http://" + c.dial + "/")
		if (err == nil) != c.ok {
			t.Errorf("%s from %s: %v", c.listen, c.dial, err)
		}
		if err == nil {
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			host, _, _ := net.SplitHostPort(string(b[len("from "):]))
			if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
				t.Errorf("%s: %s", c.dial, b)
			}
		}
		srv.Close()
	}
	if _, _, err := st.Ping(ctx, "localhost", 1, 8); err != nil {
		t.Error(err)
	}
	if _, _, err := st.Ping(ctx, "::1", 1, 8); err == nil {
		t.Error("IPv6 ping")
	}
	for _, addr := range []string{"127.0.0.1:53", "[::1]:53"} {
		pc, err := st.ListenPacket(ctx, "udp", addr)
		if err != nil {
			t.Fatal(err)
		}
		c, err := st.Dial(ctx, "udp", addr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte("hello"))
		_ = pc.SetReadDeadline(time.Now().Add(3 * time.Second))
		b := make([]byte, 10)
		if n, _, err := pc.ReadFrom(b); string(b[:n]) != "hello" {
			t.Errorf("udp %s: %q, %v", addr, b[:n], err)
		}
		c.Close()
		pc.Close()
	}
}

func TestLocalHas(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:80": true, "127.9.9.9:1": true, "[::1]:80": true, "[::ffff:127.0.0.1]:80": true, "localhost:80": true, "LOCALHOST.:80": true, "a.b.localhost:80": true,
		":80": false, "0.0.0.0:80": false, "[::]:80": false, "192.168.1.2:80": false, "mylocalhost:80": false, "localhost.example.com:80": false, "localhost": false,
	} {
		if got := (Local{}).Has(addr); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
}
