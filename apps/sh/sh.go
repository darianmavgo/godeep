// Package sh is the godeep shell.
package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget/material"

	"godeep/apps/gomium/gomiumgio"
	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/ipc"
	"godeep/kernel/irq"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/tty"
	"godeep/kernel/vfs"
	"godeep/net/tailscale"
	"godeep/pkg/gooutside"
	"github.com/darianmavgo/gomium/web/content"
)

// Env is what the shell is given. (Phase 2 replaces this with capabilities.)
// BootSplash is a boot screen: Progress moves its bar (0..1, never back)
// and names the step; DropSplash stops drawing it (the desktop is taking
// the screen); EndSplash puts the console's text back on screen.
type BootSplash interface {
	Progress(frac float64, label string)
	DropSplash()
	EndSplash()
}

// GioApp is a Gio app in a desktop window (Env.OpenGio): Frame lays out a
// frame, Closed runs once the window is gone. Both run on the window's
// goroutine. An app whose own goroutines finish work (a page loading)
// also has Wake() <-chan struct{}: a send on it draws a new frame.
type GioApp interface {
	Frame(gtx layout.Context)
	Closed()
}

type Env struct {
	Table         *proc.Table
	TTY           *tty.TTY
	Boot          time.Time
	BootSlot      string // running boot ring slot ("a" or "b", "" if legacy)
	Commit        string // short git commit hash linked via -X godeep/kernel.Commit=...
	CommitNote    string // decoded git commit notes linked via -X godeep/kernel.CommitNote=...
	Dev           *dev.Manager
	DeviceTree    *fdt.Node      // parsed boot device tree (adt / devtree); nil: none
	IRQ           *irq.Bridge    // nil on boards without interrupts (hosted)
	DMA           *dma.Allocator // nil on boards without a DMA region
	Net           cap.Net        // nil if the board has no network
	HostWiFi      HostWiFi       // the host OS's saved Wi-Fi networks (godeep-hosted on Linux); nil: none
	HostBluetooth HostBluetooth  // the host OS's Bluetooth bonds (godeep-hosted on Linux); nil: none
	FS            *vfs.NS        // volumes: ram, disks and partitions
	Log           *klog.Log      // the kernel log (dmesg); nil: none
	// SaveLog writes the kernel log to its disk now (logd's
	// godeep/log.txt), for steps that may reset the machine; nil: no log disk.
	SaveLog func(ctx context.Context) error
	// Splash is the boot screen (the Mac's: a logo and a progress bar in
	// place of the console's text), nil when there is none. init moves its
	// bar; a compositor taking the screen ends it.
	Splash BootSplash
	// EnvVars holds per-command KEY=VALUE overrides (leading assignments).
	EnvVars []string
	// Clock is the wall clock (NTP, an RTC, or the system clock); nil: the
	// system clock.
	Clock WallClock
	// Out and In are a builtin's stdout and stdin when it runs as a stage
	// of a pipeline (or with a redirection); nil: the terminal.
	Out io.Writer
	In  io.Reader
	// Cwd is the current working directory (POSIX path like "/" or
	// "/GODEEPDATA/godeep"), populated from the shell runner.
	Cwd string
	// Sh is the shell's state (variables, $?, jobs); Main makes one.
	Sh *State
	// Ports are the named ipc services this shell may find and offer.
	Ports *ipc.Namespace
	// Driven is when a program last gave the desktop input (look, or
	// GoOutside's desktop stream when it says so); nil: no
	// desktop. Pages in Gomium can ask.
	Driven *driven
	// Browsers has what the windows of Gomium on the desktop share; nil: nothing.
	Browsers *gomiumgio.Profiles
	// MediaKeys gives the play, back and forward keys to pages in Gomium; nil: they
	// are the Player's.
	MediaKeys *content.MediaKeys
	// Limits apply to every process this shell starts (restrict narrows
	// them); with limits set, builtins run as processes too.
	Limits proc.Limits
	// NoPower: halt and reboot are refused (a restricted command).
	NoPower bool
	// OpenGio opens a Gio app in a window of the desktop this shell's
	// terminal is on, as a process of its own that outlives the command
	// (nil: no desktop). It returns once the process is started.
	OpenGio func(ctx context.Context, name string, app func(th *material.Theme, close func()) GioApp) error
	// desk is that desktop, for its Files windows (nil: none).
	desk *desktop
	// Kexec stops everything like Halt, then boots image instead of
	// powering off (nil: the board can't).
	Kexec func(image []byte) error
	// Halt asks the kernel for a clean shutdown: every process (drivers
	// included) stops, then the board powers off. nil: halt exits at once.
	Halt func()
	// HostIPC serves one connection of the native UI apps' protocol
	// (pkg/hostipc) as a remote client: sshd hands it the forwards to
	// localhost:hostipc.SSHForwardPort. nil: not offered.
	HostIPC func(ctx context.Context, conn net.Conn) error
	// GoShare is GoOutside's peer-to-peer discovery and file-sharing service.
	GoShare *gooutside.ShareService
	// Tailscale is the node's tailnet service when initialized by the kernel.
	Tailscale *tailscale.Service
	// Clipboard is the in-OS clipboard shared across terminals, Gio apps, and pbcopy/pbpaste.
	Clipboard cap.Clipboard
}

