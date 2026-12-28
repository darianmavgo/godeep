// Package kernel boots godeep. It must never import board/*.
package kernel

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "godeep/apps/coreutils"
	"godeep/apps/focus"
	_ "godeep/apps/gocmd"
	_ "godeep/apps/hello"
	"godeep/apps/initd"
	"godeep/apps/sh"
	_ "godeep/apps/ui"
	"godeep/fs/memfs"
	"godeep/fs/procfs"
	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/input"
	"godeep/kernel/ipc"
	"godeep/kernel/irq"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/pstore"
	"godeep/kernel/tty"
	"godeep/kernel/vfs"
	"godeep/net/netstack"
	"godeep/net/tailscale"
	"github.com/darianmavgo/hostui/hostipc"
	"godeep/pkg/settings"
)

const Version = "0.1.0"

// Commit is set at link time via -ldflags "-X godeep/kernel.Commit=...".
var Commit = "dev"

// CommitNote is an optional base64url-encoded commit message and diffstat
// stamped at link time via -ldflags "-X godeep/kernel.CommitNote=...".
var CommitNote = ""

// DecodeCommitNote decodes a link-time CommitNote (RawURLEncoding base64,
// falling back to plain text if not encoded).
func DecodeCommitNote(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
		return strings.TrimSpace(string(b))
	}
	return raw
}

// Release is the version string published to proc:/version, the boot
// banner, sshd, and the native UIs: "{version} {commit}".
func Release() string {
	return Version + " " + Commit
}

// Header returns the boot/console banner label: "GoDeep {version} {commit}".
func Header() string {
	return "GoDeep " + Release()
}

// How long processes get to exit after a shutdown request.
const shutdownGrace = 2 * time.Second

// Console is what a board provides: an input byte stream (fed by a driver
// goroutine) and an output writer.
type Console struct {
	In   <-chan byte
	Out  io.Writer
	Echo bool // the kernel must echo input (raw serial)
	// Size, if set, is the screen's size in characters (a framebuffer
	// console that is the only terminal): full-screen programs use it.
	Size func() (cols, rows int)
	// Resized, if set, receives a new size in characters (a host terminal's
	// SIGWINCH). Boot applies each one. nil: the size never changes.
	Resized <-chan [2]int
	// Input, if set, receives every event from every input device (mouse,
	// trackpad, keyboards): a framebuffer console's pointer, scrollback and
	// selection. nil: the console doesn't use pointing devices.
	Input InputHandler
}

