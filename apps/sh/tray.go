package sh

import (
	"context"
	"fmt"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"time"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/vfs"
	"godeep/kernel/wm"
	"godeep/net/bluetooth"
)

// Names runtime/metrics already publishes. A sample whose kind is bad is
// left out of the tray; Wi-Fi, Bluetooth, and battery are not in this set.
const (
	metricGoroutines = "/sched/goroutines:goroutines"
	metricHeap       = "/memory/classes/heap/objects:bytes"
	metricTotal      = "/memory/classes/total:bytes"
	metricGC         = "/gc/cycles/total:gc-cycles"
	metricLatency    = "/sched/latencies:seconds"
	metricUserCPU    = "/cpu/classes/user:cpu-seconds"
)

// trayState is the latest tray sample. The tick goroutine writes it; the
// compositor reads it while drawing the bar.
type trayState struct {
	mu         sync.Mutex
	st         wm.BarStatus
	facts      trayFacts // st was made from them
	prev       []time.Duration
	prevAt     time.Time
	unread     int              // notifications not seen yet (deskhouse.go)
	icons      bool             // the bar's font has Nerd Font icons: labels are icons (iconLabels)
	btStoreVol vfs.Volume       // last GODEEPDATA volume handed to bluetooth.Host.UseStore
	custom     *wm.TrayRegistry // third-party status pills registered via tray.icon IPC
}

func (s *trayState) registry() *wm.TrayRegistry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.custom == nil {
		s.custom = wm.NewTrayRegistry()
	}
	return s.custom
}

func (s *trayState) applyCustom() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.custom != nil {
		s.custom.Apply(&s.st)
	}
}

// ensureBTStore binds saved Bluetooth bonds from GODEEPDATA as soon as both the
// controller and the real GODEEPDATA partition are ready, so previously paired
// devices (like the mouse) auto-connect without running `bt` by hand.
func (s *trayState) ensureBTStore(ctx context.Context, env Env) {
	if env.Dev == nil || env.FS == nil {
		return
	}
	var host *bluetooth.Host
	for _, d := range env.Dev.List() {
		if h, ok := d.Service.(*bluetooth.Host); ok {
			host = h
			break
		}
	}
	if host == nil {
		return
	}
	vol, err := godeepData(ctx, env)
	if err != nil {
		return
	}
	// Avoid pinning to the temporary memfs fallback while NVMe is still booting.
	if vol.Type() == "memfs" {
		if pending, _ := StorageBootState(env.Dev); pending {
			return
		}
	}
	if host.HasStore() && s.btStoreVol == vol {
		return
	}
	if err := host.UseStore(ctx, settingsBonds{vol: vol}); err == nil {
		s.btStoreVol = vol
	}
}

func (s *trayState) get() wm.BarStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

func (s *trayState) now() trayFacts {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.facts
}

func (s *trayState) sample(env Env) {
	f := readFacts(env, &s.prev, &s.prevAt)
	st := formatTray(f)
	snap := session.snap()
	snap.Outputs = audioOutputs(env)
	addSessionPills(&st, snap, deskNow(env))
	if s.icons {
		iconLabels(&st, f)
	}
	s.mu.Lock()
	if s.unread > 0 {
		st.Pills = withNotes(st.Pills, s.unread)
	}
	if s.custom != nil {
		s.custom.Apply(&st)
	}
	s.st, s.facts = st, f
	s.mu.Unlock()
}

type wifiSnapper interface{ Snapshot() brcmfmac.WiFiSnap }
type btSnapper interface{ Snapshot() bluetooth.HostSnap }
type powerSnapper interface {
	PowerStatus() (percent int, charging, lidClosed, ok bool)
}

type trayFacts struct {
	CPUPercent   float64
	CPUOK        bool
	Goroutines   uint64
	GoroutinesOK bool
	Heap, Total  uint64
	HeapOK       bool
	TotalOK      bool
	GOMAXPROCS   int
	GCCycles     uint64
	GCCyclesOK   bool
	UserSeconds  float64
	UserOK       bool
	LatP50       float64
	LatP99       float64
	LatOK        bool
	Cores        []int

	WiFi      *wifiFacts
	Net       *netFacts
	Tailscale *tsFacts
	BT        *btFacts
	Bat       *batFacts

	Commit   string
	BootSlot string
}