// WallClock is the kernel's date source.
type WallClock interface {
	Now() time.Time
	Source() string
	Sync(ctx context.Context, server string) (time.Duration, error)
}

type builtin struct {
	usage string
	run   func(ctx context.Context, env Env, p *proc.Proc, args []string) error
}

var builtins = map[string]builtin{} // filled from init()s

// kexecCmd boots another kernel Image in place of this one.
func kexecCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: kexec VOLUME:PATH")
	}
	if env.NoPower {
		return errors.New("not permitted")
	}
	if env.Kexec == nil {
		return errors.New("this board can't kexec")
	}
	fsys, rel, err := openPath(ctx, env, args[0])
	if err != nil {
		return err
	}
	img, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return err
	}
	if err := env.Kexec(img); err != nil {
		return err
	}
	<-ctx.Done() // the shutdown kills this shell too
	return ctx.Err()
}

// halt shuts down cleanly when the kernel offers it: drivers finish (the
// Mac's SSD shuts its firmware down) before the board cuts power.
func halt(ctx context.Context, env Env, _ *proc.Proc, _ []string) error {
	if env.NoPower {
		return errors.New("not permitted")
	}
	if env.Halt == nil {
		os.Exit(0)
	}
	env.Halt()
	<-ctx.Done() // the shutdown kills this shell too
	return ctx.Err()
}

