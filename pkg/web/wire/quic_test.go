package wire

import (
	"context"
	stdtls "crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/quicvarint"
)

// list are the extensions of a hello, in order.
func list(t *testing.T, hello []byte) (ciphers []byte, ids []uint16, bodies map[uint16][]byte) {
	t.Helper()
	p := 4 + 34
	if hello[p] != 0 {
		t.Error("a session id over QUIC")
	}
	n := int(hello[p+1])<<8 | int(hello[p+2])
	ciphers = hello[p+3 : p+3+n]
	bodies = map[uint16][]byte{}
	for rest := hello[p+3+n+4:]; len(rest) > 0; {
		id, n := uint16(rest[0])<<8|uint16(rest[1]), int(rest[2])<<8|int(rest[3])
		ids, bodies[id] = append(ids, id), rest[4:4+n]
		rest = rest[4+n:]
	}
	return ciphers, ids, bodies
}

// What Chromium 162 sends to a server over QUIC, as captured from it.
func TestQUICHello(t *testing.T) {
	ours := &stdtls.Config{ServerName: "site.test", NextProtos: []string{"h3"}, MinVersion: stdtls.VersionTLS13}
	var before []uint16
	moved := false
	for range 20 {
		c := of(t, nil).OverQUIC("site.test:443")(&stdtls.QUICConfig{TLSConfig: ours})
		c.SetTransportParameters(slices.Concat([]byte{0x01, 4, 0x80, 0, 0x75, 0x30}, []byte{0x0c, 0}, []byte{0x0b, 1, 26}, []byte{0x20, 2, 0x7f, 0xff}, []byte{0x0f, 0}))
		ctx, cancel := context.WithCancel(t.Context())
		if err := c.Start(ctx); err != nil {
			t.Fatal(err)
		}
		e := c.NextEvent()
		if e.Kind != stdtls.QUICWriteData || e.Level != stdtls.QUICEncryptionLevelInitial {
			t.Fatalf("begins with %+v", e)
		}
		ciphers, ids, b := list(t, e.Data)
		if string(ciphers) != "\x13\x01\x13\x02\x13\x03" {
			t.Errorf("ciphers %x", ciphers)
		}
		moved = moved || before != nil && !slices.Equal(before, ids)
		before = slices.Clone(ids)
		slices.Sort(ids)
		if want := []uint16{0, 10, 13, 16, 27, 43, 45, 51, 0x39, 0x12e0, 0x44cd, 0xca34, 0xfe0d}; !slices.Equal(ids, want) {
			t.Errorf("extensions %x", ids)
		}
		for id, want := range map[uint16]string{16: "\x00\x03\x02h3", 17613: "\x00\x03\x02h3", 45: "\x01\x01", 43: "\x02\x03\x04", 10: "\x00\x08\x11\xec\x00\x18\x00\x1d\x00\x17", 27: "\x02\x00\x02", 0x12e0: "\x00\x00",
			13: "\x00\x16\x09\x04\x09\x05\x09\x06\x04\x03\x08\x04\x04\x01\x05\x03\x08\x05\x05\x01\x08\x06\x06\x01"} {
			if string(b[id]) != want {
				t.Errorf("extension %x is %x, not %x", id, b[id], want)
			}
		}
		if len(b[51]) != 1359 || len(b[0xca34]) != 186 {
			t.Errorf("%d bytes of keys, %d of trust anchors", len(b[51]), len(b[0xca34]))
		}
		params := map[uint64][]byte{}
		for p := b[0x39]; len(p) > 0; {
			id, n, _ := quicvarint.Parse(p)
			size, m, err := quicvarint.Parse(p[n:])
			if err != nil {
				t.Fatal(err)
			}
			if id%31 == 27 {
				id = 27
			}
			params[id], p = p[n+m:n+m+int(size)], p[n+m+int(size):]
		}
		if _, junk := params[27]; !junk || len(params) != 5 || string(params[1]) != "\x80\x00\x75\x30" || string(params[0x20]) != "\x80\x01\x00\x00" || len(params[0x11]) != 12 || params[0x0f] == nil {
			t.Errorf("parameters %x", params)
		}
		cancel()
		_ = c.Close()
	}
	if !moved {
		t.Error("the order is always the same")
	}
	if of(t, map[string]string{"tls.hello": "Go"}).OverQUIC("a:1") != nil {
		t.Error("Go's own hello was asked for")
	}
}

// Certificates and names are checked over QUIC too, and sessions go on.
func TestOverQUIC(t *testing.T) {
	ca := issue(t, authority, nil)
	good := issue(t, nil, ca)
	roots := x509.NewCertPool()
	roots.AddCert(ca.Leaf)
	l, err := quic.ListenAddr("127.0.0.1:0", &stdtls.Config{Certificates: []stdtls.Certificate{*good}, NextProtos: []string{"h3"}, CurvePreferences: []stdtls.CurveID{stdtls.CurveP256}}, &quic.Config{Allow0RTT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept(context.Background())
			if err != nil {
				return
			}
			s, err := c.OpenUniStream()
			if err == nil {
				_, _ = s.Write([]byte("x")) // after the session ticket
			}
		}
	}()
	s := of(t, nil)
	where := l.Addr().String()
	dial := func(roots *x509.CertPool, name, proto string, later time.Duration) (stdtls.ConnectionState, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c, err := quic.DialAddr(ctx, where, &stdtls.Config{RootCAs: roots, ServerName: name, NextProtos: []string{proto}, MinVersion: stdtls.VersionTLS13, Time: func() time.Time { return time.Now().Add(later) }}, &quic.Config{TLSClient: s.OverQUIC(net.JoinHostPort(name, "443"))})
		if err != nil {
			return stdtls.ConnectionState{}, err
		}
		in, err := c.AcceptUniStream(ctx)
		if err == nil {
			_, err = in.Read(make([]byte, 1))
		}
		time.Sleep(20 * time.Millisecond)
		st := c.ConnectionState().TLS
		_ = c.CloseWithError(0, "")
		return st, err
	}
	for i := range 3 {
		st, err := dial(roots, "example.test", "h3", 0)
		if err != nil || st.DidResume != (i > 0) || st.NegotiatedProtocol != "h3" || len(st.VerifiedChains) == 0 || st.Version != stdtls.VersionTLS13 {
			t.Errorf("%d: resumed %v, %q, %d chains: %v", i, st.DidResume, st.NegotiatedProtocol, len(st.VerifiedChains), err)
		}
	}
	alert := func(what string, err error) {
		t.Helper()
		if e, ok := errors.AsType[*quic.TransportError](err); !ok || !e.ErrorCode.IsCryptoError() {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err = dial(roots, "other.test", "h3", 0)
	alert("another name", err)
	_, err = dial(x509.NewCertPool(), "a.example.test", "h3", 0)
	alert("an unknown authority", err)
	_, err = dial(roots, "example.test", "h3", 2*time.Hour)
	alert("a certificate that has ended", err)
	_, err = dial(roots, "example.test", "other", 0)
	alert("no protocol for both", err)
}