type wifiFacts struct {
	Booted, LinkUp, Associated bool
	SSID, State                string
	Snap                       brcmfmac.WiFiSnap
}

type btConnFact struct {
	Name    string
	Battery int
}

type btFacts struct {
	State string
	Conns []btConnFact
	Bonds []string
	Off   bool
	Devs  []bluetooth.DeviceSnap
}

type batFacts struct {
	Percent   int
	Charging  bool
	LidClosed bool
	External  bool // a charger is connected, charging or not
	OK        bool
}

func readFacts(env Env, prev *[]time.Duration, prevAt *time.Time) trayFacts {
	var f trayFacts
	f.Commit, f.BootSlot = env.Commit, env.BootSlot
	f.GOMAXPROCS = runtime.GOMAXPROCS(0)
	applySamples(readMetricSamples(), &f)
	if env.Net != nil {
		ln := readLocalNetwork(context.Background(), env, false)
		f.Net = &netFacts{
			Name:     ln.Name,
			Up:       ln.Up,
			Addr:     ln.Addr,
			IP:       ln.IP,
			Router:   ln.Router,
			DNS:      ln.DNS,
			Source:   ln.Source,
			CanRenew: ln.CanRenew,
		}
	}
	if env.Tailscale != nil {
		ts := env.Tailscale.Snapshot()
		tf := &tsFacts{
			Running:   ts.Running,
			Starting:  ts.Starting,
			AuthURL:   ts.AuthURL,
			LastError: ts.LastError,
			Tailnet:   ts.Status.TailnetName,
			SelfName:  ts.Status.Self.HostName,
			SelfDNS:   ts.Status.Self.DNSName,
			Peers:     ts.Status.Peers,
		}
		if len(ts.Status.Self.IPs) > 0 {
			tf.SelfIP = ts.Status.Self.IPs[0].String()
		}
		f.Tailscale = tf
	}
	if env.Dev == nil {
		return f
	}
	if load := cpuLoad(env); load != nil && prev != nil && prevAt != nil {
		cur := append([]time.Duration(nil), load.CPUIdle()...)
		now := time.Now()
		if len(*prev) > 0 {
			if avg, cores, ok := coreBusy(*prev, cur, now.Sub(*prevAt)); ok {
				f.CPUPercent = avg
				f.CPUOK = true
				f.Cores = cores
			}
		}
		*prev = cur
		*prevAt = now
	}
	for _, s := range env.Dev.List() {
		if s.Service == nil {
			continue
		}
		if f.WiFi == nil {
			if w, ok := s.Service.(wifiSnapper); ok {
				snap := w.Snapshot()
				f.WiFi = &wifiFacts{
					Booted: snap.Booted, LinkUp: snap.LinkUp, Associated: snap.Associated,
					SSID: snap.SSID, State: snap.State, Snap: snap,
				}
			}
		}
		if f.BT == nil {
			if b, ok := s.Service.(btSnapper); ok {
				snap := b.Snapshot()
				bf := &btFacts{State: snap.State, Off: snap.Off, Devs: snap.Devs, Bonds: append([]string(nil), snap.Bonds...)}
				for _, c := range snap.Conns {
					bf.Conns = append(bf.Conns, btConnFact{Name: c.Name, Battery: c.Battery})
				}
				f.BT = bf
			}
		}
		if f.Bat == nil {
			if p, ok := s.Service.(powerSnapper); ok {
				pct, ch, lid, ok := p.PowerStatus()
				if ok {
					f.Bat = &batFacts{Percent: pct, Charging: ch, LidClosed: lid, External: onCharger(s.Service, ch), OK: true}
				}
			}
		}
	}
	return f
}

func readMetricSamples() []metrics.Sample {
	names := []string{metricGoroutines, metricHeap, metricTotal, metricGC, metricLatency, metricUserCPU}
	s := make([]metrics.Sample, len(names))
	for i, n := range names {
		s[i].Name = n
	}
	metrics.Read(s)
	return s
}