func init() {
	for name, b := range map[string]builtin{
		"help":      {"list commands", help},
		"ps":        {"ps [-g] [PID]: processes, or goroutines with -g", ps},
		"kill":      {"kill PID...: cancel processes", kill},
		"uptime":    {"time since boot", uptime},
		"mem":       {"memory and scheduler stats", mem},
		"selftest":  {"selftest [NAME]: run the in-guest test suite (cores, spawn, kill, ram, devices)", selftestCmd},
		"halt":      {"power off (stops every process and driver first)", halt},
		"quit":      {"shut down cleanly (same as halt)", halt},
		"/quit":     {"shut down cleanly (same as halt)", halt},
		"/exit":     {"shut down cleanly (same as halt)", halt},
		"reboot":    {"reset the machine (needs a reboot device, e.g. a watchdog)", reboot},
		"kexec":     {"kexec PATH: stop everything (like halt), then boot that godeep Image instead of powering off", kexecCmd},
		"exit":      {"exit this shell (init starts a new one)", nil},
		"lsdev":     {"lsdev [NAME...]: devices (or those whose name starts with NAME), drivers, state", lsdev},
		"irqstat":   {"interrupt lines and counts", irqstat},
		"irqlat":    {"irqlat [N]: measure interrupt-to-goroutine latency", irqlat},
		"dmastat":   {"DMA memory usage", dmastat},
		"date":      {"wall-clock time", date},
		"kbdlight":  {"kbdlight [0-100]: show or set the keyboard backlight", kbdlight},
		"ntp":       {"ntp [SERVER]: set the date from an NTP server (default pool.ntp.org)", ntpCmd},
		"lsblk":     {"disks, partitions and their filesystems", lsblk},
		"evtest":    {"evtest [SECONDS]: input devices and their events (^C stops)", evtest},
		"ls":        {"ls [PATH...]: list a directory (e.g. ls /, ls /Volumes, ls /Volumes/GODEEPDATA, ls /ram)", ls},
		"cat":       {"cat [PATH...]: print files (e.g. cat /Volumes/GODEEPDATA/godeep/log.txt), or stdin", cat},
		"ifconfig":  {"network interface: address, MAC, traffic", ifconfig},
		"bt":        {"bt [status | scan | pair ADDR | connect ADDR | forget ADDR | bonds | load | import ADDR FILE | export [TARGET...]]: Bluetooth LE and classic devices (mice, keyboards, controllers); export: the host's BlueZ bonds (godeep-hosted on Linux)", btCmd},
		"bluetooth": {"bluetooth ...: the same as bt", btCmd},
		"target":    {"target [-a HOST:PORT] sh CMD | logs | shot FILE | put FILE FILE | push [IMAGE] [-reboot] | reboot: drive another godeep over QUIC (TARGET, else TAILSCALE_PEER, else the USB-C address)", targetCmd},
		"goshare":   {"goshare [status | peers | scan | send PEER FILE... | pending | accept ID | trust ID | decline ID | trusted | untrust ID | inbox [PATH] | name [NAME] | tailscale-trust [on|off]]: AirDrop-style file sharing over GoOutside (LAN + Tailscale)", goshareCmd},
		"wifi":      {"wifi [check | scan | join SSID [PASSPHRASE] | leave | on | off | forget SSID | auto | save SSID [PASSPHRASE] | export [TARGET...] | import SOURCE]: BCM4387 status, the native PCIe check, scan, WPA2-PSK join, join a saved network, save the host's networks (godeep-hosted on Linux), or import another godeep.db's", wifiCmd},
		"pprof":     {"pprof NAME [1|2] | pprof profile [SECONDS]: runtime profile (profile, goroutine, heap, allocs, threadcreate, block, mutex) as protobuf", pprofCmd},
		"kbd":       {"kbd [LAYOUT... | repeat DELAY RATE | repeat off | caps KEY]: every keyboard's layouts, key repeat, and what Caps Lock is", kbd},
		"dmesg":     {"dmesg [-f] [-n N] [WORD]: the kernel log, or its lines containing WORD, the first N (-f: follow it until ^C)", dmesg},
		"host":      {"host NAME: look a name up (DNS)", hostCmd},
		"get":       {"get http[s]://HOST/PATH: fetch a URL, print the body", getCmd},
		"curl":      {"curl [-X M] [-H H] [-d D] [-o F] [-iIvLfsSk] [-m S] [-w FMT] URL: HTTP(S) requests for network tests (curl -h)", curlCmd},
		"mount9p":   {"mount9p HOST:PORT NAME: mount a 9P2000.L TCP share (e.g. tools/ninepd)", mount9pCmd},
		"umount":    {"umount NAME: unmount a mounted volume", umount},
		"df":        {"volumes: ram, disks and partitions with a filesystem", df},
		"cp":        {"cp FROM TO: copy a file (e.g. cp /Volumes/GODEEPDATA/a.txt /ram/a.txt)", cp},
		"mv":        {"mv FROM TO: rename in a writable volume", mv},
		"rm":        {"rm PATH...: remove files or empty directories (writable volume)", rm},
		"mkdir":     {"mkdir [-pv] PATH...: make directories (writable volume)", mkdir},
		"unzip":     {"unzip [-l] [-o] FILE.zip [-d DIR]: extract a zip archive (-l: only list it, -o: overwrite files)", unzip},
		"write":     {"write PATH TEXT...: write a line to a file (writable volume)", write},
	} {
		builtins[name] = b
	}
}

// Main returns the shell program. With arguments "-c LINE" it runs LINE and
// exits (what an SSH exec request runs); otherwise it reads commands from
// env.TTY.
func Main(env Env) proc.Main {
	return func(ctx context.Context, p *proc.Proc) error {
		env := env
		env.Sh = NewState()
		t := env.TTY
		if err := loadSavedEnv(ctx, env); err != nil { // setenv's variables, from godeep.db
			report(env.errOut(), "sh", err)
		}
		if len(p.Args) >= 1 && p.Args[0] == "-c" {
			line := strings.Join(p.Args[1:], " ")
			err := runLine(ctx, env, p, line)
			report(env.errOut(), firstWord(line), err)
			return err
		}
		fmt.Fprintln(t, "type 'help' for commands, '/quit' to shut down; Tab completes")
		if t != nil {
			old := t.SetCompleter(completer{env})
			defer t.SetCompleter(old)
		}
		var lastInterrupt time.Time
		for {
			for _, j := range env.Sh.prune() {
				fmt.Fprintf(t, "%%%d done\t%s\n", j.id, j.line)
			}
			fmt.Fprint(t, prompt)
			line, err := t.ReadLine(ctx)
			if errors.Is(err, tty.ErrInterrupt) {
				if env.Halt != nil && !env.NoPower {
					now := time.Now()
					if !lastInterrupt.IsZero() && now.Sub(lastInterrupt) <= 2*time.Second {
						fmt.Fprintln(t, "\nshutting down...")
						return halt(ctx, env, p, nil)
					}
					lastInterrupt = now
					fmt.Fprintln(t, "\n(press ^C again or type /quit to shut down)")
				}
				continue
			}
			lastInterrupt = time.Time{}
			if errors.Is(err, io.EOF) { // ^D at an empty prompt: log out, like any shell
				fmt.Fprintln(t, "logout")
				return nil
			}
			if err != nil {
				return err
			}
			if w := firstWord(line); w == "exit" && len(strings.Fields(line)) == 1 {
				return nil
			}
			report(env.errOut(), firstWord(line), runLine(ctx, env, p, line))
		}
	}
}