// Board is everything the kernel needs from the platform.
type Board struct {
	// Info is printed under the boot banner (how the board booted).
	Info    string
	Console Console
	// Shutdown receives when the host asks godeep to power off: the VM's
	// power button (ACPI/GPIO power button) or SIGTERM for the hosted build.
	// nil if the board has no such signal.
	Shutdown <-chan struct{}
	// PowerOff is called after a clean shutdown. nil: Boot just returns.
	PowerOff func()
	// OnExit runs once processes have stopped, before PowerOff. The hosted
	// Linux build restores the terminal here: PowerOff may os.Exit, which
	// would skip a defer in the caller. nil: nothing.
	OnExit func()

	// IRQ routes hardware interrupts to driver goroutines (nil: none).
	IRQ *irq.Bridge
	// DMA allocates device-visible memory outside the Go heap (nil: none).
	DMA *dma.Allocator
	// Devices are started by the device manager, each driver as a process.
	Devices []dev.Node
	// DeviceTree is the parsed boot device tree (FDT from m1n1, efiboot, or
	// efiboot), exposed to shell inspection commands (adt / devtree). nil: none.
	DeviceTree *fdt.Node

	// Net is the board's own network (the hosted build: host sockets). nil:
	// the kernel runs its TCP/IP stack on the first network device the
	// device manager finds, configured with NetConfig.
	Net cap.Net
	// NetConfig is the stack's address setup. Zero: DHCP, falling back to
	// a link-local address (netstack.LinkLocal) while DHCP keeps trying.
	NetConfig netstack.Config
	// NTPServer is where ntpd gets the date ("": pool.ntp.org; "off": none).
	NTPServer string
	// LogLabel: save the kernel log to the writable FAT32 partition with
	// this label (godeep/log.txt; "": don't).
	LogLabel string
	// ResetNow resets the machine without stopping anything. If it is set, a
	// fatal runtime error is written to godeep/crash.txt there first
	// (kernel/lastwords; the board calls it). nil: that isn't supported.
	ResetNow func()
	// Autorun is run by init alongside the desktop and the console shell:
	// chains of shell commands, each chain in order, the chains at the same
	// time (NativeAutorun on the Mac and under godeep.native). Run by init
	// rather than typed into the console, so a desktop that takes the
	// keyboard can't swallow it.
	Autorun [][]string
	// Splash is the board's boot screen (nil: the console shows the boot
	// as text). ConsoleLog records what the console prints (nil: nothing),
	// saved with the kernel log as godeep/console.txt.
	Splash     sh.BootSplash
	ConsoleLog *klog.Tape
	// Desktop is the command line init starts the desktop with ("":
	// "desktop"); NativeDesktop on the Mac and under godeep.native.
	Desktop string
	// BootSlot identifies the currently running boot ring slot ("a" or "b", "" if legacy).
	BootSlot string
	// KexecCheck says whether Kexec could boot an image now; Kexec boots
	// it (after the kernel stopped everything) and returns only if it
	// can't. nil: no kexec on this board.
	KexecCheck func(image []byte) error
	Kexec      func(image []byte) error
	// Volumes are the board's own filesystems, mounted by name at boot
	// (the hosted build: "host", a directory of the host computer).
	Volumes map[string]vfs.Volume
	// HostWiFi is the host OS's saved Wi-Fi networks, for `wifi export`
	// (godeep-hosted on Linux: NetworkManager). nil: none.
	HostWiFi sh.HostWiFi
	// HostBluetooth is the host OS's Bluetooth bonds, for `bt export`
	// (godeep-hosted on Linux: BlueZ). nil: none.
	HostBluetooth sh.HostBluetooth
	// GoOutsideAddr is where the gooutside service listens ("": every
	// address, UDP gooutside.DefaultPort). The hosted build listens on
	// loopback unless this is set another way. Its shell can write host
	// files, so a non-loopback listen without GoOutsideKeys is refused.
	GoOutsideAddr string
	// GoOutsideFallback, when true, falls back to an ephemeral loopback port
	// ("127.0.0.1:0") if GoOutsideAddr is already in use (cap.ErrAddrInUse).
	GoOutsideFallback bool
	// GoOutsideKeys are Ed25519 client public keys. Non-empty turns on
	// mTLS. The hosted build loads them from GODEEP_GOOUTSIDE_KEYS.
	GoOutsideKeys []ed25519.PublicKey
	// Pstore is the console record kept across resets (the board copies
	// console and runtime output into it). nil: none.
	Pstore *pstore.Ring
	// BootLog and PrevBootLog are this boot's and the previous boot's
	// earliest steps, for boards that record them before the console
	// exists (board/applem1). Kept as ram:/bootlog.txt and
	// ram:/bootlog.prev.txt; the previous one is recorded in the kernel
	// log (so logd saves it) without being painted on the console. "": none.
	BootLog, PrevBootLog string
	// NetWait is how long netd waits for a network device at boot: 0 means
	// 10 s, negative forever (a USB Ethernet adapter plugged in later).
	NetWait time.Duration
	// NoNet: no network stack and no sshd (bootargs godeep.nonet on
	// Parallels: a run without a network, like the Mac without an adapter).
	NoNet bool
	// UILink is the byte stream to a native UI process that runs this
	// kernel as its engine (godeep-hosted -ui-fd: an inherited AF_UNIX
	// socketpair; docs/os/UILink.md). When the UI closes it, godeep powers
	// off. nil: no UI link.
	UILink io.ReadWriteCloser
	// Debug configures native rotated text/photo/video logging and optional
	// real-time streaming to a dev machine (tools/logrecv).
	Debug DebugConfig
	// Control is an optional host IPC listener (e.g. a Windows Named Pipe or
	// Unix domain socket) connecting a native host UI process to this kernel.
	Control net.Listener
	// UIHub coordinates foreground/page events between a host system tray and
	// connected native UI clients.
	UIHub *hostipc.UIHub
	// HostPID is the host OS process ID when running as a hosted daemon.
	HostPID int
	// Notify delivers optional desktop toast/balloon notifications (e.g. from GoShare).
	Notify func(title, body, page string)
	// SelfRestart is what a restart by itself, once, clears. nil: nothing.
	SelfRestart *SelfRestart
}

