package kernel

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"

	"godeep/apps/sh"
	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/input"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/gooutside"
	"godeep/pkg/settings"
)

const gooutsideInputCompat = "godeep,gooutside-input"

func init() {
	dev.Register(dev.Driver{
		Compatible: gooutsideInputCompat,
		Run: func(ctx context.Context, d *dev.Device) error {
			b, ok := d.Node.Config.(*input.Broadcaster)
			if !ok || b == nil {
				b = &input.Broadcaster{}
			}
			d.Ready(b)
			<-ctx.Done()
			return nil
		},
	})
}

type byteTyper interface {
	TypeBytes([]byte)
}

// startGoOutside starts godeep's unified QUIC peer server on UDP :5640 once the
// network stack is ready. auth, when non-empty, requires those client keys.
func startGoOutside(ctx context.Context, tab *proc.Table, mgr *dev.Manager, env sh.Env, addr string, fallback bool, conInput InputHandler, keys *input.Broadcaster, auth []ed25519.PublicKey, dataLabel string) *proc.Proc {
	if addr == "" {
		addr = fmt.Sprintf(":%d", gooutside.DefaultPort)
	}
	if env.Net == nil {
		return nil
	}
	var typer byteTyper
	if t, ok := conInput.(byteTyper); ok {
		typer = t
	}

	host := keepHostKey(ctx, tab, env, dataLabel)
	return tab.Spawn(ctx, 0, proc.Spec{
		Name: "gooutside",
		Main: func(pctx context.Context, p *proc.Proc) error {
			n, err := cap.Ready(pctx, env.Net)
			if err != nil {
				return nil
			}
			// The hosted shell can write host files. Bare metal keeps an
			// empty address, which listens on every interface.
			if runtime.GOOS != "godeep" && !gooutsideLoopback(addr) && len(auth) == 0 {
				if env.Log != nil {
					env.Log.Printf("gooutside: not listening on %s without authorized keys", addr)
				}
				return fmt.Errorf("gooutside: %s is not loopback and no authorized keys are set", addr)
			}
			pc, err := cap.ListenPacket(pctx, n, "udp", addr)
			if err != nil && fallback && errors.Is(err, cap.ErrAddrInUse) {
				pc, err = cap.ListenPacket(pctx, n, "udp", "127.0.0.1:0")
			}
			if err != nil {
				if env.Log != nil {
					env.Log.Printf("gooutside: listen udp %s: %v", addr, err)
				}
				return err
			}
			defer pc.Close()
			if env.Log != nil {
				env.Log.Printf("gooutside: listening on udp %s (QUIC ALPN %s, %d authorized key(s))", pc.LocalAddr(), gooutside.ALPN, len(auth))
			}

			dbg := newDebugRecorder(DebugConfig{Enabled: true}, mgr, env.FS, env.Log, nil)
			handlers := gooutside.Handlers{
				Exec: func(ectx context.Context, cmd string, out io.Writer) error {
					cmdEnv := env
					cmdEnv.TTY = nil
					cmdEnv.Out = out
					s := tab.Spawn(ectx, 0, proc.Spec{
						Name:   "gooutside-sh",
						Args:   []string{"-c", cmd},
						Stdout: out,
						Main:   sh.Main(cmdEnv),
					})
					return s.Wait(ectx)
				},
				Logs: func(context.Context) []byte {
					if env.Log == nil {
						return nil
					}
					return env.Log.Bytes()
				},
				Frame: func(context.Context) []byte {
					dbg.lastHash = 0 // always return fresh frame on demand
					b, _ := dbg.captureFrame()
					return b
				},
				Type: func(b []byte) {
					if typer != nil {
						typer.TypeBytes(b)
					}
				},
				Put: func(pctx context.Context, path string, _ int64, r io.Reader) error {
					return putFile(pctx, env.FS, path, r)
				},
				Key: func(code uint16, mods byte) {
					now := time.Now()
					keys.Send(input.Event{Kind: input.KeyDown, Code: code, Mods: mods, Time: now})
					typeKey(typer, code, mods)
					keys.Send(input.Event{Kind: input.KeyUp, Code: code, Mods: mods, Time: now})
				},
				Hello: func(_ context.Context, peer gooutside.PeerInfo) gooutside.HelloInfo {
					caps := []string{"exec", "logs", "frame", "type", "key", "put", "desktop", "hello", "secrets"}
					if hostAgentAvailable() {
						caps = append(caps, "agent")
					}
					return gooutside.HelloInfo{
						OS:           runtime.GOOS,
						Transport:    peer.Transport,
						Capabilities: caps,
					}
				},
				Agent: runHostAgent,
				Secrets: func(sctx context.Context, peer gooutside.PeerInfo, req gooutside.SecretsRequest) (gooutside.SecretsBundle, error) {
					return serveGoOutsideSecrets(sctx, env, peer, req)
				},
				Desktop: func(dctx context.Context, _ gooutside.PeerInfo, st gooutside.Stream) error {
					return gooutside.ServeDesktopFrames(dctx, st, p.Go, func(context.Context) []byte {
						dbg.lastHash = 0
						b, _ := dbg.captureFrame()
						return b
					}, func(inp gooutside.DesktopInput) {
						deliverDesktopInput(keys, typer, inp)
					})
				},
			}

			if env.Tailscale != nil {
				p.Go(func(tctx context.Context) {
					listenPort := fmt.Sprintf(":%d", gooutside.DefaultPort)
					if _, pStr, err := net.SplitHostPort(addr); err == nil && pStr != "" && pStr != "0" {
						listenPort = ":" + pStr
					}
					for tctx.Err() == nil {
						if err := env.Tailscale.WaitUp(tctx); err != nil {
							return
						}
						tpc, err := env.Tailscale.ListenPacket(tctx, "udp", listenPort)
						if err != nil {
							if env.Log != nil {
								env.Log.Printf("gooutside/tailscale: listen udp %s: %v", listenPort, err)
							}
							select {
							case <-time.After(2 * time.Second):
							case <-tctx.Done():
								return
							}
							continue
						}
						if env.Log != nil {
							env.Log.Printf("gooutside/tailscale: listening on udp %s (QUIC ALPN %s, %d authorized key(s))", tpc.LocalAddr(), gooutside.ALPN, len(auth))
						}
						_ = gooutside.ServeWithConfig(tctx, tpc, gooutside.ServerConfig{
							AuthorizedKeys: auth,
							Host:           host,
							Spawn:          p.Go,
							TransportName:  "tailscale-quic",
							TailscaleLookup: func(ip netip.Addr) (gooutside.TailscalePeer, bool) {
								if info, werr := env.Tailscale.WhoIs(tctx, ip.String()); werr == nil {
									return gooutside.TailscalePeer{
										HostName: info.NodeName,
										DNSName:  strings.TrimSuffix(info.DNSName, "."),
										IP:       ip.String(),
										UserID:   info.UserID,
										SameUser: info.SameUser,
										Online:   true,
									}, true
								}
								return gooutside.TailscalePeer{}, false
							},
						}, handlers)
						_ = tpc.Close()
						if env.Tailscale.Running() {
							select {
							case <-time.After(2 * time.Second):
							case <-tctx.Done():
								return
							}
						}
					}
				})
			}

			return gooutside.ServeWithConfig(pctx, pc, gooutside.ServerConfig{
				AuthorizedKeys: auth,
				Host:           host,
				Spawn:          p.Go,
			}, handlers)
		},
	})
}

