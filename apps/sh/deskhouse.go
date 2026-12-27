package sh

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/smc"
	"godeep/kernel/dev"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/vfs"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

// The housekeeper is the desktop's goroutine for what goes on beside the
// windows: it shows new notifications, applies desktop.prefs when godeep.db
// changes, follows the clock (night color), the battery and the second
// monitor. It owns all its state.

// secondMonitor is a port that can give the desktop another display
// (drivers/apple/dcp.HDMI). Monitor is nil while nothing usable is plugged
// in, and another value after each change. Until Extend(true) the port
// shows what the built-in panel shows.
type secondMonitor interface {
	Monitor() gpu.Display
	Extend(on bool)
}

// monitorShowing is a second monitor that says what it shows now: "extended",
// "mirrored" or "" (not known yet).
type monitorShowing interface{ Showing() string }

func showingOn(m secondMonitor) string {
	if s, ok := m.(monitorShowing); ok {
		return s.Showing()
	}
	return ""
}

// showingWords says in words what a monitor shows, and whether that is the
// choice; "" if it isn't known.
func showingWords(shows, chosen string) string {
	var now string
	switch shows {
	case "extended":
		now = "Shows the extended desktop"
	case "mirrored":
		now = "Shows the same picture as this screen"
	default:
		return ""
	}
	if (shows == "mirrored") != (chosen == "mirror") {
		now += ", not yet what is chosen below"
	}
	return now
}

func findMonitor(env Env) (secondMonitor, string) {
	if env.Dev == nil {
		return nil, ""
	}
	for _, s := range env.Dev.List() {
		if m, ok := s.Service.(secondMonitor); ok && s.State == dev.Ready {
			return m, s.Name
		}
	}
	return nil, ""
}

const toastTime = 5 * time.Second

type toastClick struct {
	id   int64
	open bool
}

// noteCenter is what the clock's menu shows of the notifications.
type noteCenter struct {
	list   []settings.Notification
	unread int
}

type housekeeper struct {
	dk     *desktop
	tray   *trayState
	clicks chan toastClick
	poke   chan struct{}
	center atomic.Pointer[noteCenter]
	flash  atomic.Pointer[shownNote] // a banner that isn't kept

	// Below: the goroutine's own.
	vol     vfs.Volume // where godeep.db is
	tok     settings.ChangeToken
	started bool  // vol's database has been read
	last    int64 // the newest notification seen
	up      []shownNote
	night   nightPref
	disp    displaysPref
	warmth  int
	warm    atomic.Bool // warmth isn't 0
	zoom    int
	saved   soundPref
	low     int // the battery warning given: 20, 10, or 0
	monitor gpu.Display
	turned  int // how monitor is rotated
	power   powerState
	talk    narratorPref
	tune        *input.Tuning
	focus       *wm.Window
	voice       *narrator
	tsRefreshAt time.Time
}

type shownNote struct {
	settings.Notification
	until time.Time
}

// startHouse starts the desktop's goroutines beside the windows.
func (dk *desktop) startHouse(ctx context.Context) {
	dk.parent.Go(func(context.Context) { dk.house.run(ctx) })
	dk.parent.Go(func(context.Context) { dk.house.voice.run(ctx) })
	dk.parent.Go(func(context.Context) { dk.indexer(ctx) })
	dk.parent.Go(func(context.Context) { dk.wifi.run(ctx) })
	dk.parent.Go(func(context.Context) { dk.levels.run(ctx) })
}

func newHousekeeper(dk *desktop, tray *trayState) *housekeeper {
	h := &housekeeper{dk: dk, tray: tray, clicks: make(chan toastClick, 8), poke: make(chan struct{}, 1),
		night: defNight, disp: defDisplays, zoom: 100, power: powerState{pref: defEnergy}, talk: defNarrator}
	h.center.Store(&noteCenter{})
	dk.input.set(0) // the desktop starting counts as being there
	h.voice = newNarrator(dk)
	return h
}

