package godev

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

// Var is one variable: what the Makefile's `NAME ?= default` lines were.
type Var struct {
	Name string
	Doc  string
	Def  func(r *Run) string // the default; nil: empty
}

func lit(s string) func(*Run) string { return func(*Run) string { return s } }

// varTable is every variable godev reads. godev config refuses names not here,
// so a typo is an error instead of a setting nothing reads.
var varTable = []Var{
	// building
	{"BOARD", "bare-metal board: virt (Parallels) or applem1 (this Mac)", lit("virt")},
	{"GODEEP_TAGS", "build tags for the kernel (default: the board's)", func(r *Run) string { return boardOf(r).Tags }},
	{"GODEEP_GO", "the GOOS=godeep go command", func(r *Run) string { return r.Path("goos-godeep-goarch-arm64/bin/go" + exe(runtime.GOOS)) }},
	{"GODEEP_GO_SRC", "where the godeep Go toolchain's source is", func(r *Run) string { return r.Path("goos-godeep-goarch-arm64") }},
	{"GODEEP_LDFLAGS", "kernel link flags (default: -s -w -T TEXT_START -R 0x1000)", nil},
	{"NOGC", "1: the kernel never runs the garbage collector", nil},
	{"NOFW", "1: build the applem1 kernel even without the Wi-Fi/Bluetooth firmware it embeds", nil},
	{"CGO_ENABLED", "1: cgo for builds that can use it (everywhere64's android/ios)", nil},
	// ssh, GoOutside
	{"SSH_PORT", "the macapp's sshd port on 127.0.0.1", lit("2222")},
	{"HTTP_PORT", "the macapp's httpd port", lit("8080")},
	{"SSH_AUTHORIZED_KEYS", "more public key files for sshd's authorized_keys (space separated)", nil},
	{"CMD", "ssh/gooutside: one command to run (ssh: empty is an interactive shell)", nil},
	{"GOOUTSIDE_ADDR", "the gooutside service's address", lit("10.211.55.4:5640")},
	{"GOOUTSIDE_SUB", "gooutside subcommand", lit("exec")},
	{"TARGET", "push: usb or HOST:PORT", lit("usb")},
	{"ADDR", "deploy/goboot-push: GoBoot netload host:port (e.g. 100.x.y.z:5650)", nil},
	{"NOREBOOT", "macOS deploy: 1 sets the next boot and does not restart", nil},
	{"NOW", "macOS deploy: restart at once, no 5 s countdown", nil},
	// the Mac
	{"DRY", "native/ESP deploy/slot/promote: show the steps, change nothing. Slot net/local deploy: dry-run by default; DRY=0 (or CONFIRM=1) writes", nil},
	{"CONFIRM", "deploy MODE=net|local: 1 performs the write (slot deploys dry-run unless set)", nil},
	{"MODE", "deploy: auto|net|local|esp (ADDR → net; mounted BOOTGODEEP* → local; else ESP GoBoot pack)", lit("auto")},
	{"SELECT", "deploy net/local: 1 (default) mark slot active after deploy; 0 leave active pointer alone", lit("1")},
	{"SAFE", "native: safe mode (godeep.safe)", nil},
	{"DEBUG", "native: godeep.debug", nil},
	{"REBOOT", "native/slot/goboot deploy/deploy net: reboot into the deployed image", nil},
	{"STABLE", "native: deploy in the stable slot", nil},
	{"GOBOOT", "native/deploy: always 1 (GoBoot is the sole native loader; m1n1 install path removed)", lit("1")},
	{"DEFAULT", "native/slot: godeep or omarchy as the default boot", nil},
	{"SLOT", "slot: stable|latest|1|2 (deploy/goboot-push: 1|2 = BOOTGODEEP1|2; empty = inactive)", nil},
	{"BOOTARGS", "kernel command line words (godeep.native, godeep.smp, ...)", nil},
	// hwloop / multiboot
	{"IMAGE", "hwloop remote/multiboot: prebuilt applem1 Image path (empty builds fresh)", nil},
	{"TESTS", "hwloop multiboot: comma-separated selftests for godeep target (default TestSMP,TestAIC)", nil},
	{"LIMIT", "hwloop multiboot: per-boot selftest timeout in seconds (default 120)", nil},
	{"DEPLOY_GOBOOT", "hwloop multiboot: 1 rebuilds and deploys GoBoot latest.bin before testing", nil},
	{"NO_PROGRESS", "hwloop remote/multiboot: 1 skips updating docs/progress.db and docs/Progress.md", nil},
	{"PROGRESS_DRIVER", "hwloop remote/multiboot: override docs/progress.db driver column", nil},
	{"PROGRESS_CAP", "hwloop remote/multiboot: override docs/progress.db capability column", nil},
	{"AGENT", "hwloop remote/multiboot: agent name recorded in docs/progress.db (default GODEV_AGENT or gemini)", nil},
	{"OMARCHY_HOST", "hwloop multiboot: SSH host for Omarchy verification (default ADDR host)", nil},
	{"MACOS_HOST", "hwloop multiboot: SSH host for macOS verification (default ADDR host)", nil},
	{"SSH_KEY", "hwloop multiboot: SSH private key path for Omarchy/macOS probes (default bin/ssh/id_ed25519)", nil},
	{"GODEEPDATA_MNT", "where GODEEPDATA is mounted on this host", lit("/Volumes/GODEEPDATA")},
	{"BOOTGODEEP1_MNT", "deploy local: mount point for BOOTGODEEP1 (default /Volumes/BOOTGODEEP1 on macOS)", nil},
	{"BOOTGODEEP2_MNT", "deploy local: mount point for BOOTGODEEP2 (default /Volumes/BOOTGODEEP2 on macOS)", nil},
	{"PRIVATE_DIR", "private credentials directory (secrets.env and ai/ CLI auth files; default: ../godeep-private)", func(r *Run) string { return filepath.Join(filepath.Dir(r.root), "godeep-private") }},
	{"TOOLCHAIN_DIR", "toolchain: where to write go/root and go/godeep (default: go/ on GODEEPDATA, when mounted here); a name ending in .zip: one archive of both, for GODEEPDATA:/go/src.zip", toolchainDir},
	{"LOG", "check-native: a log file instead of GODEEPDATA's", nil},
	{"ADT_DEPTH", "adt: ioreg depth", nil},
	{"ADT_NAME", "adt: ioreg node name", nil},
	{"ADT_VERBOSE", "adt: 1 for every property", nil},
	// Parallels
	{"PD_VM", "the Parallels VM", lit("GoDeep")},
	{"PD_CPUS", "VM cores (default: this host's cores - 2)", func(*Run) string { return strconv.Itoa(max(1, runtime.NumCPU()-2)) }},
	{"PD_MEM", "VM memory in MB (default: 62% of this host's, at least 4096)", func(r *Run) string { return strconv.Itoa(defaultPDMem(r)) }},
	{"PD_MODE", "display mode efiboot sets: max, WxH, or empty for the firmware's", lit("max")},
	{"PD_HIRES", "Retina video: on or off", lit("on")},
	{"PD_VIDEO", "video adapter: virtio or parallels", lit("virtio")},
	{"PD_VIEW", "startup view: fullscreen, window, coherence, headless, same", lit("fullscreen")},
	{"PD_EXTRA_SET", "more prlctl set flags", lit("--faster-vm on --pmu-virt on")},
	{"PD_SHOW", "1: open Parallels Desktop after starting the VM", nil},
	{"HOT", "launch: 0 builds and starts once instead of watching", lit("1")},
	{"SCENARIO", "pdlook scenario (tools/pdlook/scenarios/NAME.look)", lit("desktop")},
	{"LOOK", "0: skip the visual check after make parallels / make check-parallels", lit("1")},
	{"APPROVE", "1: save pdlook frames as golden", nil},
	{"REUSE", "check: 1 uses the running VM", nil},
}