// keepHostKey is the server's key: a temporary one, until a proc of its own has
// the device's identity from godeep.db. Whatever goes wrong there, the server runs.
func keepHostKey(ctx context.Context, tab *proc.Table, env sh.Env, dataLabel string) *gooutside.HostCert {
	host, err := gooutside.NewHostCert()
	if err != nil {
		return nil
	}
	logf := func(string, ...any) {}
	if env.Log != nil {
		logf = env.Log.Printf
	}
	if env.FS == nil {
		logf("gooutside: temporary server key: no database")
		return host
	}
	tab.Spawn(ctx, 0, proc.Spec{Name: "gooutside-key", Main: func(ctx context.Context, _ *proc.Proc) error {
		return host.Keep(ctx, storeOf(env, dataLabel), logf)
	}})
	return host
}

// storeOf opens godeep.db on the volume, once that is the real one: what is
// written to the one in memory is gone when the disk comes up.
func storeOf(env sh.Env, dataLabel string) func(context.Context) (*settings.Store, error) {
	return func(ctx context.Context) (*settings.Store, error) {
		vol, err := env.FS.Open(ctx, dataLabel)
		if err != nil {
			return nil, err
		}
		if isStandIn(vol) {
			return nil, errNoDisk
		}
		return settings.Open(vol), nil
	}
}

// typeKey types what a key sends a terminal. A keyboard's driver does the same:
// windows get its events, terminals its bytes.
func typeKey(typer byteTyper, code uint16, mods byte) {
	if b := keyBytes(code, mods); typer != nil && len(b) > 0 {
		typer.TypeBytes(b)
	}
}