func firstWord(line string) string {
	if f := strings.Fields(line); len(f) > 0 {
		return f[0]
	}
	return "sh"
}

// inWindow reports whether a command that has a window opens it: typed at a
// terminal of the desktop, with its output not going to a pipe or a file.
func (e Env) inWindow() bool {
	if e.OpenGio == nil {
		return false
	}
	return e.In == nil && e.Out == nil || e.TTY != nil && e.Out == io.Writer(e.TTY)
}

// out is where builtins print: their pipe or file, else the terminal.
func (e Env) out() io.Writer {
	if e.Out != nil {
		return e.Out
	}
	return e.TTY
}

func help(_ context.Context, env Env, _ *proc.Proc, _ []string) error {
	w := table(env.out())
	fmt.Fprintln(w, "BUILTIN\tDESCRIPTION")
	for _, n := range []string{"help", "which", "type", "clear", "ps", "kill", "uptime", "mem", "selftest", "date", "ntp", "kbdlight", "lsdev", "adt", "devtree", "irqstat", "irqlat", "rtkit", "dmastat", "lsblk", "mkfs.sqlfs", "df", "ls", "cat", "cp", "mv", "rm", "mkdir", "unzip", "write", "mount9p", "umount", "ifconfig", "network", "wifi", "bt", "target", "goshare", "tailscale", "build", "git", "host", "get", "curl", "claude", "focus", "keybind", "ping", "nc", "ssh", "play", "player", "view", "browse", "evtest", "exit", "/quit", "quit", "halt", "reboot", "enable", "probe", "kexec", "dmesg", "pprof", "kbd", "top", "restrict", "ports", "kvd", "kv", "gpu", "wm", "set", "unset", "setenv", "settings", "secrets", "wasm", "source", "scripts", "checkup", "doc", "jobs", "wait", "fg", "true", "false", "test"} {
		b, ok := builtins[n]
		if !ok {
			continue
		}
		fmt.Fprintf(w, "%s\t%s\n", n, b.usage)
	}
	fmt.Fprintln(w, "\t")
	fmt.Fprintln(w, "PROGRAM\tUSAGE")
	for _, pg := range prog.All() {
		fmt.Fprintf(w, "%s\t%s\n", pg.Name, pg.Usage)
	}
	w.Flush()
	fmt.Fprintln(env.out(), "\nA | B pipes A into B; < VOLUME:PATH reads, > / >> VOLUME:PATH writes / appends a file;")
	fmt.Fprintln(env.out(), "a ; b runs both, a && b / a || b runs b if a succeeded / failed; NAME=VALUE sets a variable, $NAME $? $1 use them;")
	fmt.Fprintln(env.out(), "time PIPELINE prints how long it took;")
	fmt.Fprintln(env.out(), "'quotes' keep blanks, $ and | < > & ; in one word; append & to run in the background; ^C kills the foreground; # comments")
	fmt.Fprintln(env.out(), "run a builtin or registered program; prefix with KEY=VAL to set env vars")
	return nil
}

func kill(_ context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: kill PID...")
	}
	for _, a := range args {
		pid, err := strconv.Atoi(a)
		if err != nil {
			return fmt.Errorf("bad pid %q", a)
		}
		if err := env.Table.Kill(pid); err != nil {
			return err
		}
	}
	return nil
}