// banner shows a notice that isn't a notification: nothing is stored.
func (h *housekeeper) banner(app, title string) {
	h.flash.Store(&shownNote{settings.Notification{App: app, Title: title}, time.Now().Add(toastTime / 2)})
	h.now()
}

// now looks at the database at once, instead of within a second.
func (h *housekeeper) now() {
	select {
	case h.poke <- struct{}{}:
	default:
	}
}

func (h *housekeeper) run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	defer func() {
		if m, _ := findMonitor(h.dk.env); m != nil {
			m.Extend(false)
		}
		h.wakeUp(context.WithoutCancel(ctx))
	}()
	var smcSrc smcEventSource
	var smcEvents <-chan smc.Event
	smcCancel := func() {}
	defer func() { smcCancel() }()
	for {
		if cur, ok := find[smcEventSource](h.dk.env); ok && cur != smcSrc {
			smcCancel()
			sctx, cancel := context.WithCancel(ctx)
			smcCancel = cancel
			smcSrc, smcEvents = cur, cur.SubscribeEvents(sctx)
		}
		h.look(ctx)
		select {
		case <-t.C:
		case <-h.poke:
		case ev, ok := <-smcEvents:
			if !ok {
				smcCancel()
				smcCancel = func() {}
				smcSrc, smcEvents = nil, nil
				continue
			}
			if !handleSMCEvent(time.Now(), ev, &h.power, &h.dk.input) {
				continue
			}
		case c := <-h.clicks:
			h.clicked(ctx, c)
		case <-ctx.Done():
			smcCancel()
			return
		}
	}
}

// look does one round.
func (h *housekeeper) look(ctx context.Context) {
	env := h.dk.env
	now := time.Now()
	if vol, err := godeepData(ctx, env); err == nil {
		if vol != h.vol { // at boot: the disk took the place of the one in RAM
			h.vol, h.started = vol, false
		}
		st := settings.Open(vol)
		h.keepSound(ctx, st)
		if tok := st.ChangeToken(); !h.started || tok != h.tok {
			h.tok = tok
			h.read(ctx, st, now)
			h.started = true
		}
	}
	if n := h.flash.Swap(nil); n != nil {
		h.drop(ctx, func(o shownNote) bool { return o.ID == 0 })
		h.up = append([]shownNote{*n}, h.up...)
		h.showToasts(ctx)
	}
	if h.tune != nil { // again each time: a keyboard may be new
		tuneInput(env, h.tune)
	}
	h.battery(ctx)
	h.energy(ctx)
	h.expire(ctx, now)
	if w := h.night.warmthAt(deskNow(env)); w != h.warmth {
		if h.dk.m.SetWarmth(ctx, w) == nil {
			h.warmth = w
			h.warm.Store(w > 0)
		}
	}
	h.followMonitor(ctx)
	h.narrateFocus(ctx)
	if env.Tailscale != nil && env.Tailscale.Running() && now.Sub(h.tsRefreshAt) >= 15*time.Second {
		h.tsRefreshAt = now
		h.dk.parent.Go(func(pctx context.Context) {
			rctx, cancel := context.WithTimeout(pctx, 3*time.Second)
			defer cancel()
			_, _ = env.Tailscale.Status(rctx)
		})
	}
}