// applySamples copies the samples whose kind is real. A bad kind is skipped.
func applySamples(samples []metrics.Sample, f *trayFacts) {
	for _, s := range samples {
		switch s.Name {
		case metricGoroutines:
			if v, ok := takeUint(s); ok {
				f.Goroutines, f.GoroutinesOK = v, true
			}
		case metricHeap:
			if v, ok := takeUint(s); ok {
				f.Heap, f.HeapOK = v, true
			}
		case metricTotal:
			if v, ok := takeUint(s); ok {
				f.Total, f.TotalOK = v, true
			}
		case metricGC:
			if v, ok := takeUint(s); ok {
				f.GCCycles, f.GCCyclesOK = v, true
			}
		case metricUserCPU:
			switch s.Value.Kind() {
			case metrics.KindFloat64:
				f.UserSeconds, f.UserOK = s.Value.Float64(), true
			case metrics.KindUint64:
				f.UserSeconds, f.UserOK = float64(s.Value.Uint64()), true
			}
		case metricLatency:
			if s.Value.Kind() != metrics.KindFloat64Histogram {
				continue
			}
			h := s.Value.Float64Histogram()
			if h == nil {
				continue
			}
			n, p50, p99, _ := histStats(h)
			if n > 0 {
				f.LatP50, f.LatP99, f.LatOK = p50, p99, true
			}
		}
	}
}

func takeUint(s metrics.Sample) (uint64, bool) {
	if s.Value.Kind() != metrics.KindUint64 {
		return 0, false
	}
	return s.Value.Uint64(), true
}

func histStats(h *metrics.Float64Histogram) (n uint64, p50, p99, maxv float64) {
	for _, c := range h.Counts {
		n += c
	}
	if n == 0 {
		return 0, 0, 0, 0
	}
	var acc uint64
	for i, c := range h.Counts {
		if c == 0 {
			continue
		}
		hi := h.Buckets[i+1]
		if hi > 1e9 {
			hi = h.Buckets[i]
		}
		acc += c
		if p50 == 0 && acc*2 >= n {
			p50 = hi
		}
		if p99 == 0 && acc*100 >= n*99 {
			p99 = hi
		}
		maxv = hi
	}
	return n, p50, p99, maxv
}

// coreBusy is the average busy percent, and each core's percent, over el.
// busy = 1 - idle/elapsed, clamped to 0..1.
func coreBusy(prev, cur []time.Duration, el time.Duration) (avg float64, cores []int, ok bool) {
	if el <= 0 || len(prev) == 0 || len(prev) != len(cur) {
		return 0, nil, false
	}
	cores = make([]int, len(prev))
	var sum float64
	for i := range prev {
		b := 1 - float64(cur[i]-prev[i])/float64(el)
		if b < 0 {
			b = 0
		}
		if b > 1 {
			b = 1
		}
		sum += b
		cores[i] = int(b*100 + 0.5)
	}
	return 100 * sum / float64(len(prev)), cores, true
}