func uptime(_ context.Context, env Env, _ *proc.Proc, _ []string) error {
	fmt.Fprintf(env.out(), "up %s\n", fmtDur(time.Since(env.Boot)))
	return nil
}

func mem(_ context.Context, env Env, _ *proc.Proc, _ []string) error {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	w := table(env.out())
	fmt.Fprintf(w, "heap in use\t%s\n", fmtBytes(m.HeapInuse))
	fmt.Fprintf(w, "heap objects\t%d\n", m.HeapObjects)
	fmt.Fprintf(w, "total from system\t%s\n", fmtBytes(m.Sys))
	fmt.Fprintf(w, "next GC at\t%s\n", fmtBytes(m.NextGC))
	fmt.Fprintf(w, "free, kept for the heap\t%s\n", fmtBytes(m.HeapIdle))
	fmt.Fprintf(w, "GC cycles\t%d\n", m.NumGC)
	fmt.Fprintf(w, "stopped for GC, in all\t%v\n", time.Duration(m.PauseTotalNs))
	fmt.Fprintf(w, "goroutines\t%d\n", runtime.NumGoroutine())
	fmt.Fprintf(w, "GOMAXPROCS\t%d\n", runtime.GOMAXPROCS(0))
	return w.Flush()
}

func fmtBytes(b uint64) string {
	switch {
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(b)/(1<<10))
	}
	return fmt.Sprintf("%d B", b)
}

func fmtDur(d time.Duration) string {
	if d < time.Minute {
		return d.Truncate(100 * time.Millisecond).String()
	}
	return d.Truncate(time.Second).String()
}

func ifconfig(ctx context.Context, env Env, _ *proc.Proc, _ []string) error {
	if env.Net == nil && env.Tailscale == nil {
		return errors.New("no network on this board")
	}
	if env.Net != nil {
		n, err := cap.Underlying(ctx, env.Net) // describing it needs no authority
		if err != nil {
			return err
		}
		l, ok := n.(dev.Lister)
		if !ok {
			return errors.New("the network doesn't describe itself")
		}
		for _, line := range l.Devices() {
			fmt.Fprintf(env.out(), "eth0: %s\n", line)
		}
	}
	if env.Tailscale != nil {
		snap := env.Tailscale.Snapshot()
		v4, v6, _ := env.Tailscale.IPs()
		if snap.Running && snap.Status.Self.DNSName == "" {
			sctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			if st, err := env.Tailscale.Status(sctx); err == nil {
				snap.Status = st
			}
			cancel()
		}
		if line := formatTailscaleIfconfigState(snap, v4, v6); line != "" {
			fmt.Fprintf(env.out(), "tailscale0: %s\n", line)
		}
	}
	return nil
}

func formatTailscaleIfconfigState(snap tailscale.ServiceState, v4, v6 netip.Addr) string {
	var addrs []string
	seen := map[netip.Addr]bool{}
	addIP := func(ip netip.Addr) {
		ip = ip.Unmap()
		if !ip.IsValid() || seen[ip] {
			return
		}
		seen[ip] = true
		if ip.Is4() {
			addrs = append(addrs, ip.String()+"/32")
		} else {
			addrs = append(addrs, ip.String()+"/128")
		}
	}
	addIP(v4)
	addIP(v6)
	for _, ip := range snap.Status.Self.IPs {
		addIP(ip)
	}

	state := "down"
	switch {
	case snap.Running:
		state = "up"
		if bs := strings.TrimSpace(snap.Status.BackendState); bs != "" && !strings.EqualFold(bs, "Running") {
			state = strings.ToLower(bs)
		}
	case snap.Starting:
		state = "starting"
	}

	addrPart := "no address"
	if len(addrs) > 0 {
		addrPart = strings.Join(addrs, ", ")
	}
	var parts []string
	parts = append(parts, fmt.Sprintf("%s (tailscale, %s)", addrPart, state))
	if dns := strings.TrimSuffix(strings.TrimSpace(snap.Status.Self.DNSName), "."); dns != "" {
		parts = append(parts, "dns "+dns)
	} else if h := strings.TrimSpace(snap.Hostname); h != "" {
		parts = append(parts, "host "+h)
	}
	if tn := strings.TrimSpace(snap.Status.TailnetName); tn != "" {
		parts = append(parts, "tailnet "+tn)
	}
	if snap.Running && len(snap.Status.Peers) > 0 {
		online := 0
		for _, p := range snap.Status.Peers {
			if p.Online {
				online++
			}
		}
		parts = append(parts, fmt.Sprintf("peers %d (%d online)", len(snap.Status.Peers), online))
	}
	if !snap.Running && snap.AuthURL != "" {
		parts = append(parts, "login "+snap.AuthURL)
	}
	if !snap.Running && snap.LastError != "" {
		parts = append(parts, "err "+snap.LastError)
	}
	return strings.Join(parts, ", ")
}