// Boot starts PID 1 and blocks until it exits, ctx is done, or the board
// requests a shutdown. On shutdown every process is killed, given
// shutdownGrace to exit, and stragglers are reported.
func Boot(ctx context.Context, b Board) error {
	con := b.Console
	banner := fmt.Sprintf("godeep %s (%s/%s, %s, GOMAXPROCS=%d)\n",
		Release(), runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.GOMAXPROCS(0))
	if b.Info != "" {
		banner += b.Info + "\n"
	}
	io.WriteString(con.Out, banner)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	tab := proc.NewTable()
	mgr := dev.NewManager(tab, b.IRQ, b.DMA)
	keys := &input.Broadcaster{}
	devices := b.Devices
	if !b.NoNet {
		devices = append(append([]dev.Node(nil), b.Devices...), dev.Node{
			Name:       "gooutside-input",
			Compatible: gooutsideInputCompat,
			Config:     keys,
		})
	}
	mgr.Start(ctx, devices)
	if b.Splash != nil {
		b.Splash.Progress(0.10, "Starting drivers")
	}

	env := sh.Env{Table: tab, TTY: tty.New(con.In, con.Out, con.Echo), Boot: time.Now(), BootSlot: b.BootSlot, Commit: Commit, CommitNote: DecodeCommitNote(CommitNote),
		Dev: mgr, DeviceTree: b.DeviceTree, IRQ: b.IRQ, DMA: b.DMA, Net: b.Net, HostWiFi: b.HostWiFi, HostBluetooth: b.HostBluetooth, FS: vfs.New(ctx, mgr)}
	if con.Size != nil {
		env.TTY.SetSize(con.Size())
	}
	if con.Resized != nil {
		resized, tty := con.Resized, env.TTY
		proc.Kthread("winsize", func() {
			for {
				select {
				case <-ctx.Done():
					return
				case sz, ok := <-resized:
					if !ok {
						return
					}
					tty.SetSize(sz[0], sz[1])
				}
			}
		})
	}
	// tmp and cache are TMPDIR and XDG_CACHE_HOME (pkg/settings DefaultEnv).
	// The Go runtime's own file system creates the same directories: os
	// does not see this volume.
	ram := memfs.New("ram")
	_ = ram.Mkdir("tmp")
	_ = ram.Mkdir("cache")
	env.FS.Mount("ram", ram)
	env.FS.Mount("proc", procfs.Proc(tab, env.Boot, Release()))
	env.FS.Mount("sys", procfs.Sys(mgr))
	for name, v := range b.Volumes {
		env.FS.Mount(name, v)
	}
	dataLabel := b.LogLabel
	if dataLabel == "" {
		dataLabel = "GODEEPDATA"
	}
	if _, already := b.Volumes[dataLabel]; !already && !waitLabeled(ctx, mgr, env.FS, dataLabel, dataWait) {
		// Virtual fallback drive so /Volumes/GODEEPDATA is always mounted by
		// default (e.g. Parallels without an NVMe disk); replaced automatically
		// by mountLabeled if a real GODEEPDATA partition appears later.
		env.FS.Mount(dataLabel, standIn{memfs.New(dataLabel)})
	}
	mountDocumentsAndSeed(ctx, env.FS, dataLabel, nil)
	if b.Splash != nil {
		b.Splash.Progress(0.14, "Finding disks")
	}
	env.Ports = ipc.NewNamespace()
	defer env.TTY.Close()
	env.Log = klog.New(env.TTY, 0)
	env.Splash = b.Splash
	mgr.SetLog(env.Log) // driver failures, restarts and traces into dmesg
	env.Log.Record([]byte(banner))
	saveBootLogs(ctx, env, b)
	crash := b.Pstore.Crash()
	if crash != nil {
		if v, err := env.FS.Open(ctx, "ram"); err == nil {
			if w, ok := v.(vfs.Writable); ok {
				w.WriteFile(crashFile, crash)
			}
		}
		env.Log.Printf("pstore: the previous boot ended without a clean halt; its last %d bytes of console output are in ram:/%s", len(crash), crashFile)
	} else if b.Pstore != nil {
		env.Log.Printf("pstore: boot %d, %s", b.Pstore.Boots(), prevNote(b.Pstore))
	}
	if env.Net == nil && b.NoNet {
		env.Clock = &wallClock{mgr: mgr}
	} else if env.Net == nil {
		pn := startNet(ctx, tab, mgr, b.NetConfig, b.NetWait, env.Log)
		env.Net = pn
		clock := &wallClock{mgr: mgr, net: pn, kick: make(chan string, 1)}
		env.Clock = clock
		if server := b.NTPServer; server != "off" {
			if server == "" {
				server = "pool.ntp.org"
			}
			tab.Spawn(ctx, 0, proc.Spec{Name: "ntpd", Main: func(ctx context.Context, p *proc.Proc) error {
				clock.ntpd(ctx, server, env.Log)
				return nil
			}})
		}
	} else {
		env.Clock = &wallClock{mgr: mgr}
	}
	if env.FS != nil && env.Clock != nil {
		env.FS.SetClock(env.Clock.Now) // FAT dates files by the wall clock
	}
	if b.Splash != nil {
		b.Splash.Progress(0.18, "Starting the network")
	}
	env.Clipboard = &cap.MemClipboard{}
	if con.Input != nil {
		wireHostClipboard(ctx, tab, env.Net, con.Input, env.Clipboard)
		if owner, ok := con.Input.(interface{ SetLineOwner(func() bool) }); ok && env.TTY != nil {
			owner.SetLineOwner(env.TTY.RawHeld)
		}
		startInput(ctx, tab, mgr, con.Input)
	}
	var saver *logSaver
	if b.LogLabel != "" {
		var logClock func() time.Time
		if env.Clock != nil {
			logClock = env.Clock.Now
		}
		saver = &logSaver{
			label:      b.LogLabel,
			mgr:        mgr,
			fs:         env.FS,
			log:        env.Log,
			tape:       b.ConsoleLog,
			crash:      crash,
			deviceTree: b.DeviceTree,
			clock:      logClock,
		}
		startLogd(ctx, tab, saver)
		if b.ResetNow != nil {
			startLastWords(ctx, tab, saver, b.ResetNow)
		}
		env.SaveLog = saver.save
		cd := &confd{label: b.LogLabel, mgr: mgr, fs: env.FS, log: env.Log, clock: clockOf(env)}
		if pn, ok := env.Net.(*cap.PendingNet); ok {
			cd.net = pn
		}
		cd.run = func(ctx context.Context, line string) {
			s := tab.Spawn(ctx, 0, proc.Spec{Name: "sh", Args: []string{"-c", line}, Stdout: env.TTY, Main: sh.Main(env)})
			s.Wait(ctx)
		}
		cd.start(ctx, tab)
		startBootHealth(ctx, tab, env.FS, b.LogLabel, env.Log)
		if b.SelfRestart != nil {
			r := &selfRestarter{SelfRestart: *b.SelfRestart, fs: env.FS, label: b.LogLabel, log: env.Log, tab: tab, mgr: mgr, boot: env.Boot,
				restart: func(ctx context.Context) {
					b.Pstore.MarkClean() // the next start isn't to report a crash
					cd.run(ctx, "reboot")
				}}
			if c := clockOf(env); c != nil {
				r.clock = c.Now
			}
			startSelfRestart(ctx, r)
		}
	}
	if b.Debug.Enabled {
		cfg := b.Debug
		if cfg.Label == "" && b.LogLabel != "" {
			cfg.Label = b.LogLabel
		}
		dbg := newDebugRecorder(cfg, mgr, env.FS, env.Log, env.Net)
		dbg.Start(ctx, tab)
	}
	if env.Net != nil && !b.NoNet {
		env.Tailscale = tailscale.NewService(env.FS, env.Log)
		env.Net = tailscale.NewRouter(env.Net, env.Tailscale)
	}
	var uiGone <-chan struct{} // nil: never fires
	if b.UILink != nil {
		uiGone = startUILink(ctx, tab, env, b.UILink)
	}
	halt := make(chan struct{})
	var haltOnce sync.Once
	env.Halt = func() { haltOnce.Do(func() { close(halt) }) }
	var kexecImage []byte
	if b.Kexec != nil {
		env.Kexec = func(img []byte) error {
			if b.KexecCheck != nil {
				if err := b.KexecCheck(img); err != nil {
					return err
				}
			}
			haltOnce.Do(func() {
				kexecImage = img
				close(halt)
			})
			return nil
		}
	}
	if env.Net != nil && env.FS != nil {
		label := dataLabel
		open := func(ctx context.Context) (*settings.Store, error) { // also from memory where there is no disk
			vol, err := env.FS.Open(ctx, label)
			if err != nil {
				return nil, err
			}
			return settings.Open(vol), nil
		}
		env.Net = focus.Wrap(env.Net, func(ctx context.Context) (focus.Policy, error) {
			st, err := open(ctx)
			if err != nil || st == nil {
				return focus.Policy{}, nil
			}
			return focus.Load(ctx, st)
		})
		tab.Spawn(ctx, 0, proc.Spec{Name: "focusd", Main: func(ctx context.Context, _ *proc.Proc) error {
			focus.Serve(ctx, open, env.Log.Printf)
			return nil
		}})
	}
	if env.Net != nil && !b.NoNet {
		env.GoShare = startGoShare(ctx, tab, env, dataLabel, b.Notify)
		startGoOutside(ctx, tab, mgr, env, b.GoOutsideAddr, b.GoOutsideFallback, con.Input, keys, b.GoOutsideKeys, dataLabel)
	}
	// The native UI apps' service: the board's socket or pipe if it has
	// one, and sshd's forwards (env.HostIPC) for other computers.
	env.HostIPC = startHostIPC(ctx, tab, env, b)
	init := env.Table.Spawn(ctx, 0, proc.Spec{Name: "init", Stdout: env.TTY, Main: initd.Main(env, Release(), b.Autorun, b.Desktop)})

	var shutdown bool
	select {
	case <-init.Done():
	case <-ctx.Done():
	case <-b.Shutdown: // nil channel: never fires
		shutdown = true
		fmt.Fprintln(env.TTY)
		env.Log.Printf("godeep: power-off requested, stopping all processes")
	case <-halt:
		shutdown = true
		env.Log.Printf("godeep: halt, stopping all processes")
	case <-uiGone:
		shutdown = true
		env.Log.Printf("godeep: the UI closed its link, stopping all processes")
	}
	if shutdown && saver != nil {
		saver.flush() // while the disk's driver still runs
	}
	cancel()

	grace, done := context.WithTimeout(context.Background(), shutdownGrace)
	defer done()
	for _, p := range env.Table.Shutdown(grace) {
		env.Log.Printf("godeep: pid %d (%s) did not exit: %s", p.PID, p.Name, p.State())
	}
	if shutdown && kexecImage != nil {
		env.Log.Printf("godeep: kexec: booting a %d-byte image", len(kexecImage))
		if saver != nil {
			saver.flush()
		}
		b.Pstore.MarkClean()
		err := b.Kexec(kexecImage)
		env.Log.Printf("godeep: kexec failed: %v; powering off", err)
	}
	if shutdown {
		env.Log.Printf("godeep: halted")
		b.Pstore.MarkClean()
	}
	if b.OnExit != nil {
		b.OnExit()
		b.OnExit = nil
	}
	if shutdown && b.PowerOff != nil {
		b.PowerOff()
	}
	if err := init.Err(); err != nil && err != proc.ErrKilled && err != context.Canceled {
		return err
	}
	return nil
}