// formatTray turns a sample into the pills and the overlay lines. An absent
// device, or a metric that did not read, leaves that pill out.
// Order follows the macOS menu bar (left to right toward Search and Clock):
// CPU (lowest priority, dropped first if tight), commit, Bluetooth, (Volume
// inserted by addSessionPills), Wi-Fi, Battery.
func formatTray(f trayFacts) wm.BarStatus {
	st := wm.BarStatus{Detail: map[string][]string{}}
	if label := cpuLabel(f); label != "" {
		st.Pills = append(st.Pills, wm.Pill{ID: wm.PillCPU, Label: label})
		st.Detail[wm.PillCPU] = cpuLines(f)
	}
	if c := strings.TrimSpace(f.Commit); c != "" {
		label := c
		if f.BootSlot != "" {
			label = f.BootSlot + ":" + c
		}
		st.Pills = append(st.Pills, wm.Pill{ID: "commit", Label: label})
		lines := []string{"commit\t" + c}
		if f.BootSlot != "" {
			lines = append(lines, "slot\tslot-"+f.BootSlot)
		}
		st.Detail["commit"] = lines
	}
	if f.BT != nil {
		st.Pills = append(st.Pills, wm.Pill{ID: wm.PillBluetooth, Label: btLabel(*f.BT)})
		st.Detail[wm.PillBluetooth], _ = btMenu(*f.BT)
	}
	if f.Tailscale != nil {
		st.Pills = append(st.Pills, wm.Pill{ID: wm.PillTailscale, Label: tsLabel(*f.Tailscale), Alert: tsAlert(*f.Tailscale)})
		st.Detail[wm.PillTailscale], _ = tsMenu(*f.Tailscale)
	}
	if f.WiFi != nil {
		label, alert := wifiLabel(*f.WiFi)
		st.Pills = append(st.Pills, wm.Pill{ID: wm.PillWiFi, Label: label, Alert: alert})
		st.Detail[wm.PillWiFi], _ = wifiMenu(f.WiFi.Snap, wifiState{})
	} else if f.Net != nil {
		st.Pills = append(st.Pills, wm.Pill{ID: wm.PillNetwork, Label: netPillLabel(*f.Net), Alert: !f.Net.Up})
		st.Detail[wm.PillNetwork], _ = netMenu(*f.Net)
	}
	if f.Bat != nil && f.Bat.OK {
		label, alert := batLabel(*f.Bat)
		st.Pills = append(st.Pills, wm.Pill{ID: wm.PillBattery, Label: label, Alert: alert})
		st.Detail[wm.PillBattery] = batLines(*f.Bat)
	}
	return st
}

// insertPillBefore inserts p before the first pill whose ID is in before, or
// appends p when none of before are present.
func insertPillBefore(pills *[]wm.Pill, p wm.Pill, before ...string) {
	for i, existing := range *pills {
		for _, id := range before {
			if existing.ID == id {
				*pills = append(*pills, wm.Pill{})
				copy((*pills)[i+1:], (*pills)[i:])
				(*pills)[i] = p
				return
			}
		}
	}
	*pills = append(*pills, p)
}

// addSessionPills adds the menus every desktop has: volume, now playing,
// quiet, and the clock. snap comes from the player. now is the wall clock.
// Volume sits between Bluetooth and Wi-Fi (macOS order); media and quiet sit
// to the left of the system icons when active.
func addSessionPills(st *wm.BarStatus, snap playSnap, now time.Time) {
	if st.Detail == nil {
		st.Detail = map[string][]string{}
	}
	st.Detail[wm.PillClock] = clockLines(now, snap)
	st.Detail[wm.PillVolume] = volumeLines(snap)
	insertPillBefore(&st.Pills, wm.Pill{ID: wm.PillVolume, Label: volumeLabel(snap)}, wm.PillTailscale, wm.PillWiFi, wm.PillNetwork, wm.PillBattery)
	if snap.HasTrack {
		st.Detail[wm.PillMedia] = mediaLines(snap)
		insertPillBefore(&st.Pills, wm.Pill{ID: wm.PillMedia, Label: mediaLabel(snap)}, wm.PillBluetooth, wm.PillTailscale, wm.PillWiFi, wm.PillNetwork, wm.PillBattery)
	}
	if snap.Quiet {
		st.Detail[wm.PillQuiet] = quietLines(snap)
		insertPillBefore(&st.Pills, wm.Pill{ID: wm.PillQuiet, Label: "Quiet"}, wm.PillBluetooth, wm.PillTailscale, wm.PillWiFi, wm.PillNetwork, wm.PillBattery)
	}
}

func volumeLabel(s playSnap) string {
	if s.Muted || s.Volume == 0 {
		return "Muted"
	}
	return fmt.Sprintf("Vol %d%%", s.Volume)
}

func mediaLabel(s playSnap) string {
	title := s.Title
	if title == "" {
		title = "Player"
	}
	title = clipLabel(title)
	if s.Playing {
		return "▶ " + title
	}
	if s.Pause {
		return "❚❚ " + title
	}
	return "■ " + title
}