// read takes what changed in the database.
func (h *housekeeper) read(ctx context.Context, st *settings.Store, now time.Time) {
	env := h.dk.env
	h.night = deskPref(ctx, st, "night", defNight)
	disp := deskPref(ctx, st, "displays", defDisplays)
	if disp.check() != nil {
		disp = defDisplays
	}
	if disp != h.disp {
		_ = h.dk.m.SetSide(ctx, wm.Side(disp.Side))
	}
	h.disp = disp
	h.dk.disp.Store(&disp)
	if h.dk.panel != nil {
		h.dk.restyle(ctx, h.dk.panel, h.dk.panel.Size())
	}
	h.power.pref = deskPref(ctx, st, "energy", defEnergy)
	tuneMic(env, deskPref(ctx, st, "mic", defMic))
	readClock(ctx, st)
	keys, ptr := inputPrefs(ctx, st)
	h.tune = tuning(keys, ptr)
	h.dk.layouts.Store(int32(len(keys.Layouts)))
	h.dk.m.SetPointer(ptr.tuning())
	if z := deskPref(ctx, st, "zoom", defZoom).Percent; z != h.zoom && h.dk.m.SetZoom(ctx, z) == nil {
		h.zoom = z
	}
	if n := deskPref(ctx, st, "narrator", defNarrator); n != h.talk {
		was := h.talk.On
		h.talk = n
		h.voice.set(n)
		if n.On != was {
			h.focus = nil
			h.voice.announce(n.On)
		}
	}
	all, err := st.Notifications(ctx, 200)
	if err != nil {
		return
	}
	c := &noteCenter{list: all}
	for _, n := range all {
		if !n.Read {
			c.unread++
		}
	}
	h.center.Store(c)
	if h.tray.setUnread(c.unread) {
		_ = h.dk.m.RedrawBar(ctx)
	}
	last := h.last
	if len(all) > 0 {
		h.last = max(h.last, all[0].ID)
	}
	if !h.started || session.snap().Quiet {
		return // what was there before the desktop isn't news
	}
	fresh := false
	for i := len(all) - 1; i >= 0; i-- {
		if n := all[i]; n.ID > last && !n.Read {
			h.up = append([]shownNote{{n, now.Add(toastTime)}}, h.up...)
			h.voice.say(strings.TrimSpace(n.App + ". " + n.Title + ". " + n.Body))
			fresh = true
		}
	}
	if fresh {
		h.up = h.up[:min(len(h.up), 4)]
		h.showToasts(ctx)
	}
}

func (h *housekeeper) showToasts(ctx context.Context) {
	list := make([]wm.Toast, len(h.up))
	for i, n := range h.up {
		list[i] = wm.Toast{ID: n.ID, App: n.App, Title: n.Title, Body: n.Body}
	}
	_ = h.dk.m.SetToasts(ctx, list)
}

// drop takes banners down and reports whether there were any.
func (h *housekeeper) drop(ctx context.Context, gone func(shownNote) bool) {
	keep := h.up[:0]
	for _, n := range h.up {
		if !gone(n) {
			keep = append(keep, n)
		}
	}
	if len(keep) != len(h.up) {
		h.up = keep
		h.showToasts(ctx)
	}
}

func (h *housekeeper) expire(ctx context.Context, now time.Time) {
	h.drop(ctx, func(n shownNote) bool { return now.After(n.until) })
}

func (h *housekeeper) clicked(ctx context.Context, c toastClick) {
	for _, n := range h.up {
		if n.ID == c.id && c.open {
			h.dk.openNote(ctx, n.Notification)
		}
	}
	h.drop(ctx, func(n shownNote) bool { return n.ID == c.id })
}

// openNote does what a click on a notification does.
func (dk *desktop) openNote(ctx context.Context, n settings.Notification) {
	if shot, ok := strings.CutPrefix(n.Action, "screenshot show "); ok {
		dk.openShots(ctx, shot)
		return
	}
	if n.Action != "" {
		dk.openApp(ctx, 0, n.Action)
	}
}

// keepSound brings back the volume and quiet of the last boot, then keeps
// what the person changes.
func (h *housekeeper) keepSound(ctx context.Context, st *settings.Store) {
	s := session.snap()
	cur := soundPref{Volume: s.Volume, Muted: s.Muted, Quiet: s.Quiet}
	if !h.started {
		v := deskPref(ctx, st, "sound", cur)
		if v != cur && v.Volume >= 0 && v.Volume <= 100 {
			session.setLevels(v)
			cur = v
		}
		h.saved = cur
	}
	if cur != h.saved && st.Put(ctx, settings.DesktopPrefs, "sound", cur) == nil {
		h.saved = cur
	}
}