// isEnvAssign reports whether tok looks like KEY=VALUE with an identifier KEY.
func isEnvAssign(tok string) bool {
	k, _, ok := strings.Cut(tok, "=")
	if !ok || k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' || (i > 0 && c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func dmesg(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if env.Log == nil {
		return errors.New("no kernel log")
	}
	follow, word, limit, err := dmesgArgs(args)
	if err != nil {
		return err
	}
	var c <-chan []byte
	if follow {
		c = env.Log.Follow(ctx) // before printing, so no line falls in between
	}
	if n := env.Log.Dropped(); n > 0 && word == "" {
		fmt.Fprintf(env.out(), "(%d bytes of older log dropped)\n", n)
	}
	env.out().Write(dmesgFilter(env.Log.Bytes(), word, limit))
	if !follow {
		return nil
	}
	var intr <-chan struct{}
	if env.TTY != nil {
		intr = env.TTY.Interrupts()
	}
	for {
		select {
		case line, ok := <-c:
			if !ok {
				return nil
			}
			env.out().Write(dmesgFilter(line, word, 0))
		case <-intr:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// dmesgArgs parses dmesg [-f] [-n N] [WORD]. Scripts filter with WORD and
// -n instead of a pipe: mvdan's pipes need os.Pipe, which godeep lacks.
func dmesgArgs(args []string) (follow bool, word string, limit int, err error) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-f":
			follow = true
		case a == "-n" && i+1 < len(args):
			i++
			if limit, err = strconv.Atoi(args[i]); err != nil || limit < 1 {
				return false, "", 0, fmt.Errorf("dmesg: bad -n %q", args[i])
			}
		case word == "" && !strings.HasPrefix(a, "-"):
			word = a
		default:
			return false, "", 0, errors.New("usage: dmesg [-f] [-n N] [WORD]")
		}
	}
	return follow, word, limit, nil
}

// dmesgFilter keeps the lines of b containing word ("": all), the first
// limit of them (0: no limit).
func dmesgFilter(b []byte, word string, limit int) []byte {
	if word == "" && limit == 0 {
		return b
	}
	var out []byte
	n := 0
	for len(b) > 0 && (limit == 0 || n < limit) {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i+1], b[i+1:]
		} else {
			b = nil
		}
		if word == "" || bytes.Contains(line, []byte(word)) {
			out = append(out, line...)
			n++
		}
	}
	return out
}

// pprofCmd writes a runtime profile. Through ssh (no terminal) the
// protobuf goes out unchanged: ssh godeep pprof profile 5 > cpu.pb.gz (or
// heap, goroutine, etc.), then go tool pprof cpu.pb.gz on the host.
func pprofCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 || len(args) > 2 {
		names := []string{"profile", "trace"}
		for _, p := range pprof.Profiles() {
			names = append(names, p.Name())
		}
		return fmt.Errorf("usage: pprof NAME [1|2|SECONDS] (NAME: %s)", strings.Join(names, ", "))
	}
	if args[0] == "profile" || args[0] == "trace" {
		secs := 5.0
		if len(args) == 2 {
			v, err := strconv.ParseFloat(args[1], 64)
			if err != nil || v <= 0 {
				return fmt.Errorf("bad duration %q", args[1])
			}
			secs = v
		}
		start, stop := pprof.StartCPUProfile, pprof.StopCPUProfile
		if args[0] == "trace" { // for go tool trace: what every goroutine waited for
			start, stop = trace.Start, trace.Stop
		}
		if err := start(env.out()); err != nil {
			return err
		}
		timer := time.NewTimer(time.Duration(secs * float64(time.Second)))
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
		stop()
		return nil
	}
	p := pprof.Lookup(args[0])
	if p == nil {
		return fmt.Errorf("no profile %q", args[0])
	}
	debug := 0
	if len(args) == 2 {
		var err error
		if debug, err = strconv.Atoi(args[1]); err != nil {
			return fmt.Errorf("debug level %q", args[1])
		}
	}
	return p.WriteTo(env.out(), debug)
}