func volumeLines(s playSnap) []string {
	state := fmt.Sprintf("Volume\t%d%%", s.Volume)
	if s.Muted {
		state = fmt.Sprintf("Volume\tmuted (%d%%)", s.Volume)
	}
	mute := "Mute"
	if s.Muted {
		mute = "Unmute"
	}
	lines := []string{state, "Louder", "Quieter", mute, "Open Player"}
	outs := s.Outputs
	if len(outs) == 0 {
		outs = []string{"Speakers"}
	}
	sel := s.Output
	if sel == "" {
		sel = outs[0]
	}
	for _, name := range outs {
		mark := ""
		if name == sel {
			mark = "▸ "
		}
		lines = append(lines, "Output\t"+mark+name)
	}
	return lines
}

// audioOutputs is Speakers plus every USB headset the host controllers
// published. The shell reads them from the device manager; it does not
// keep its own list.
func audioOutputs(env Env) []string {
	out := []string{"Speakers"}
	if env.Dev == nil {
		return out
	}
	type headsets interface{ Headsets() []string }
	for _, st := range env.Dev.List() {
		h, ok := st.Service.(headsets)
		if !ok {
			continue
		}
		out = append(out, h.Headsets()...)
	}
	return out
}

func mediaLines(s playSnap) []string {
	title := s.Title
	if title == "" {
		title = "nothing"
	}
	state := "stopped"
	switch {
	case s.Playing:
		state = "playing"
	case s.Pause:
		state = "paused"
	}
	play := "Play"
	if s.Playing {
		play = "Pause"
	}
	lines := []string{title + "\t" + state, play, "Previous", "Next", "Stop", "Open Player"}
	if s.Note != "" {
		lines = append(lines, s.Note)
	}
	if s.Count > 1 {
		lines = append(lines, fmt.Sprintf("track\t%d/%d", s.Index+1, s.Count))
	}
	return lines
}

func quietLines(s playSnap) []string {
	q := "off"
	if s.Quiet {
		q = "on"
	}
	return []string{"Quiet\t" + q, "Notifications stay in this menu until a notification daemon exists.", "Turn quiet off"}
}

// clockLines is the clock menu: the date, a Monday-first month, and quiet.
func clockLines(now time.Time, s playSnap) []string {
	lines := monthCalendar(now, deskSunday())
	q := "off"
	if s.Quiet {
		q = "on"
	}
	lines = append(lines, "", "Quiet\t"+q, "Toggle quiet")
	return lines
}

// monthCalendar is one month, today in brackets.
func monthCalendar(t time.Time, sundayFirst bool) []string {
	year, month, today := t.Date()
	first := time.Date(year, month, 1, 0, 0, 0, 0, t.Location())
	lead := (int(first.Weekday()) + 6) % 7 // Monday is 0
	dim := time.Date(year, month+1, 0, 0, 0, 0, 0, t.Location()).Day()
	lines := []string{t.Format("Monday 2 January 2006"), "Mo  Tu  We  Th  Fr  Sa  Su"}
	if sundayFirst {
		lead = int(first.Weekday())
		lines[1] = "Su  Mo  Tu  We  Th  Fr  Sa"
	}
	row := make([]string, 0, 7)
	for range lead {
		row = append(row, "    ")
	}
	for d := 1; d <= dim; d++ {
		if d == today {
			row = append(row, fmt.Sprintf("[%2d]", d))
		} else {
			row = append(row, fmt.Sprintf(" %2d ", d))
		}
		if len(row) == 7 {
			lines = append(lines, strings.Join(row, ""))
			row = row[:0]
		}
	}
	if len(row) > 0 {
		lines = append(lines, strings.Join(row, ""))
	}
	return lines
}

// trayAction is the click on a menu line. "" means the line is a label.
func trayAction(id, line string) string {
	switch line {
	case "Sleep":
		return "sleep"
	case "Battery Settings…":
		return "settings:battery"
	case "Louder":
		return "vol-up"
	case "Quieter":
		return "vol-down"
	case "Mute", "Unmute":
		return "mute"
	case "Open Player":
		return "player-open"
	case "Play", "Pause":
		return "media-toggle"
	case "Previous":
		return "media-prev"
	case "Next":
		return "media-next"
	case "Stop":
		return "media-stop"
	case "Toggle quiet", "Turn quiet off":
		return "quiet"
	}
	if name, ok := strings.CutPrefix(line, "Output\t"); ok {
		name = strings.TrimPrefix(name, "▸ ")
		name = strings.TrimSpace(name)
		if name == "" {
			return ""
		}
		return "output:" + name
	}
	switch line {
	case "Keyboard light up":
		return "kbd-up"
	case "Keyboard light down":
		return "kbd-down"
	}
	return ""
}