// setLevels restores the volume, mute and quiet.
func (pl *livePlayer) setLevels(v soundPref) {
	pl.mu.Lock()
	pl.deck.volume, pl.deck.muted, pl.deck.quiet = v.Volume, v.Muted, v.Quiet
	pl.syncGain()
	pl.mu.Unlock()
}

// batteryStep is the warning due at percent, given the last one: 20, 10 or
// 0 for none. Charging, or 25 % again, starts over.
func batteryStep(percent int, charging bool, last int) (warn, next int) {
	switch {
	case charging || percent >= 25:
		return 0, 0
	case percent <= 10 && last != 10:
		return 10, 10
	case percent <= 20 && last == 0:
		return 20, 20
	}
	return 0, last
}

func (h *housekeeper) battery(ctx context.Context) {
	if h.dk.env.Dev == nil {
		return
	}
	for _, s := range h.dk.env.Dev.List() {
		p, ok := s.Service.(powerSnapper)
		if !ok {
			continue
		}
		pct, charging, _, ok := p.PowerStatus()
		if !ok {
			continue
		}
		var warn int
		if warn, h.low = batteryStep(pct, charging, h.low); warn != 0 {
			_ = notify(ctx, h.dk.env, "Battery", "Low battery", fmt.Sprintf("%d%% left. Plug in the charger.", pct), "")
		}
		return
	}
}

// followMonitor extends the desktop onto a second monitor that came, turned
// as it stands, and takes back one that went.
func (h *housekeeper) followMonitor(ctx context.Context) {
	m, _ := findMonitor(h.dk.env)
	if m == nil {
		if h.monitor != nil && h.dk.m.AttachMonitor(ctx, nil) == nil {
			h.monitor = nil
		}
		return
	}
	if s, ok := m.(gpu.ModeSetter); ok {
		s.SetMode(h.disp.Pick)
	}
	var want gpu.Display
	if h.disp.Mode != "mirror" {
		want = m.Monitor()
	}
	if want == h.monitor && (want == nil || h.disp.Rotate == h.turned) {
		return
	}
	isNew := h.monitor == nil
	if h.monitor != nil {
		_ = h.dk.m.AttachMonitor(ctx, nil)
		h.monitor = nil
	}
	m.Extend(want != nil)
	if want == nil {
		return
	}
	shown := gpu.Rotate(want, h.disp.Rotate/90)
	if err := h.dk.m.AttachMonitor(ctx, shown); err != nil {
		m.Extend(false)
		if h.dk.env.Out != nil {
			fmt.Fprintf(h.dk.env.out(), "desktop: the second monitor: %v\n", err)
		}
		return
	}
	h.monitor, h.turned = want, h.disp.Rotate
	if isNew {
		where := map[string]string{"left": "to the left of", "above": "above", "below": "below"}[h.disp.Side]
		if where == "" {
			where = "to the right of"
		}
		_ = notify(ctx, h.dk.env, "Displays", "Monitor connected", fmt.Sprintf("%d × %d, %s this screen", shown.Size().X, shown.Size().Y, where), "")
	}
}

// narrateFocus speaks the window that got the focus.
func (h *housekeeper) narrateFocus(ctx context.Context) {
	if !h.talk.On {
		return
	}
	if w := h.dk.m.FocusedNow(); w != h.focus {
		h.focus = w
		if w == nil {
			h.voice.say("Desktop")
		} else {
			h.voice.say(spokenTitle(w.TitleNow()))
		}
	}
	h.voice.follow(h.dk, h.focus)
}

// pillLines is a tray menu's lines: the tray's, and under the clock the
// notifications. ok is false if there is no such menu now.
func (dk *desktop) pillLines(tray *trayState, id string) ([]string, bool) {
	if id == pillNotes {
		return centerLines(dk.house.center.Load().list, wallNow(dk.env)())[1:], true
	}
	if lines, _ := dk.radioMenu(tray, id); lines != nil {
		return lines, true
	}
	lines, ok := tray.get().Detail[id]
	if ok && id == wm.PillClock {
		lines = append(lines[:len(lines):len(lines)], centerLines(dk.house.center.Load().list, wallNow(dk.env)())...)
	}
	return lines, ok
}

