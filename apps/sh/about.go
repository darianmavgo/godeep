package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/assets/dtb"
	macdocs "godeep/docs/mac"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/irq"
	"godeep/kernel/proc"
	"godeep/pkg/machw"
	"godeep/pkg/settings"
	"godeep/pkg/sqlvfs"
)

// about: About System, the software and every node of the Mac's device tree with the
// driver that drives it and the last thing known of its IO. It measures
// nothing itself. What it shows comes from the device manager, the kernel
// log and the interrupt counts of this boot, or from the last boot recorded
// in godeep.db (mac_hardware), with its date. A device none of them knows
// says so. The window is aboutgio.go.

func init() {
	builtins["about"] = builtin{"about [-text] [CATEGORY]: About System: the software, and every device in the Mac's device tree, its driver's source and its last IO status", aboutCmd}
}

// Kinds of device, each with an icon of the default font (Nerd Font,
// Material Design Icons). Apple's own symbols are licensed only for apps on
// Apple's systems (Xcode and Apple SDKs Agreement, 2.10).
type hwKind struct {
	icon rune
	name string
}

var (
	kindChip    = hwKind{0xf061a, "Chip block"}
	kindNode    = hwKind{0xf04aa, "Tree node"}
	kindDisplay = hwKind{0xf0379, "Display"}
	kindMedia   = hwKind{0xf0381, "Video engine"}
	kindPower   = hwKind{0xf0425, "Power"}
	kindAudio   = hwKind{0xf095b, "Audio"}
	kindInput   = hwKind{0xf030c, "Keyboard and trackpad"}
	kindRadio   = hwKind{0xf05a9, "Wi-Fi"}
	kindUSB     = hwKind{0xf0553, "USB"}
	kindShield  = hwKind{0xf099d, "IOMMU (DMA isolation)"}
	kindBus     = hwKind{0xf0d3d, "Bus"}
	kindCamera  = hwKind{0xf0100, "Camera"}
	kindDisk    = hwKind{0xf02ca, "SSD"}
	kindMemory  = hwKind{0xf035b, "Memory"}
	kindIce     = hwKind{0xf0717, "Icestorm efficiency core"}
	kindFire    = hwKind{0xf0238, "Firestorm performance core"}
	kindGPU     = hwKind{0xf08ae, "GPU"}
)

// kindRules: the first rule with a word in the node's compatible strings or
// name decides.
var kindRules = []struct {
	words string
	kind  hwKind
}{
	{"icestorm-pmu firestorm-pmu", hwKind{0xf029a, "Performance counters"}},
	{"icestorm", kindIce},
	{"firestorm", kindFire},
	{"-dart -sart", kindShield},
	{"mailbox", hwKind{0xf01ee, "Coprocessor mailbox"}},
	{"mesa fingerprint", hwKind{0xf0237, "Fingerprint sensor"}},
	{",sep securerom iboot sepfw nfc stockholm", hwKind{0xf033e, "Security hardware"}},
	{"-aes", hwKind{0xf0306, "Crypto engine"}},
	{"t6000-ane", hwKind{0xf09d1, "Neural Engine"}},
	{"agx", kindGPU},
	{"-mcc", kindMemory},
	{"nvme-ans", kindDisk},
	{"pci17a0,9755 sd-card", hwKind{0xf0479, "SD card"}},
	{"spi-nor", hwKind{0xf129e, "Flash"}},
	{"t6000-isp", kindCamera},
	{"-avd -ave -prores", kindMedia},
	{"-jpeg -scaler", hwKind{0xf02e9, "Image engine"}},
	{"aop-audio", hwKind{0xf036c, "Microphones"}},
	{"tas2764 sn012776", hwKind{0xf04c3, "Speaker"}},
	{"cs42l84", hwKind{0xf02cb, "Headphones"}},
	{"macaudio -mca admac dpaudio", kindAudio},
	{"spi-hid", kindInput},
	{"fpwm pwm-leds", hwKind{0xf0335, "Light"}},
	{"-dcp display dpin panel framebuffer dp855", kindDisplay},
	{"pci14e4,5f71", hwKind{0xf00af, "Bluetooth"}},
	{"pci14e4,4433 wifibt uwb", kindRadio},
	{"acio usb4 nhi pciec", hwKind{0xf140b, "Thunderbolt / USB4"}},
	{"usb dwc3 atcphy cd321", kindUSB},
	{"tmp103", hwKind{0xf050f, "Temperature sensor"}},
	{"battery", hwKind{0xf0079, "Battery"}},
	{"aop-als aop-las aop-accel aop-gyro hwmon", hwKind{0xf029a, "Sensor"}},
	{"rtc timer timebase nco clock wdt", hwKind{0xf0150, "Clock or timer"}},
	{"pmgr pmic pmp spmi dwi smc cpufreq reboot regulator operating-points", kindPower},
	{"uart serial", hwKind{0xf065c, "Serial port"}},
	{"pinctrl gpio i2c -spi pcie simple-bus", kindBus},
	{"interrupt aic", hwKind{0xf04e1, "Interrupt controller"}},
}