// keyBytes is what a terminal gets for a key: nothing for one with Command,
// which is the desktop's.
func keyBytes(code uint16, mods byte) []byte {
	if code > 0xff || mods&(input.ModLGUI|input.ModRGUI) != 0 {
		return nil
	}
	return input.Translate(byte(code), mods, false)
}

func deliverDesktopInput(keys *input.Broadcaster, typer byteTyper, inp gooutside.DesktopInput) {
	if keys == nil {
		return
	}
	now := time.Now()
	switch inp.Kind {
	case "move":
		if inp.DX != 0 || inp.DY != 0 {
			keys.Send(input.Event{Kind: input.Motion, DX: int32(inp.DX), DY: int32(inp.DY), Time: now})
		} else {
			keys.Send(input.Event{Kind: input.Absolute, X: int32(inp.X), Y: int32(inp.Y), Time: now})
		}
	case "button":
		keys.Send(input.Event{Kind: input.Button, Code: uint16(inp.Button), Down: inp.Down, Time: now})
	case "wheel":
		keys.Send(input.Event{Kind: input.Wheel, DX: int32(inp.DX), DY: int32(inp.DY), Time: now})
	case "key":
		kind := input.KeyUp
		if inp.Down {
			kind = input.KeyDown
		}
		keys.Send(input.Event{Kind: kind, Code: inp.KeyCode, Down: inp.Down, Mods: inp.Mods, Time: now})
		if inp.Down {
			typeKey(typer, inp.KeyCode, inp.Mods)
		}
	}
}

func startGoShare(ctx context.Context, tab *proc.Table, env sh.Env, dataLabel string, notify func(title, body, page string)) *gooutside.ShareService {
	var openStore func(context.Context) (*settings.Store, error)
	if env.FS != nil {
		openStore = storeOf(env, dataLabel)
	}

	var procMu sync.RWMutex
	var shareProc *proc.Proc
	spawn := func(fn func(context.Context)) bool {
		procMu.RLock()
		p := shareProc
		procMu.RUnlock()
		if p == nil {
			return false
		}
		return p.Go(fn)
	}

	var logf func(string, ...any)
	if env.Log != nil {
		logf = env.Log.Printf
	}
	svc, err := gooutside.NewShareService(ctx, gooutside.ShareOptions{
		Net:       env.Net,
		FS:        env.FS,
		OpenStore: openStore,
		Spawn:     spawn,
		Logf:      logf,
		OnNotify:  notify,
		Tailscale: gooutside.NewEmbeddedTailscaleProvider(env.Tailscale),
	})
	if err != nil {
		if env.Log != nil {
			env.Log.Printf("gooutside/share: init: %v", err)
		}
		return nil
	}

	tab.Spawn(ctx, 0, proc.Spec{
		Name: "goshared",
		Main: func(pctx context.Context, p *proc.Proc) error {
			procMu.Lock()
			shareProc = p
			procMu.Unlock()
			if _, err := cap.Ready(pctx, env.Net); err != nil {
				return nil
			}
			if err := svc.Run(pctx); err != nil && pctx.Err() == nil && env.Log != nil {
				env.Log.Printf("gooutside/share: %v", err)
			}
			return nil
		},
	})
	return svc
}

// gooutsideLoopback reports whether addr is a loopback host:port.
// An empty host listens on every interface.
func gooutsideLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// putFile stores a gooutside Put at VOLUME:PATH: into PATH.part, then renamed
// over PATH, so a reader (m1n1 loading the latest slot's Image.gz) never
// sees half a file. Missing directories are made. It's no more authority
// than Exec, whose shell can already write files.
func putFile(ctx context.Context, ns *vfs.NS, arg string, r io.Reader) error {
	if ns == nil {
		return errors.New("no filesystems")
	}
	v, rel, err := ns.Resolve(ctx, arg)
	if err != nil {
		return err
	}
	if rel == "." || strings.HasSuffix(arg, "/") {
		return fmt.Errorf("%s: not a file name", arg)
	}
	if !vfs.IsWritable(v) {
		return fmt.Errorf("%s: %w", arg, vfs.ErrReadOnly)
	}
	w := v.(vfs.Writable)
	dir := ""
	for _, part := range strings.Split(path.Dir(rel), "/") {
		if part == "" || part == "." {
			continue
		}
		dir = path.Join(dir, part)
		w.Mkdir(dir) // exists already: fine
	}
	tmp := rel + ".part"
	f, err := w.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, ctxReader{ctx, r})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		w.Remove(tmp)
		return err
	}
	return w.Rename(tmp, rel)
}

// ctxReader stops a copy when ctx is cancelled (kill).
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