// radioMenu is the Wi-Fi, Bluetooth, Tailscale, or Local Network menu now,
// with its actions (nil: id is another menu, or there is no such service).
func (dk *desktop) radioMenu(tray *trayState, id string) (lines, acts []string) {
	f := tray.now()
	switch {
	case id == wm.PillWiFi && f.WiFi != nil:
		ws := *dk.wifi.state.Load()
		if f.Net != nil && f.Net.Addr != "" {
			ws.localAddr = f.Net.Addr
		}
		return wifiMenu(f.WiFi.Snap, ws)
	case id == wm.PillBluetooth && f.BT != nil:
		return btMenu(*f.BT)
	case id == wm.PillTailscale && f.Tailscale != nil:
		return tsMenu(*f.Tailscale)
	case id == wm.PillNetwork && f.Net != nil:
		nf := *f.Net
		if dk.env.GoShare != nil {
			pctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			st := dk.env.GoShare.Status(pctx)
			cancel()
			for _, pr := range st.Peers {
				if pr.Transport == "lan-quic" || !pr.OnTailnet {
					nf.LANPeers = append(nf.LANPeers, pr)
				}
			}
		}
		return netMenu(nf)
	}
	return nil, nil
}

// noteClick handles a click on line i of a menu that lists the
// notifications; it reports whether the line was one of theirs.
func (dk *desktop) noteClick(ctx context.Context, lines []string, i int) bool {
	head := -1
	for k, l := range lines {
		if l == "Notifications" {
			head = k
		}
	}
	if head < 0 || i <= head || i >= len(lines) {
		return false
	}
	if lines[i] == centerClear {
		dk.parent.Go(func(context.Context) {
			if st, err := godeepDB(ctx, dk.env); err == nil {
				_ = st.ClearNotifications(ctx, 0)
				dk.house.now()
			}
		})
		return true
	}
	if list := dk.house.center.Load().list; i-head-1 < len(list) {
		dk.openNote(ctx, list[i-head-1])
		return true
	}
	return false
}

// notesSeen marks the notifications read: the person opened the list.
func (dk *desktop) notesSeen(ctx context.Context) {
	if dk.house.center.Load().unread == 0 {
		return
	}
	dk.parent.Go(func(context.Context) {
		if st, err := godeepDB(ctx, dk.env); err == nil {
			_ = st.ReadNotifications(ctx)
			dk.house.now()
		}
	})
}

// pillNotes is the bar's pill while there are unread notifications.
const pillNotes = "notes"

// setUnread sets how many notifications are unread and reports a change.
func (s *trayState) setUnread(n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unread == n {
		return false
	}
	s.unread = n
	s.st.Pills = withNotes(s.st.Pills, n)
	return true
}

// withNotes puts the notifications' pill first, or leaves it out. The
// bar may be drawing from the old slice: a new one is made.
func withNotes(pills []wm.Pill, n int) []wm.Pill {
	out := make([]wm.Pill, 0, len(pills)+1)
	if n > 0 {
		out = append(out, wm.Pill{ID: pillNotes, Label: fmt.Sprintf("%d new", n)})
	}
	for _, p := range pills {
		if p.ID != pillNotes {
			out = append(out, p)
		}
	}
	return out
}

// zoomKey and friends: the keys write the choice, the housekeeper applies it.
func (dk *desktop) zoomKey(ctx context.Context, how string) {
	dk.parent.Go(func(context.Context) {
		_, _ = changePref(ctx, dk.env, "zoom", defZoom, func(z *zoomPref) error { return z.set(how) })
		dk.house.now()
	})
}

func (dk *desktop) narratorKey(ctx context.Context) {
	dk.parent.Go(func(context.Context) {
		_, _ = changePref(ctx, dk.env, "narrator", defNarrator, func(n *narratorPref) error { n.On = !n.On; return nil })
		dk.house.now()
	})
}