// varIndex is varTable by name (filled in init: varTable's defaults
// call lookupVar, so it can't refer to varTable directly).
var varIndex = map[string]Var{}

func init() {
	for _, v := range varTable {
		varIndex[v.Name] = v
	}
}

func lookupVar(name string) (Var, bool) {
	v, ok := varIndex[name]
	return v, ok
}

// Vars resolves variables: arguments, environment, godeep.db, default.
type Vars struct {
	args  map[string]string
	saved map[string]string // dev.build in godeep.db
	store *settings.Store   // nil: this host has no data directory
}

func loadVars(ctx context.Context, args map[string]string) (*Vars, error) {
	v := &Vars{args: args, saved: map[string]string{}}
	vol, err := hostdir.OpenUserData()
	if err != nil {
		return v, nil // no data directory: defaults only
	}
	v.store = settings.Open(vol)
	items, err := v.store.List(ctx, settings.DevBuild)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", v.store.Path(), err)
	}
	for _, it := range items {
		var s string
		if json.Unmarshal(it.Value, &s) == nil {
			v.saved[it.Key] = s
		}
	}
	return v, nil
}

func (v *Vars) with(args map[string]string) *Vars {
	return &Vars{args: args, saved: v.saved, store: v.store}
}

// Get is name's value and where it came from.
func (v *Vars) Get(r *Run, name string) string {
	val, _ := v.lookup(r, name)
	return val
}