func kindOf(name, compats string) hwKind {
	if compats == "" {
		return kindNode
	}
	s := strings.ToLower(compats + " " + name)
	for _, r := range kindRules {
		for _, w := range strings.Fields(r.words) {
			if strings.Contains(s, w) {
				return r.kind
			}
		}
	}
	return kindChip
}

// hwGroups is the sidebar: what the machine is, the whole tree, and the
// catalog's categories.
var hwGroups = []struct {
	id, name string
	kind     hwKind
}{
	{groupOverview, "Overview", hwKind{0xf02fd, "Overview"}},
	{groupTree, "Device Tree", kindNode},
	{"cpu", "Processors", kindFire},
	{"gpu", "GPU & Neural", kindGPU},
	{"memory", "Memory", kindMemory},
	{"storage", "Storage", kindDisk},
	{"display", "Displays", kindDisplay},
	{"media", "Video Engines", kindMedia},
	{"camera", "Camera", kindCamera},
	{"audio", "Audio", kindAudio},
	{"input", "Keyboard", kindInput},
	{"wireless", "Wireless", kindRadio},
	{"usb_tb", "USB & TB", kindUSB},
	{"power_sensors", "Power", kindPower},
	{"security", "Security", kindShield},
	{"platform", "Platform", kindBus},
	{groupExtra, "Not in Tree", kindChip},
}

const (
	groupOverview = "overview"
	groupTree     = "tree"  // every node, in the tree's order
	groupExtra    = "other" // running devices the tree doesn't have
)

// ioLevel colors a status.
type ioLevel int

const (
	ioNone ioLevel = iota // nothing reports on the device
	ioGood
	ioWarn
	ioBad
	ioOld // recorded, not from a running driver
)

type ioStatus struct {
	level ioLevel
	text  string
	more  [][2]string // for the details
}

// hwNode is a line of the window.
type hwNode struct {
	id, name, group string
	depth           int
	kind            hwKind
	compats         string
	row             *machw.Row // the catalog's; nil: tree plumbing
	node            *fdt.Node  // nil: not in the tree
	driver, why     string     // source path, or why there is none
	off             bool       // the tree disables it on this Mac
}

// hwTree is what doesn't change while the window is open.
type hwTree struct {
	nodes []*hwNode // the tree's order
	live  bool      // the tree this machine booted with is the Mac's
	model string
	match *machw.Matcher
}

const noDriver = "no driver"