// Nerd Font Material Design icons the tray uses, as Omarchy's bar does.
const (
	icCPU        = "\U000F0EE0" // cpu-64-bit
	icMemory     = "\U000F035B" // memory
	icWiFi       = "\U000F0928" // wifi-strength-4
	icWiFiWeak   = "\U000F091F" // wifi-strength-1: link up, not associated
	icWiFiOff    = "\U000F05AA" // wifi-off
	icNet        = "\U000F0200" // ethernet
	icNetOff     = "\U000F0201" // ethernet-off
	icTailscale  = "\U000F0582" // vpn
	icBT         = "\U000F00AF" // bluetooth
	icBTConn     = "\U000F00B1" // bluetooth-connect
	icBTOff      = "\U000F00B2" // bluetooth-off
	icBatCharge  = "\U000F0084" // battery-charging
	icBatFull    = "\U000F0079" // battery
	icBatTenths0 = 0xF007A      // battery-10 … battery-90 are F007A … F0082
	icVolHigh    = "\U000F057E" // volume-high
	icVolMute    = "\U000F075F" // volume-mute
	icPlay       = "\U000F040A" // play
	icPause      = "\U000F03E4" // pause
	icQuiet      = "\U000F0F6E" // moon-waning-crescent
)

// batIcon is the battery icon for percent: one per 10%, full from 95%.
func batIcon(percent int, charging bool) string {
	switch {
	case charging:
		return icBatCharge
	case percent >= 95:
		return icBatFull
	}
	tenth := max(1, min(9, (percent+5)/10))
	return string(rune(icBatTenths0 + tenth - 1))
}

// iconLabels turns st's word labels into icons with the number beside
// them (Wi-Fi keeps its SSID in the click-through detail, not the bar).
func iconLabels(st *wm.BarStatus, f trayFacts) {
	for i := range st.Pills {
		p := &st.Pills[i]
		switch p.ID {
		case wm.PillCPU:
			if f.CPUOK {
				p.Label = fmt.Sprintf("%s %.0f%%", icCPU, f.CPUPercent)
			} else {
				p.Label = fmt.Sprintf("%s %dg", icCPU, f.Goroutines)
			}
		case wm.PillMemory:
			p.Label = icMemory + " " + fmtBytes(f.Heap)
		case wm.PillWiFi:
			w := *f.WiFi
			switch {
			case w.Associated:
				p.Label = icWiFi
			case w.Booted && w.LinkUp:
				p.Label = icWiFiWeak
			default:
				p.Label = icWiFiOff
			}
		case wm.PillNetwork:
			if f.Net != nil && f.Net.Up {
				p.Label = icNet
			} else {
				p.Label = icNetOff
			}
		case wm.PillTailscale:
			if f.Tailscale == nil {
				p.Label = icTailscale + " off"
				break
			}
			switch {
			case f.Tailscale.Running:
				p.Label = icTailscale
			case f.Tailscale.AuthURL != "":
				p.Label = icTailscale + "!"
			case f.Tailscale.Starting:
				p.Label = icTailscale + "…"
			default:
				p.Label = icTailscale + " off"
			}
		case wm.PillBluetooth:
			switch b := *f.BT; {
			case b.Off:
				p.Label = icBTOff
			case len(b.Conns) > 0:
				p.Label = icBTConn
			case b.State == "ready":
				p.Label = icBT
			default:
				p.Label = icBTOff
			}
		case wm.PillBattery:
			p.Label = fmt.Sprintf("%d%% %s", f.Bat.Percent, batIcon(f.Bat.Percent, f.Bat.Charging))
		case wm.PillVolume:
			if p.Label == "Muted" {
				p.Label = icVolMute
			} else {
				p.Label = icVolHigh
			}
		case wm.PillMedia:
			if strings.HasPrefix(p.Label, "▶ ") {
				p.Label = icPlay + strings.TrimPrefix(p.Label, "▶")
			} else if strings.HasPrefix(p.Label, "❚❚ ") {
				p.Label = icPause + " " + strings.TrimPrefix(p.Label, "❚❚ ")
			}
		case wm.PillQuiet:
			p.Label = icQuiet
		}
	}
}