// crashFile is where a crashed boot's last console output goes: in ram:
// and, through logd, on the data volume.
const crashFile = "crash.txt"

// saveBootLogs keeps the board's boot logs in ram: and logs the previous
// boot's.
func saveBootLogs(ctx context.Context, env sh.Env, b Board) {
	if b.BootLog == "" && b.PrevBootLog == "" {
		return
	}
	if v, err := env.FS.Open(ctx, "ram"); err == nil {
		if w, ok := v.(vfs.Writable); ok {
			if b.BootLog != "" {
				w.WriteFile("bootlog.txt", []byte(b.BootLog))
			}
			if b.PrevBootLog != "" {
				w.WriteFile("bootlog.prev.txt", []byte(b.PrevBootLog))
			}
		}
	}
	if b.PrevBootLog != "" {
		// Record, not Printf. Printf mirrors to the console, which
		// repaints every line of the previous boot under this boot's
		// own log (the same "stage", "fdt", "console" lines twice) and
		// scrolls the framebuffer once per line.
		s := "bootlog: the previous boot's earliest steps (ram:/bootlog.prev.txt):\n" + b.PrevBootLog
		if s[len(s)-1] != '\n' {
			s += "\n"
		}
		env.Log.Record([]byte(s))
	}
}

func prevNote(r *pstore.Ring) string {
	_, clean, ok := r.Previous()
	switch {
	case !ok:
		return "no record of a previous boot"
	case clean:
		return "the previous boot halted cleanly"
	}
	return "the previous boot left no output"
}

func clockOf(env sh.Env) *wallClock {
	c, _ := env.Clock.(*wallClock)
	return c
}