// readHWTree lays out the tree and its drivers. It reads no files, so it
// takes milliseconds; savedHW is the slow part.
func readHWTree(env Env) (*hwTree, error) {
	t := &hwTree{}
	root := env.DeviceTree
	if t.live = root != nil && (root.Compatible("apple,j316s") || root.Compatible("apple,t6000")); !t.live {
		var err error
		if root, err = fdt.Parse(dtb.J316s); err != nil {
			return nil, err
		}
	}
	if m := root.Strings("model"); len(m) > 0 {
		t.model = m[0]
	}
	rows := machw.BuildFromTree(root)
	t.match = machw.NewMatcher(rows)
	byID := make(map[string]*machw.Row, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}
	root.Walk(func(n *fdt.Node) {
		compats := n.Strings("compatible")
		h := &hwNode{id: n.Path, name: n.Name, node: n, depth: strings.Count(strings.TrimSuffix(n.Path, "/"), "/"),
			compats: strings.Join(compats, ", "), driver: machw.DriverForCompatible(compats)}
		if n.Parent == nil {
			h.name = t.model
		}
		if st := n.Strings("status"); len(st) > 0 {
			h.off = st[0] == "disabled"
		}
		if r := byID[n.Path]; r != nil {
			h.row, h.name, h.group = r, r.Name, r.Category
			h.driver, h.why = machw.DriverPath(*r)
			delete(byID, n.Path)
		}
		h.kind = kindOf(n.Name, h.compats)
		if n.Parent == nil {
			h.kind = hwKind{0xf0322, "Computer"}
		}
		t.nodes = append(t.nodes, h)
	})
	for i := range rows { // blocks only Apple's own tree has
		if r := &rows[i]; byID[r.ID] != nil {
			h := &hwNode{id: r.ID, name: r.Name, group: r.Category, depth: 1, row: r, compats: r.AllCompatibles, kind: kindOf(r.Name, r.Compatible)}
			h.driver, h.why = machw.DriverPath(*r)
			t.nodes = append(t.nodes, h)
		}
	}
	return t, nil
}

// hwSaved is what earlier syncs recorded of each device, by node id.
type hwSaved map[string]*machw.Row

// savedHW reads the records: this machine's, else the ones built in. On the
// Mac it can take seconds, because the database is read page by page from
// the disk, so nothing should wait for it that can be shown without.
func savedHW(ctx context.Context, env Env) hwSaved {
	start := time.Now()
	was, err := recordedHW(ctx, env)
	if d := time.Since(start); d > time.Second && env.Log != nil {
		env.Log.Printf("about: reading the saved device records took %v", d.Round(time.Millisecond))
	}
	if err != nil {
		was, _ = machw.LoadRowsFromBytes(ctx, macdocs.HardwareDB)
	}
	m := make(hwSaved, len(was))
	for i := range was {
		m[was[i].ID] = &was[i]
	}
	return m
}

