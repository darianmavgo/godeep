// Package gooutside implements godeep's unified QUIC peer-to-peer protocol
// (ALPN "godeep-gooutside/1") over a single TLS 1.3 multiplexed UDP connection.
//
// One gooutside connection replaces separate HTTP/TCP services for remote command
// exec, live log streaming, live screen frames, and clipboard sync.
package gooutside

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	ALPN        = "godeep-gooutside/1"
	DefaultPort = 5640
)

// StreamType is the 1-byte header starting every gooutside bidirectional stream.
const (
	StreamExec  byte = 1 // client -> server: uint16 len + cmd; server -> client: stdout/stderr
	StreamLog   byte = 2 // server -> client: live dmesg / kernel log bytes
	StreamFrame byte = 3 // server -> client: uint32 len + JPEG frame bytes
	StreamClip  byte = 4 // client -> server: op (0=get, 1=set) + uint32 len + data
	StreamType  byte = 5 // client -> server: uint16 len + bytes typed into focused terminal
	StreamKey   byte = 6 // client -> server: uint16 hidCode + uint8 mods (KeyDown+KeyUp)
	StreamPut   byte = 7 // client -> server: uint16 len + path, uint64 size, size bytes; server -> client: "ok\n" or "error: ...\n"
)

// MaxPut is the largest file a Put sends (a gzipped kernel is ~20 MB).
const MaxPut = 512 << 20

// Handlers are the server-side callbacks wired by godeep's kernel.
type Handlers struct {
	Exec    func(ctx context.Context, cmd string, out io.Writer) error
	Logs    func(ctx context.Context) []byte
	Frame   func(ctx context.Context) []byte
	ClipGet func() []byte
	ClipSet func([]byte)
	Type    func([]byte)
	Key     func(code uint16, mods byte)
	// Put writes size bytes from r to path (a godeep VOLUME:PATH); it must
	// read all of them, and return only once they're stored.
	Put func(ctx context.Context, path string, size int64, r io.Reader) error
}

// ServerTLSConfig generates an ephemeral Ed25519 TLS 1.3 config for gooutside.
func ServerTLSConfig() (*tls.Config, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}},
		NextProtos:   []string{ALPN},
		MinVersion:   tls.VersionTLS13,
	}, nil
}

// ClientTLSConfig returns a TLS 1.3 client config for gooutside peers.
func ClientTLSConfig() *tls.Config {
	return &tls.Config{
		InsecureSkipVerify: true,
		NextProtos:         []string{ALPN},
		MinVersion:         tls.VersionTLS13,
	}
}

// Serve accepts gooutside QUIC connections on pc until ctx is canceled.
func Serve(ctx context.Context, pc net.PacketConn, h Handlers) error {
	return ServeWithConfig(ctx, pc, ServerConfig{}, h)
}