func cpuLabel(f trayFacts) string {
	if f.CPUOK {
		return fmt.Sprintf("CPU %.0f%%", f.CPUPercent)
	}
	if f.GoroutinesOK {
		return fmt.Sprintf("CPU %dg", f.Goroutines)
	}
	return ""
}

func cpuLines(f trayFacts) []string {
	lines := []string{fmt.Sprintf("GOMAXPROCS\t%d", f.GOMAXPROCS)}
	if f.GoroutinesOK {
		lines = append(lines, fmt.Sprintf("goroutines\t%d", f.Goroutines))
	}
	if f.LatOK {
		lines = append(lines, "latency p50\t"+fmtSecs(f.LatP50), "latency p99\t"+fmtSecs(f.LatP99))
	}
	if f.GCCyclesOK {
		lines = append(lines, fmt.Sprintf("GC cycles\t%d", f.GCCycles))
	}
	if f.UserOK {
		lines = append(lines, "user cpu\t"+fmtSecs(f.UserSeconds))
	}
	for i, p := range f.Cores {
		lines = append(lines, fmt.Sprintf("cpu%d\t%d%%", i, p))
	}
	return lines
}

func wifiLabel(w wifiFacts) (string, bool) {
	if !w.Booted || w.Snap.Off {
		return "Wi-Fi off", false
	}
	if w.Associated {
		if w.SSID != "" {
			return clipLabel(w.SSID), false
		}
		return "Wi-Fi", false
	}
	if w.LinkUp {
		return "Wi-Fi up", false
	}
	return "Wi-Fi down", true
}

func btLabel(b btFacts) string {
	if b.Off {
		return "BT off"
	}
	if len(b.Conns) > 0 {
		return "BT"
	}
	low := strings.ToLower(b.State)
	if b.State == "" || strings.Contains(low, "off") || strings.HasPrefix(b.State, "failed") {
		return "BT off"
	}
	if b.State != "ready" {
		return "BT ..."
	}
	return "BT"
}

func batLabel(b batFacts) (string, bool) {
	s := fmt.Sprintf("Bat %d%%", b.Percent)
	if b.Charging {
		s += "+"
	}
	return s, b.Percent < 15
}

func batLines(b batFacts) []string {
	ch := "on battery"
	if b.Charging {
		ch = "charging"
	} else if b.External {
		ch = "connected, not charging"
	}
	lid := "open"
	if b.LidClosed {
		lid = "closed"
	}
	return []string{
		fmt.Sprintf("charge\t%d%%", b.Percent),
		"charger\t" + ch,
		"lid\t" + lid,
		"Keyboard light up",
		"Keyboard light down",
		"Sleep",
		"Battery Settings…",
	}
}

func fmtSecs(f float64) string {
	if f < 0 {
		f = 0
	}
	if f >= 10 {
		return fmt.Sprintf("%.1fs", f)
	}
	return time.Duration(f * float64(time.Second)).Round(time.Microsecond).String()
}

func clipLabel(s string) string {
	const n = 18
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-3]) + "..."
}

func pillTitle(id string) string {
	switch id {
	case "commit":
		return "Build"
	case wm.PillCPU:
		return "CPU"
	case wm.PillMemory:
		return "Memory"
	case wm.PillWiFi:
		return "Wi-Fi"
	case wm.PillNetwork:
		return "Local Network"
	case wm.PillTailscale:
		return "Tailscale"
	case wm.PillBluetooth:
		return "Bluetooth"
	case wm.PillBattery:
		return "Battery"
	case wm.PillVolume:
		return "Volume"
	case wm.PillMedia:
		return "Player"
	case wm.PillQuiet:
		return "Quiet"
	case wm.PillClock:
		return "Clock"
	case pillNotes:
		return "Notifications"
	default:
		if name, ok := strings.CutPrefix(id, wm.CustomPillPrefix); ok {
			return name
		}
		return id
	}
}
