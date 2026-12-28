//go:build !godeep

package hosted

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"sync"

	"godeep/fs/hostdir"
	"godeep/kernel"
	"godeep/kernel/entropy"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/net/hostnet"
	"github.com/darianmavgo/hostui/hostipc"
)

// EmbeddedConfig configures an in-process hosted kernel instance (used on iOS
// and in single-process hosts where spawning a separate --tray daemon is not
// permitted or desired).
type EmbeddedConfig struct {
	Info          string
	DataDir       string // mounted as GODEEPDATA: (also sets GODEEP_USER_DATA when non-empty)
	HostDir       string // mounted as host:
	GoOutsideAddr string // defaults to "127.0.0.1:0" when empty
	NoNet         bool
}

type embeddedAddr string

func (a embeddedAddr) Network() string { return "embedded" }
func (a embeddedAddr) String() string  { return string(a) }

// ConnListener is an in-process net.Listener fed by AcceptConn.
type ConnListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
	addr   embeddedAddr
}

// NewConnListener constructs a channel-backed net.Listener.
func NewConnListener(addr string) *ConnListener {
	if addr == "" {
		addr = "in-process"
	}
	return &ConnListener{
		conns:  make(chan net.Conn, 16),
		closed: make(chan struct{}),
		addr:   embeddedAddr(addr),
	}
}

func (l *ConnListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

// AcceptConn hands an established connection to the listener's Accept loop.
func (l *ConnListener) AcceptConn(c net.Conn) error {
	if c == nil {
		return net.ErrClosed
	}
	select {
	case <-l.closed:
		_ = c.Close()
		return net.ErrClosed
	default:
	}
	select {
	case l.conns <- c:
		return nil
	case <-l.closed:
		_ = c.Close()
		return net.ErrClosed
	}
}

func (l *ConnListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
		for {
			select {
			case c := <-l.conns:
				_ = c.Close()
			default:
				return
			}
		}
	})
	return nil
}

func (l *ConnListener) Addr() net.Addr { return l.addr }

// Embedded represents a godeep kernel running inside the host UI process,
// serving pkg/hostipc over ConnListener.
type Embedded struct {
	ln       *ConnListener
	hub      *hostipc.UIHub
	shut     chan struct{}
	stopOnce sync.Once
	done     chan struct{}

	mu      sync.Mutex
	bootErr error
}

// StartEmbedded boots kernel.Boot (passed as boot) inside a kernel thread,
// without spawning a child daemon or taking over stdin/stdout/os.Exit.
func StartEmbedded(ctx context.Context, cfg EmbeddedConfig, boot func(context.Context, kernel.Board) error) (*Embedded, error) {
	entropy.HostOS()

	info := cfg.Info
	if info == "" {
		info = "hosted/embedded (in-process)"
	}

	vols := hostedExtraVolumes()
	if cfg.DataDir != "" {
		if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
			return nil, fmt.Errorf("embedded: data dir: %w", err)
		}
		_ = os.Setenv("GODEEP_USER_DATA", cfg.DataDir)
		h, err := hostdir.Open(cfg.DataDir)
		if err != nil {
			return nil, fmt.Errorf("embedded: open data dir: %w", err)
		}
		if prev, ok := vols["GODEEPDATA"]; ok {
			if c, ok := prev.(interface{ Close() error }); ok {
				_ = c.Close()
			}
		}
		vols["GODEEPDATA"] = h
	}

	hostPath := cfg.HostDir
	if hostPath == "" {
		hostPath = os.Getenv("GODEEP_HOST_DIR")
	}
	if hostPath == "" {
		hostPath, _ = os.Getwd()
	}
	if hostPath != "" {
		_ = os.MkdirAll(hostPath, 0o755)
		if h, err := hostdir.Open(hostPath); err == nil {
			vols["host"] = h
		} else {
			fmt.Fprintf(os.Stderr, "godeep: no host: volume: %v\n", err)
		}
	}

	ln := NewConnListener("in-process")
	hub := hostipc.NewUIHub()
	shut := make(chan struct{})
	idleIn := make(chan byte)

	goOutside := cfg.GoOutsideAddr
	if goOutside == "" {
		goOutside = "127.0.0.1:0"
	}

	var netCap hostnet.Net
	b := kernel.Board{
		Info:          info,
		Console:       kernel.Console{In: idleIn, Out: io.Discard, Echo: false},
		Shutdown:      shut,
		PowerOff:      func() {},
		NoNet:         cfg.NoNet,
		Devices:       hciDevices(),
		HostWiFi:      hostWiFi(),
		HostBluetooth: hostBluetooth(),
		Control:       ln,
		UIHub:         hub,
		HostPID:       os.Getpid(),
		Volumes:       vols,
	}
	if !cfg.NoNet {
		b.Net = netCap
		b.GoOutsideAddr = goOutside
		b.GoOutsideFallback = true
		b.GoOutsideKeys = hostedGoOutsideKeys()
	}

	e := &Embedded{
		ln:   ln,
		hub:  hub,
		shut: shut,
		done: make(chan struct{}),
	}

	proc.Kthread("embedded-kernel", func() {
		defer close(e.done)
		defer close(idleIn)
		defer closeVolumes(vols)
		err := boot(ctx, b)
		e.mu.Lock()
		e.bootErr = err
		e.mu.Unlock()
	})

	return e, nil
}

func closeVolumes(vols map[string]vfs.Volume) {
	for _, v := range vols {
		if c, ok := v.(interface{ Close() error }); ok {
			_ = c.Close()
		}
	}
}

// AcceptConn hands a pre-connected stream (such as one end of an AF_UNIX
// socketpair) to the kernel's hostipc service.
func (e *Embedded) AcceptConn(c net.Conn) error {
	return e.ln.AcceptConn(c)
}

// Dial opens an in-process hostipc connection using net.Pipe.
func (e *Embedded) Dial() (net.Conn, error) {
	client, server := net.Pipe()
	if err := e.AcceptConn(server); err != nil {
		_ = client.Close()
		return nil, err
	}
	return client, nil
}

// Stop requests kernel shutdown and waits until the kernel exits or ctx expires.
func (e *Embedded) Stop(ctx context.Context) error {
	e.stopOnce.Do(func() {
		close(e.shut)
		_ = e.ln.Close()
	})
	select {
	case <-e.done:
		return e.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Done is closed when the embedded kernel boot goroutine exits.
func (e *Embedded) Done() <-chan struct{} { return e.done }

// Err returns the error returned by kernel.Boot, if any.
func (e *Embedded) Err() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.bootErr
}