// recordedHW reads mac_hardware from godeep.db without writing to it.
func recordedHW(ctx context.Context, env Env) ([]machw.Row, error) {
	if env.FS == nil {
		return nil, errors.New("no filesystem")
	}
	vol, err := env.FS.Open(ctx, "GODEEPDATA")
	if err != nil {
		return nil, err
	}
	sv, err := sqlvfs.Register(vol)
	if err != nil {
		return nil, err
	}
	defer sv.Close()
	db, err := sqlite3.Open(sv.URI(settings.File) + "&mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetInterrupt(ctx)
	rows, err := machw.QueryRows(ctx, db, machw.Filter{})
	if err == nil && len(rows) == 0 {
		err = errors.New("no hardware recorded")
	}
	return rows, err
}

// hwLive is what this boot knows of its devices now.
type hwLive struct {
	stat  map[string]ioStatus // by node id
	extra []*hwNode           // running devices without a node
	src   map[string]string   // by node id: the driver this build runs
	saved hwSaved             // nil: still being read
	boot  time.Time           // when this boot of the Mac began; zero: not known, or not the Mac
}

func readHWLive(env Env, t *hwTree, saved hwSaved) *hwLive {
	l := &hwLive{saved: saved, stat: map[string]ioStatus{}, src: map[string]string{}}
	if now := wallNow(env)(); t.live && !env.Boot.IsZero() && now.Year() > 2000 { // else the clock isn't set
		l.boot = now.Add(-time.Since(env.Boot)).Truncate(time.Minute) // records have minutes
	}
	list := env.Dev.List()
	names := map[string]bool{}
	for _, s := range list {
		names[s.Name] = true
	}
	said := map[string]machw.Trace{}
	if env.Log != nil {
		buf, dropped := env.Log.Snapshot()
		lines, _ := machw.DriverLinesSince(buf, dropped, 0, names)
		for _, x := range lines {
			said[x.Device] = x
		}
	}
	irqs := map[int]irq.LineStat{}
	if env.IRQ != nil {
		lines, _ := env.IRQ.Stats()
		for _, x := range lines {
			irqs[x.ID] = x
		}
	}
	byNode := map[string]string{}
	for _, n := range t.nodes {
		if n.node != nil && n.compats != "" {
			byNode[n.node.Name+"|"+strings.Split(n.compats, ", ")[0]] = n.id
		}
	}
	for _, s := range list {
		st := liveStatus(s, said[s.Name], irqs)
		var ids []string
		if t.live {
			if ids = t.match.IDs(s); len(ids) == 0 {
				if id := byNode[s.Name+"|"+s.Compatible]; id != "" {
					ids = []string{id}
				}
			}
		}
		src := dev.DriverSource(s.Compatible)
		if len(ids) == 0 {
			h := &hwNode{id: "dev:" + s.Name, name: s.Name, group: groupExtra, compats: s.Compatible, kind: kindOf(s.Name, s.Compatible), driver: src}
			l.extra = append(l.extra, h)
			ids = []string{h.id}
		}
		for _, id := range ids {
			if s.State == dev.NoDriver { // leaves what was recorded in sight
				continue
			}
			if old, ok := l.stat[id]; ok && old.level != ioNone && st.level != ioBad {
				continue
			}
			l.stat[id] = st
			if src != "" {
				l.src[id] = src
			}
		}
	}
	return l
}

// liveStatus is what a running driver last said.
func liveStatus(s dev.Status, said machw.Trace, irqs map[int]irq.LineStat) ioStatus {
	st := ioStatus{level: ioWarn, text: machw.FormatDevState(s)}
	switch s.State {
	case dev.Ready:
		st.level = ioGood
	case dev.Failed:
		st.level = ioBad
	}
	st.more = append(st.more, [2]string{"Device", s.Name}, [2]string{"Driver state", st.text})
	if s.Restarts > 0 {
		st.more = append(st.more, [2]string{"Restarts", fmt.Sprint(s.Restarts)})
	}
	if said.Line != "" {
		line := strings.TrimPrefix(said.Line, s.Name+": ")
		if s.Err == nil {
			st.text = string(s.State) + ": " + line
		}
		st.more = append(st.more, [2]string{"Last log line", fmt.Sprintf("%.3f s after boot: %s", float64(said.TMS)/1000, line)})
	}
	for _, id := range s.IRQ {
		if q, ok := irqs[id]; ok {
			st.more = append(st.more, [2]string{fmt.Sprintf("Interrupt %d", id), fmt.Sprintf("%d taken, served in %v on average, %v at most", q.Count, q.AvgDone, q.MaxDone)})
		}
	}
	return st
}

// status is the last IO status of n: of this boot, else the recorded one.
func (l *hwLive) status(n *hwNode) ioStatus {
	if st, ok := l.stat[n.id]; ok {
		return st
	}
	if n.off {
		return ioStatus{text: "off: disabled in the device tree"}
	}
	if n.node != nil && (n.compats == "" || n.node.Parent == nil) {
		return ioStatus{} // no device, nothing to report
	}
	r := l.saved[n.id]
	if n.row != nil && l.saved == nil {
		return ioStatus{text: "reading the saved records…"}
	}
	if r == nil || r.LastBootState == "" || r.LastBootState == noDriver {
		return ioStatus{text: "none recorded"}
	}
	when := "date unknown (the clock wasn't set)"
	full := when
	if at, ok := machw.RecordedAt(r.LastBootAt); ok {
		at = at.In(deskZone())
		when, full = at.Format("2 Jan 2006 15:04"), at.Format("2 Jan 2006 15:04 MST")
		if !l.boot.IsZero() && !at.Before(l.boot) {
			when, full = "this boot, "+at.Format("15:04"), full+", in this boot"
		}
	}
	st := ioStatus{level: ioOld, text: when + ": " + r.LastBootState,
		more: [][2]string{{"Recorded", full}, {"Recorded state", r.LastBootState}}}
	if machw.Inferred(r.LastBootState) {
		st.text += " (inferred)"
		st.more = append(st.more, [2]string{"How it is known", "GoDeep's boot, or the device that uses this one, was running; it reported nothing itself"})
	}
	if r.BootStatus == machw.StatusFailed {
		st.level = ioBad
	}
	if r.LastBootRev != "" {
		st.more = append(st.more, [2]string{"Recorded by", r.LastBootRev})
	}
	return st
}

// source is where n's driver is: the file this build registered it from, or
// the catalog's path.
func (l *hwLive) source(n *hwNode) string {
	if l != nil && l.src[n.id] != "" {
		return l.src[n.id]
	}
	if n.driver != "" {
		return n.driver
	}
	if n.compats == "" || n.row == nil && n.group != groupExtra {
		return "" // plumbing needs none
	}
	return noDriver
}

// inGroup lists the nodes of a group, by name except in the whole tree.
func (t *hwTree) inGroup(l *hwLive, id string) []*hwNode {
	switch id {
	case groupTree:
		return t.nodes
	case groupExtra:
		if l == nil {
			return nil
		}
		return l.extra
	}
	var out []*hwNode
	for _, n := range t.nodes {
		if n.group == id {
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// about says whose tree this is and where the statuses are from.
func (t *hwTree) about() string {
	if t.live {
		return "This Mac's boot device tree. A status with a date is from an earlier boot; the others are from this one."
	}
	return "This machine isn't the Mac: the tree is the one built into GoDeep, and each status is from the Mac's last recorded boot."
}

// details are the lines about a chosen node.
func (n *hwNode) details(l *hwLive) [][2]string {
	st := l.status(n)
	src := l.source(n)
	if n.why != "" && src == noDriver {
		src = noDriver + ": " + n.why
	}
	if src == "" {
		src = "not a device of its own"
	}
	if st.text == "" {
		st.text = "none: not a device"
	}
	out := [][2]string{{"Kind", n.kind.name}, {"Driver", src}, {"Last IO status", st.text}}
	out = append(out, st.more...)
	if n.row != nil {
		out = append(out, [2]string{"Apple path", n.row.ADTPath})
		if n.row.Notes != "" {
			out = append(out, [2]string{"Notes", n.row.Notes})
		}
	}
	if n.node == nil {
		return append(out, [2]string{"Compatible", n.compats})
	}
	out = append(out, [2]string{"Tree path", n.node.Path})
	if regs := n.node.Reg(); len(regs) > 0 {
		var s []string
		for _, r := range regs {
			s = append(s, fmt.Sprintf("%#x+%#x", r.Base, r.Size))
		}
		out = append(out, [2]string{"Registers", strings.Join(s, ", ")})
	}
	one := *n.node
	one.Children = nil
	var b bytes.Buffer
	one.Format(&b, true)
	for _, line := range strings.Split(b.String(), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " = "); ok {
			out = append(out, [2]string{k, v})
		}
	}
	return out
}

func aboutCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	text, group := false, ""
	for _, a := range args {
		switch {
		case a == "-text":
			text = true
		case group == "" && hwGroupIndex(a) >= 0:
			group = a
		default:
			var ids []string
			for _, g := range hwGroups {
				ids = append(ids, g.id)
			}
			return fmt.Errorf("usage: about [-text] [CATEGORY], one of %s", strings.Join(ids, ", "))
		}
	}
	if group == "" {
		group = groupOverview
	}
	if !text && env.OpenGio != nil && env.In == nil && env.Out == nil {
		return env.OpenGio(ctx, aboutTitle, newAboutApp(env, group))
	}
	tw := tabwriter.NewWriter(env.out(), 0, 4, 2, ' ', 0)
	section := func(s infoSection) error {
		fmt.Fprintf(tw, "%s\n", s.title)
		for _, kv := range s.lines {
			fmt.Fprintf(tw, "  %-20s\t%s\n", kv[0], kv[1])
		}
		return tw.Flush()
	}
	if group == groupOverview { // before the wait for the records
		if err := section(softwareInfo(env)); err != nil {
			return err
		}
	}
	t, err := readHWTree(env)
	if err != nil {
		return err
	}
	l := readHWLive(env, t, savedHW(ctx, env))
	if err := ctx.Err(); err != nil {
		return err
	}
	if group == groupOverview {
		return section(t.hardwareInfo(l))
	}
	fmt.Fprintln(tw, "KIND\tDEVICE\tDRIVER\tLAST IO STATUS")
	for _, n := range t.inGroup(l, group) {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", n.kind.name, n.name, l.source(n), l.status(n).text)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(env.out(), "\n"+t.about())
	return nil
}

// infoSection is a card of the overview.
type infoSection struct {
	title string
	lines [][2]string
}

// softwareInfo is the software that runs.
func softwareInfo(env Env) infoSection {
	soft := infoSection{title: "Software"}
	if env.Commit != "" {
		soft.lines = append(soft.lines, [2]string{"GoDeep", env.Commit})
	}
	for _, s := range aboutLines(env) {
		k, v, _ := strings.Cut(s, "\t")
		soft.lines = append(soft.lines, [2]string{k, v})
	}
	if env.BootSlot != "" {
		soft.lines = append(soft.lines, [2]string{"Boot slot", env.BootSlot})
	}
	return soft
}

// hardwareInfo is the hardware in sum. t is nil while the tree is read.
func (t *hwTree) hardwareInfo(l *hwLive) infoSection {
	if t == nil {
		return infoSection{title: "Hardware", lines: [][2]string{{"Device tree", "reading…"}}}
	}
	var devices, driven, off, silent, fast, slow int
	var failed []string
	for _, n := range t.nodes {
		if n.row == nil {
			continue
		}
		devices++
		switch n.kind.name {
		case kindFire.name:
			fast++
		case kindIce.name:
			slow++
		}
		if n.off {
			off++
			continue
		}
		if l.source(n) != noDriver {
			driven++
		}
		switch st := l.status(n); st.level {
		case ioNone:
			silent++
		case ioBad:
			failed = append(failed, n.name)
		}
	}
	title, last := "Hardware", "Failed"
	if !t.live {
		title, last = "Hardware: the Mac (not this machine)", "Failed when last recorded"
	}
	none := fmt.Sprintf("%d devices", silent)
	if l.saved == nil {
		none = "reading the saved records…"
	}
	hard := infoSection{title: title, lines: [][2]string{
		{"Model", t.model},
		{"Processor cores", fmt.Sprintf("%d: %d Firestorm (performance), %d Icestorm (efficiency)", fast+slow, fast, slow)},
		{"Device tree", fmt.Sprintf("%d nodes, %d of them devices", len(t.nodes), devices)},
		{"In use on this model", fmt.Sprintf("%d devices, %d with a driver", devices-off, driven)},
		{"No IO status", none},
	}}
	if len(failed) > 0 {
		hard.lines = append(hard.lines, [2]string{last, strings.Join(failed, ", ")})
	}
	return hard
}