// ServeWithConfig accepts gooutside QUIC connections with mTLS and stream limits.
func ServeWithConfig(ctx context.Context, pc net.PacketConn, cfg ServerConfig, h Handlers) error {
	tlsCfg, err := ServerTLSConfigWith(cfg)
	if err != nil {
		return err
	}
	maxStreams := cfg.MaxIncomingStreams
	if maxStreams <= 0 {
		maxStreams = 64
	}
	tr := &quic.Transport{Conn: pc}
	defer tr.Close()

	ln, err := tr.Listen(tlsCfg, &quic.Config{
		MaxIdleTimeout:     60 * time.Second,
		KeepAlivePeriod:    15 * time.Second,
		MaxIncomingStreams: maxStreams,
	})
	if err != nil {
		return err
	}
	defer ln.Close()

	for {
		conn, err := ln.Accept(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go handleConn(ctx, conn, h)
	}
}

func handleConn(ctx context.Context, conn *quic.Conn, h Handlers) {
	defer conn.CloseWithError(0, "done")
	for {
		st, err := conn.AcceptStream(ctx)
		if err != nil {
			return
		}
		go handleStream(ctx, st, h)
	}
}

func handleStream(ctx context.Context, st *quic.Stream, h Handlers) {
	defer st.Close()
	var hdr [1]byte
	if _, err := io.ReadFull(st, hdr[:]); err != nil {
		return
	}
	switch hdr[0] {
	case StreamExec:
		var n uint16
		if err := binary.Read(st, binary.BigEndian, &n); err != nil {
			return
		}
		cmdBuf := make([]byte, n)
		if _, err := io.ReadFull(st, cmdBuf); err != nil {
			return
		}
		if h.Exec != nil {
			if err := h.Exec(ctx, string(cmdBuf), st); err != nil {
				fmt.Fprintf(st, "error: %v\n", err)
			}
		}
	case StreamLog:
		if h.Logs != nil {
			_, _ = st.Write(h.Logs(ctx))
		}
	case StreamFrame:
		var frame []byte
		if h.Frame != nil {
			frame = h.Frame(ctx)
		}
		_ = binary.Write(st, binary.BigEndian, uint32(len(frame)))
		if len(frame) > 0 {
			_, _ = st.Write(frame)
		}
	case StreamClip:
		var op [1]byte
		if _, err := io.ReadFull(st, op[:]); err != nil {
			return
		}
		switch op[0] {
		case 0: // get
			var data []byte
			if h.ClipGet != nil {
				data = h.ClipGet()
			}
			_ = binary.Write(st, binary.BigEndian, uint32(len(data)))
			if len(data) > 0 {
				_, _ = st.Write(data)
			}
		case 1: // set
			var n uint32
			if err := binary.Read(st, binary.BigEndian, &n); err != nil || n > 4<<20 {
				return
			}
			data := make([]byte, n)
			if _, err := io.ReadFull(st, data); err != nil {
				return
			}
			if h.ClipSet != nil {
				h.ClipSet(data)
			}
			_, _ = st.Write([]byte{0})
		}
	case StreamType:
		var n uint16
		if err := binary.Read(st, binary.BigEndian, &n); err != nil {
			return
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(st, buf); err != nil {
			return
		}
		if h.Type != nil {
			h.Type(buf)
		}
		_, _ = st.Write([]byte{0})
	case StreamPut:
		if err := servePut(ctx, st, h.Put); err != nil {
			fmt.Fprintf(st, "error: %v\n", err)
		} else {
			io.WriteString(st, "ok\n")
		}
	case StreamKey:
		var code uint16
		var mods [1]byte
		if err := binary.Read(st, binary.BigEndian, &code); err != nil {
			return
		}
		if _, err := io.ReadFull(st, mods[:]); err != nil {
			return
		}
		if h.Key != nil {
			h.Key(code, mods[0])
		}
		_, _ = st.Write([]byte{0})
	}
}

func servePut(ctx context.Context, st io.Reader, put func(context.Context, string, int64, io.Reader) error) error {
	var n uint16
	if err := binary.Read(st, binary.BigEndian, &n); err != nil {
		return err
	}
	path := make([]byte, n)
	if _, err := io.ReadFull(st, path); err != nil {
		return err
	}
	var size uint64
	if err := binary.Read(st, binary.BigEndian, &size); err != nil {
		return err
	}
	if size > MaxPut {
		return fmt.Errorf("%d bytes: over the %d-byte limit", size, MaxPut)
	}
	if put == nil {
		return errors.New("this peer takes no files")
	}
	r := &countReader{r: io.LimitReader(st, int64(size))}
	if err := put(ctx, string(path), int64(size), r); err != nil {
		return err
	}
	if r.n != int64(size) {
		return fmt.Errorf("stored %d of %d bytes", r.n, size)
	}
	return nil
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Client is a connected gooutside peer.
type Client struct {
	tr   *quic.Transport
	conn *quic.Conn
}

// Dial connects to a gooutside server at addr ("host:5640").
func Dial(ctx context.Context, pc net.PacketConn, addr string) (*Client, error) {
	return DialWithConfig(ctx, pc, addr, ClientConfig{})
}

// DialWithConfig connects to a gooutside server with optional mTLS and server key pinning.
func DialWithConfig(ctx context.Context, pc net.PacketConn, addr string, cfg ClientConfig) (*Client, error) {
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := ClientTLSConfigWith(cfg)
	if err != nil {
		return nil, err
	}
	tr := &quic.Transport{Conn: pc}
	conn, err := tr.Dial(ctx, udpAddr, tlsCfg, &quic.Config{
		MaxIdleTimeout:  30 * time.Second,
		KeepAlivePeriod: 10 * time.Second,
	})
	if err != nil {
		tr.Close()
		return nil, err
	}
	return &Client{tr: tr, conn: conn}, nil
}

// Close shuts down the QUIC connection and transport.
func (c *Client) Close() error {
	_ = c.conn.CloseWithError(0, "bye")
	return c.tr.Close()
}

// Exec runs cmd on the remote peer and returns its combined output.
func (c *Client) Exec(ctx context.Context, cmd string) ([]byte, error) {
	if len(cmd) > 65535 {
		return nil, errors.New("gooutside: command too long")
	}
	st, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := st.Write([]byte{StreamExec}); err != nil {
		return nil, err
	}
	if err := binary.Write(st, binary.BigEndian, uint16(len(cmd))); err != nil {
		return nil, err
	}
	if _, err := st.Write([]byte(cmd)); err != nil {
		return nil, err
	}
	_ = st.Close() // half-close write side
	return io.ReadAll(st)
}

// Logs fetches the remote peer's kernel log.
// Put sends size bytes from r to the peer's path and returns once the peer
// stored them.
func (c *Client) Put(ctx context.Context, path string, r io.Reader, size int64) error {
	if len(path) > 65535 {
		return errors.New("gooutside: path too long")
	}
	if size < 0 || size > MaxPut {
		return fmt.Errorf("gooutside: %d bytes: over the %d-byte limit", size, MaxPut)
	}
	st, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	hdr := []byte{StreamPut}
	hdr = binary.BigEndian.AppendUint16(hdr, uint16(len(path)))
	hdr = append(hdr, path...)
	hdr = binary.BigEndian.AppendUint64(hdr, uint64(size))
	if _, err := st.Write(hdr); err != nil {
		return err
	}
	if n, err := io.Copy(st, io.LimitReader(r, size)); err != nil {
		return err
	} else if n != size {
		st.CancelWrite(1)
		return fmt.Errorf("gooutside: put %s: read %d of %d bytes", path, n, size)
	}
	_ = st.Close()
	resp, err := io.ReadAll(st)
	if err != nil {
		return err
	}
	if line := strings.TrimSpace(string(resp)); line != "ok" {
		return fmt.Errorf("gooutside: put %s: %s", path, strings.TrimPrefix(line, "error: "))
	}
	return nil
}

func (c *Client) Logs(ctx context.Context) ([]byte, error) {
	st, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := st.Write([]byte{StreamLog}); err != nil {
		return nil, err
	}
	_ = st.Close()
	return io.ReadAll(st)
}

// Frame fetches a live JPEG screenshot from the remote peer.
func (c *Client) Frame(ctx context.Context) ([]byte, error) {
	st, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := st.Write([]byte{StreamFrame}); err != nil {
		return nil, err
	}
	_ = st.Close()
	var n uint32
	if err := binary.Read(st, binary.BigEndian, &n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(st, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// Type injects raw bytes into the remote peer's focused terminal.
func (c *Client) Type(ctx context.Context, text string) error {
	if len(text) > 65535 {
		return errors.New("gooutside: text too long")
	}
	st, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	if _, err := st.Write([]byte{StreamType}); err != nil {
		return err
	}
	if err := binary.Write(st, binary.BigEndian, uint16(len(text))); err != nil {
		return err
	}
	if _, err := st.Write([]byte(text)); err != nil {
		return err
	}
	_ = st.Close()
	var ack [1]byte
	_, err = io.ReadFull(st, ack[:])
	return err
}

// Key injects a HID key press+release (code + modifier bitmask) into the
// remote peer's desktop window manager.
func (c *Client) Key(ctx context.Context, code uint16, mods byte) error {
	st, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	if _, err := st.Write([]byte{StreamKey}); err != nil {
		return err
	}
	if err := binary.Write(st, binary.BigEndian, code); err != nil {
		return err
	}
	if _, err := st.Write([]byte{mods}); err != nil {
		return err
	}
	_ = st.Close()
	var ack [1]byte
	_, err = io.ReadFull(st, ack[:])
	return err
}