func (v *Vars) lookup(r *Run, name string) (val, from string) {
	if s, ok := v.args[name]; ok {
		return s, "argument"
	}
	if s, ok := os.LookupEnv(name); ok {
		return s, "environment"
	}
	if s, ok := v.saved[name]; ok {
		return s, "godeep.db"
	}
	if d, ok := lookupVar(name); ok && d.Def != nil {
		return d.Def(r), "default"
	}
	return "", "default"
}

// defaultPDMem: ~62% of this host's RAM in whole GB, at least 4 GB.
func defaultPDMem(r *Run) int {
	mb := hostMemMB(r)
	if mb == 0 {
		mb = 4096
	}
	m := (mb * 62 / 100) / 1024 * 1024
	return max(m, 4096)
}

// hostMemMB is this host's RAM (0: unknown).
func hostMemMB(r *Run) int {
	switch runtime.GOOS {
	case "darwin":
		out, err := r.Output("sysctl", "-n", "hw.memsize")
		if err == nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64); err == nil {
				return int(n >> 20)
			}
		}
	case "linux":
		b, err := os.ReadFile("/proc/meminfo")
		if err == nil {
			for _, l := range strings.Split(string(b), "\n") {
				if f := strings.Fields(l); len(f) >= 2 && f[0] == "MemTotal:" {
					kb, _ := strconv.Atoi(f[1])
					return kb >> 10
				}
			}
		}
	}
	return 0
}

// ---- godev vars, godev config ----

func init() {
	add("vars", "every variable, its value and where it came from", func(r *Run, _ []string) error {
		return printVars(r, true)
	})
	addArgs("config", "config [list | get NAME | set NAME VALUE | unset NAME]: variables kept in godeep.db (dev.build)", configCmd)
}

func printVars(r *Run, docs bool) error {
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tVALUE\tFROM\tWHAT")
	for _, d := range varTable {
		val, from := r.vars.lookup(r, d.Name)
		doc := ""
		if docs {
			doc = d.Doc
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", d.Name, val, from, doc)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if r.vars.store != nil {
		fmt.Printf("saved ones are in %s (namespace %s; godev config set NAME VALUE)\n",
			filepath.Join(hostdir.UserData(), settings.File), settings.DevBuild)
	}
	return nil
}

func configCmd(r *Run, args []string) error {
	st := r.vars.store
	if st == nil {
		return fmt.Errorf("this host has no data directory for godeep.db")
	}
	usage := fmt.Errorf("usage: godev config [list | get NAME | set NAME VALUE | unset NAME]")
	if len(args) == 0 || args[0] == "list" {
		names := make([]string, 0, len(r.vars.saved))
		for n := range r.vars.saved {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) == 0 {
			fmt.Println("nothing saved: every variable has its default (godev vars)")
		}
		for _, n := range names {
			fmt.Printf("%s=%s\n", n, r.vars.saved[n])
		}
		return nil
	}
	if len(args) < 2 {
		return usage
	}
	name := args[1]
	if _, ok := lookupVar(name); !ok {
		return fmt.Errorf("no variable %s (godev vars lists them)", name)
	}
	switch {
	case args[0] == "get" && len(args) == 2:
		fmt.Println(r.V(name))
		return nil
	case args[0] == "set" && len(args) >= 3:
		return st.Put(r.ctx, settings.DevBuild, name, strings.Join(args[2:], " "))
	case args[0] == "unset" && len(args) == 2:
		return st.Delete(r.ctx, settings.DevBuild, name)
	}
	return usage
}
