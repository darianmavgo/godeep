package sh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"math"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/vfs"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
	"godeep/pkg/settings"
)

// Search is Spotlight: Cmd+Space (or F4) opens a field that finds apps and
// files and does sums. The names of files come from an index in godeep.db
// (table file_index) that the desktop refreshes in the background, so a
// search never walks a disk.

func init() {
	builtins["search"] = builtin{"search WORDS... | search -index [VOLUME...]: find files by name in the index the desktop keeps in godeep.db, or refresh it now", searchCmd}
}

func searchCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errors.New("usage: search WORDS... | search -index [VOLUME...]")
	}
	if args[0] == "-index" {
		vols := args[1:]
		if len(vols) == 0 {
			vols = indexedVolumes(ctx, env)
		}
		for _, v := range vols {
			n, full, err := indexVolume(ctx, env, st, v, 0)
			if err != nil {
				return fmt.Errorf("%s: %w", v, err)
			}
			note := ""
			if !full {
				note = fmt.Sprintf(" (stopped at %d)", indexMax)
			}
			fmt.Fprintf(env.out(), "%s: %d files%s\n", v, n, note)
		}
		return nil
	}
	found, err := findFiles(ctx, env, st, strings.Join(args, " "), 100)
	if err != nil {
		return err
	}
	for _, f := range found {
		fmt.Fprintln(env.out(), vfs.FormatPath(f.Volume, f.Path))
	}
	if len(found) == 0 {
		return errors.New("nothing found")
	}
	return nil
}

const (
	indexMax   = 200_000 // entries per volume
	indexBatch = 400
	indexEvery = time.Hour
)

// indexedVolumes are the volumes worth searching: not the kernel's own
// views of itself.
func indexedVolumes(ctx context.Context, env Env) []string {
	var out []string
	for _, n := range userVolumes(ctx, env) {
		if v, err := env.FS.Open(ctx, n); err == nil && !vfs.IsSub(v) { // its files are in the whole one
			out = append(out, n)
		}
	}
	return out
}

// findFiles searches the names indexed on the volumes here now; the index
// also keeps those of disks that are away.
func findFiles(ctx context.Context, env Env, st *settings.Store, q string, limit int) ([]settings.IndexedFile, error) {
	all, err := st.SearchFiles(ctx, q, 4*limit)
	here := indexedVolumes(ctx, env)
	var out []settings.IndexedFile
	for _, f := range all {
		if len(out) < limit && slices.Contains(here, f.Volume) {
			out = append(out, f)
		}
	}
	return out, err
}

// userVolumes are the volumes that hold files, each once: a partition
// mounted by its label also has its device name.
func userVolumes(ctx context.Context, env Env) []string {
	if env.FS == nil {
		return nil
	}
	var out []string
	var seen []vfs.Volume
	for _, n := range env.FS.Names(ctx) { // mounts first
		if n == "proc" || n == "sys" {
			continue
		}
		if v, err := env.FS.Open(ctx, n); err == nil && reflect.TypeOf(v).Comparable() {
			if slices.Contains(seen, v) {
				continue
			}
			seen = append(seen, v)
		}
		out = append(out, n)
	}
	return out
}

// indexVolume walks a volume into the index, resting rest after each
// batch. full is false if the volume has more than indexMax entries: then
// what an earlier scan saw stays.
func indexVolume(ctx context.Context, env Env, st *settings.Store, volume string, rest time.Duration) (n int, full bool, err error) {
	v, err := env.FS.Open(ctx, volume)
	if err != nil {
		return 0, false, err
	}
	scan, err := st.IndexScan(ctx, volume)
	if err != nil {
		return 0, false, err
	}
	scan++
	batch := make([]settings.IndexedFile, 0, indexBatch)
	flush := func() error {
		err := st.IndexFiles(ctx, scan, batch)
		batch = batch[:0]
		if err == nil && rest > 0 {
			select {
			case <-time.After(rest):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return err
	}
	dirs := []string{"."} // breadth first: what is cut off is the deepest
	for len(dirs) > 0 {
		dir := dirs[0]
		dirs = dirs[1:]
		ents, err := fs.ReadDir(v, dir)
		if err != nil {
			if dir == "." {
				return n, false, err
			}
			continue // one unreadable directory
		}
		for _, e := range ents {
			if err := ctx.Err(); err != nil {
				return n, false, err
			}
			name := e.Name()
			if name == "." || name == ".." || dir == "." && name == trashDir {
				continue
			}
			if n >= indexMax {
				return n, false, flush()
			}
			p := path.Join(dir, name)
			f := settings.IndexedFile{Volume: volume, Path: p, Dir: e.IsDir()}
			if fi, err := e.Info(); err == nil {
				f.Size, f.Modified = fi.Size(), fi.ModTime()
			}
			batch = append(batch, f)
			n++
			if len(batch) == indexBatch {
				if err := flush(); err != nil {
					return n, false, err
				}
			}
			if e.IsDir() && name != ".git" && name != "node_modules" {
				dirs = append(dirs, p)
			}
		}
	}
	if err := flush(); err != nil {
		return n, false, err
	}
	return n, true, st.IndexDone(ctx, volume, scan)
}

// indexer keeps the index fresh while the desktop runs, gently.
func (dk *desktop) indexer(ctx context.Context) {
	wait := time.NewTimer(20 * time.Second) // after the boot's own work
	defer wait.Stop()
	for {
		select {
		case <-wait.C:
		case <-ctx.Done():
			return
		}
		if st, err := godeepDB(ctx, dk.env); err == nil {
			for _, v := range indexedVolumes(ctx, dk.env) {
				_, _, _ = indexVolume(ctx, dk.env, st, v, 50*time.Millisecond)
			}
		}
		wait.Reset(indexEvery)
	}
}

// --- sums -------------------------------------------------------------

// calc works out s: numbers, + - * / ^ % and parentheses. ok is false if s
// isn't a sum (a lone number isn't one either).
func calc(s string) (v float64, ok bool) {
	p := calcParser{s: strings.NewReplacer(" ", "", "×", "*", "÷", "/", "−", "-", ",", "").Replace(s)}
	v = p.sum()
	return v, p.i == len(p.s) && !p.bad && p.ops > 0 && !math.IsInf(v, 0) && !math.IsNaN(v)
}

type calcParser struct {
	s     string
	i     int
	ops   int
	depth int
	bad   bool
}

func (p *calcParser) next(set string) byte {
	if p.i < len(p.s) && strings.IndexByte(set, p.s[p.i]) >= 0 {
		p.i++
		return p.s[p.i-1]
	}
	return 0
}

func (p *calcParser) sum() float64 {
	v := p.product()
	for {
		switch p.next("+-") {
		case '+':
			p.ops++
			v += p.product()
		case '-':
			p.ops++
			v -= p.product()
		default:
			return v
		}
	}
}

func (p *calcParser) product() float64 {
	v := p.power()
	for {
		switch p.next("*/%") {
		case '*':
			p.ops++
			v *= p.power()
		case '/':
			p.ops++
			v /= p.power()
		case '%':
			p.ops++
			v = math.Mod(v, p.power())
		default:
			return v
		}
	}
}

// power binds tighter than a sign before it: -2^2 is -4.
func (p *calcParser) power() float64 {
	if p.depth++; p.depth > 100 {
		p.bad = true
		return 0
	}
	defer func() { p.depth-- }()
	if p.next("-") != 0 {
		return -p.power()
	}
	v := p.atom()
	if p.next("^") != 0 {
		p.ops++
		return math.Pow(v, p.power())
	}
	return v
}

func (p *calcParser) atom() float64 {
	if p.next("(") != 0 {
		v := p.sum()
		if p.next(")") == 0 {
			p.bad = true
		}
		return v
	}
	from := p.i
	for p.i < len(p.s) && (p.s[p.i] >= '0' && p.s[p.i] <= '9' || p.s[p.i] == '.') {
		p.i++
	}
	v, err := strconv.ParseFloat(p.s[from:p.i], 64)
	if err != nil {
		p.bad = true
	}
	return v
}

// --- omni-search actions, bookmarks/history, and quick SQL ------------

type omniAction struct {
	kind     string
	title    string
	detail   string
	keywords string
	run      func(ctx context.Context, dk *desktop)
}

var omniActions = []omniAction{
	{
		kind: "Action", title: "Toggle Night Color", detail: "Turn warm night color on or off",
		keywords: "night night color night shift warm warmth blue light",
		run: func(ctx context.Context, dk *desktop) {
			_, _ = changePref(ctx, dk.env, "night", defNight, func(n *nightPref) error {
				if n.Mode == "on" {
					n.Mode = "off"
				} else {
					n.Mode = "on"
				}
				return nil
			})
			if dk.house != nil {
				dk.house.now()
			}
		},
	},
	{
		kind: "Action", title: "Mode: Omarchy", detail: "Switch desktop to Omarchy tiling mode",
		keywords: "mode omarchy tiling desktop switch",
		run:      func(ctx context.Context, dk *desktop) { dk.switchMode(ctx, "omarchy") },
	},
	{
		kind: "Action", title: "Mode: macOS", detail: "Switch desktop to macOS floating mode",
		keywords: "mode macos mac floating desktop switch",
		run:      func(ctx context.Context, dk *desktop) { dk.switchMode(ctx, "macos") },
	},
	{
		kind: "Action", title: "Sleep Now", detail: "Put screen to light sleep immediately",
		keywords: "sleep dark screen off suspend lock power",
		run:      func(_ context.Context, dk *desktop) { dk.sleepNow() },
	},
	{
		kind: "App", title: "agy AI Sidecar", detail: "Open OS-native AI chat sidecar panel",
		keywords: "agy ai assistant chat claude grok gemini antigravity sidecar",
		run: func(_ context.Context, dk *desktop) {
			_ = dk.openGioSized(agyPanelTitle, image.Pt(560, 680), newAgyPanelApp(dk.env))
		},
	},
	{
		kind: "App", title: "Code Editor", detail: "Open Gio code and notes editor",
		keywords: "edit editor code notes markdown go json sql",
		run: func(_ context.Context, dk *desktop) {
			_ = dk.openGioApp("Editor", newEditGioApp(dk.env, ""))
		},
	},
	{
		kind: "Setting", title: "Wi-Fi Settings", detail: "Join networks and toggle Wi-Fi",
		keywords: "wi-fi wifi wireless internet network settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("wi-fi", "") },
	},
	{
		kind: "Setting", title: "Bluetooth Settings", detail: "Pair mice, keyboards, and audio devices",
		keywords: "bluetooth bt pair mouse keyboard headphones settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("bluetooth", "") },
	},
	{
		kind: "Setting", title: "Network Settings", detail: "Local network, IP, DNS, interfaces, and LAN devices",
		keywords: "network local lan ip dns dhcp ethernet router interfaces peers settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("network", "") },
	},
	{
		kind: "Setting", title: "Tailscale", detail: "Tailnet VPN, devices, MagicDNS, and sign-in",
		keywords: "tailscale vpn tailnet mesh 100.64 magicdns tsnet peers login settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("tailscale", "") },
	},
	{
		kind: "Setting", title: "Desktop Settings", detail: "Mode (Omarchy / macOS) and theme",
		keywords: "desktop mode theme style appearance omarchy macos settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("desktop", "") },
	},
	{
		kind: "Setting", title: "Displays Settings", detail: "Brightness, scale, text size, HDMI monitor",
		keywords: "displays display screen monitor brightness resolution scale hdmi settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("displays", "") },
	},
	{
		kind: "Setting", title: "Sound Settings", detail: "Volume, speakers, microphone, audio output",
		keywords: "sound audio volume speakers mic microphone output settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("sound", "") },
	},
	{
		kind: "Setting", title: "Battery Settings", detail: "80% charge limit, power modes, sleep timer",
		keywords: "battery power energy charge limit 80% sleep lid cpufreq settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("battery", "") },
	},
	{
		kind: "Setting", title: "Keyboard Settings", detail: "Layouts, Caps Lock, key repeat rate",
		keywords: "keyboard keys layout caps lock repeat settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("keyboard", "") },
	},
	{
		kind: "Setting", title: "Trackpad & Mouse Settings", detail: "Pointer speed, scroll direction, tap to click",
		keywords: "trackpad mouse wheel pointer scroll scrolling direction natural invert reverse tap click settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("trackpad", "") },
	},
	{
		kind: "Setting", title: "Date & Time Settings", detail: "Time zone and clock format",
		keywords: "clock date time timezone zone calendar settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("clock", "") },
	},
	{
		kind: "Setting", title: "Accessibility Settings", detail: "Night color, screen magnifier, narrator",
		keywords: "accessibility night warmth zoom magnifier narrator voice settings",
		run:      func(_ context.Context, dk *desktop) { dk.openSettings("accessibility", "") },
	},
}

// matchOmniActions returns settings panes and quick actions where every
// whitespace-separated word in q is a prefix of at least one token in the
// action's title, detail, or keywords (avoiding spurious mid-word matches like
// "play" matching "displays"). Prefix matches on the title or leading keyword
// are ranked first.
func matchOmniActions(q string) []omniAction {
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		return nil
	}
	var first, rest []omniAction
	for _, act := range omniActions {
		tokens := omniTokens(act.title + " " + act.detail + " " + act.keywords)
		all := true
		for _, w := range words {
			matched := false
			for _, tok := range tokens {
				if strings.HasPrefix(tok, w) {
					matched = true
					break
				}
			}
			if !matched {
				all = false
				break
			}
		}
		if !all {
			continue
		}
		if strings.HasPrefix(strings.ToLower(act.title), words[0]) || strings.HasPrefix(strings.ToLower(act.keywords), words[0]) {
			first = append(first, act)
		} else {
			rest = append(rest, act)
		}
	}
	return append(first, rest...)
}

func omniTokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '%')
	})
}

type webSearchHit struct {
	Kind  string // "Bookmark" or "History"
	Title string
	URL   string
}

func sqlEscapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`, `'`, `''`)
	return r.Replace(strings.ToLower(s))
}

// searchWebHits queries Gomium bookmarks and history in godeep.db (tables
// web_bookmarks and optional web_history, plus browser/gomium settings entries).
func searchWebHits(ctx context.Context, st *settings.Store, q string, limit int) []webSearchHit {
	if st == nil || limit <= 0 {
		return nil
	}
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		return nil
	}
	var out []webSearchHit
	seen := make(map[string]bool)
	add := func(kind, title, rawURL string) {
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" || seen[rawURL] || len(out) >= limit {
			return
		}
		title = strings.TrimSpace(title)
		if title == "" {
			title = rawURL
		}
		seen[rawURL] = true
		out = append(out, webSearchHit{Kind: kind, Title: title, URL: rawURL})
	}

	buildWhere := func() string {
		var parts []string
		for _, w := range words {
			esc := sqlEscapeLike(w)
			parts = append(parts, fmt.Sprintf("(lower(title) LIKE '%%%s%%' ESCAPE '\\' OR lower(url) LIKE '%%%s%%' ESCAPE '\\')", esc, esc))
		}
		return strings.Join(parts, " AND ")
	}
	where := buildWhere()

	// 1. web_bookmarks table (always present in godeep.db webSchema).
	bmSQL := fmt.Sprintf("SELECT title, url FROM web_bookmarks WHERE %s ORDER BY created DESC LIMIT %d", where, limit)
	if res, err := st.Query(ctx, bmSQL, false); err == nil {
		for _, row := range res.Rows {
			if len(row) >= 2 {
				add("Bookmark", row[0], row[1])
			}
		}
	}

	// 2. web_history table (optional; queried if present in godeep.db).
	if len(out) < limit {
		histSQL := fmt.Sprintf("SELECT title, url FROM web_history WHERE %s LIMIT %d", where, limit-len(out))
		if res, err := st.Query(ctx, histSQL, false); err == nil {
			for _, row := range res.Rows {
				if len(row) >= 2 {
					add("History", row[0], row[1])
				}
			}
		}
	}

	// 3. Fallback: check settings namespaces ("gomium", "browser") for stored bookmark/history entries.
	if len(out) < limit {
		for _, ns := range []string{"gomium", "gofar", "browser"} {
			items, err := st.List(ctx, ns)
			if err != nil {
				continue
			}
			for _, it := range items {
				if len(out) >= limit {
					break
				}
				var obj struct {
					Title string `json:"title"`
					URL   string `json:"url"`
				}
				title, u := it.Key, ""
				if json.Unmarshal(it.Value, &obj) == nil && obj.URL != "" {
					u = obj.URL
					if obj.Title != "" {
						title = obj.Title
					}
				} else {
					var raw string
					if json.Unmarshal(it.Value, &raw) == nil && (strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")) {
						u = raw
					}
				}
				if u == "" {
					continue
				}
				hay := strings.ToLower(title + " " + u)
				ok := true
				for _, w := range words {
					if !strings.Contains(hay, w) {
						ok = false
						break
					}
				}
				if ok {
					kind := "Bookmark"
					if strings.Contains(strings.ToLower(it.Key), "history") {
						kind = "History"
					}
					add(kind, title, u)
				}
			}
		}
	}
	return out
}

// evalSearchSQL evaluates a read-only quick SQL query entered in Omni-Search
// starting with "=select " or "= select ".
func evalSearchSQL(ctx context.Context, st *settings.Store, q string) (title, detail string, ok bool) {
	q = strings.TrimSpace(q)
	if !strings.HasPrefix(q, "=") {
		return "", "", false
	}
	body := strings.TrimSpace(q[1:])
	low := strings.ToLower(body)
	if !strings.HasPrefix(low, "select ") && !strings.HasPrefix(low, "select\t") {
		return "", "", false
	}
	// Restrict to a single read-only SELECT statement.
	trimmed := strings.TrimRight(body, "; \t\r\n")
	if strings.Contains(trimmed, ";") {
		return "SQL error", "only a single read-only SELECT statement is allowed", true
	}
	if st == nil {
		return "SQL error", "godeep.db unavailable", true
	}
	res, err := st.Query(ctx, trimmed, false)
	if err != nil {
		return "SQL error", err.Error(), true
	}
	cols := strings.Join(res.Columns, ", ")
	if len(res.Rows) == 0 {
		return "(0 rows)", cols, true
	}
	first := strings.Join(res.Rows[0], " | ")
	if len(res.Rows) == 1 {
		return first, fmt.Sprintf("1 row (%s) · Return copies", cols), true
	}
	return first, fmt.Sprintf("%d rows (%s) · Return copies", len(res.Rows), cols), true
}

// --- the window -------------------------------------------------------

type searchHit struct {
	kind, title, detail string
	copyVal             string // text copied by Cmd+C (falls back to title)
	reveal              string // folder opened by Cmd+Return
	open                func()
}

// searchApp is the Spotlight window.
type searchApp struct {
	dk        *desktop
	ctx       context.Context
	th        *material.Theme
	close     func()
	field     widget.Editor
	asked     string
	localHits []searchHit
	hits      []searchHit
	rows      []widget.Clickable
	sel       int
	list      widget.List
	begun     bool
	note      string

	// Async background search state (enabled when opened on a live desktop so
	// typing never blocks the Gio UI loop on SQLite, VFS, or WM locks).
	async        bool
	gen          uint64
	req          chan struct{}
	wake         chan struct{}
	workerCancel context.CancelFunc

	mu          sync.Mutex
	wantGen     uint64
	wantQ       string
	cancelQuery context.CancelFunc
	gotGen      uint64
	gotSQL      bool
	gotHits     []searchHit
	gotReady    bool
	cachedWins  []wm.WindowState
}

func newSearchApp(dk *desktop, th *material.Theme, closeFn func()) *searchApp {
	ctx := dk.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	a := &searchApp{
		dk:    dk,
		ctx:   ctx,
		th:    th,
		close: closeFn,
		req:   make(chan struct{}, 1),
		wake:  make(chan struct{}, 1),
	}
	a.field.SingleLine = true
	a.list.Axis = layout.Vertical
	if dk != nil && dk.parent != nil {
		wctx, cancel := context.WithCancel(ctx)
		a.workerCancel = cancel
		if dk.parent.Go(func(pctx context.Context) {
			goCtx, stop := context.WithCancel(pctx)
			defer stop()
			context.AfterFunc(wctx, stop)
			a.searchWorker(goCtx)
		}) {
			a.async = true
		} else {
			cancel()
		}
	}
	return a
}

// openSearch opens the search field, or closes it if it is open.
func (dk *desktop) openSearch(ctx context.Context) {
	if w := dk.m.FocusedNow(); w != nil && w.TitleNow() == searchTitle {
		w.AskClose()
		return
	}
	_ = dk.openGioSized(searchTitle, image.Pt(640, 420), func(th *material.Theme, close func()) GioApp {
		return newSearchApp(dk, th, close)
	})
}

const searchTitle = "Search"

func (a *searchApp) Wake() <-chan struct{} { return a.wake }

func (a *searchApp) poke() {
	if a.wake == nil {
		return
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *searchApp) Closed() {
	a.mu.Lock()
	cancelQ := a.cancelQuery
	a.cancelQuery = nil
	a.mu.Unlock()
	if cancelQ != nil {
		cancelQ()
	}
	if a.workerCancel != nil {
		a.workerCancel()
	}
}

func (a *searchApp) find(q string) {
	a.asked, a.sel = q, 0
	trimmed := strings.TrimSpace(q)
	if !a.async {
		a.findSync(trimmed)
		return
	}
	a.gen++
	gen := a.gen
	if trimmed == "" {
		a.localHits, a.hits, a.rows = nil, nil, nil
		a.enqueueAsync(gen, "")
		return
	}
	// Instant local hits (math, unit conversion, actions, apps, cached open
	// windows) never touch SQLite, VFS, or the WM actor goroutine.
	a.localHits = a.findLocal(trimmed)
	a.hits = append([]searchHit(nil), a.localHits...)
	a.rows = make([]widget.Clickable, len(a.hits))
	a.enqueueAsync(gen, trimmed)
}

func (a *searchApp) enqueueAsync(gen uint64, q string) {
	a.mu.Lock()
	a.wantGen = gen
	a.wantQ = q
	a.gotReady = false
	cancelPrev := a.cancelQuery
	a.mu.Unlock()
	if cancelPrev != nil {
		cancelPrev()
	}
	select {
	case a.req <- struct{}{}:
	default:
	}
}

func (a *searchApp) drainAsync() {
	if !a.async {
		return
	}
	a.mu.Lock()
	if !a.gotReady {
		a.mu.Unlock()
		return
	}
	gen, isSQL, extra := a.gotGen, a.gotSQL, a.gotHits
	a.gotReady = false
	a.gotHits = nil
	a.mu.Unlock()
	if gen != a.gen {
		return
	}
	if isSQL {
		a.hits = extra
	} else {
		merged := make([]searchHit, 0, len(a.localHits)+len(extra))
		merged = append(merged, a.localHits...)
		merged = append(merged, extra...)
		a.hits = merged
	}
	if a.sel >= len(a.hits) {
		a.sel = max(0, len(a.hits)-1)
	}
	a.rows = make([]widget.Clickable, len(a.hits))
}

func (a *searchApp) findLocal(q string) []searchHit {
	var hits []searchHit
	if strings.HasPrefix(q, "=") {
		low := strings.ToLower(strings.TrimSpace(q[1:]))
		if strings.HasPrefix(low, "select ") || strings.HasPrefix(low, "select\t") {
			return nil
		}
	}
	if ans, det, ok := convertQuery(q, deskNow(a.dk.env)); ok {
		hits = append(hits, searchHit{kind: "Convert", title: ans, detail: det, copyVal: ans, open: func() {
			_ = copyClipboard(a.ctx, a.dk.env, "", []byte(ans))
		}})
	}
	if v, ok := calc(q); ok {
		s := strconv.FormatFloat(v, 'g', 12, 64)
		hits = append(hits, searchHit{kind: "=", title: s, detail: "Return copies it", copyVal: s, open: func() {
			_ = copyClipboard(a.ctx, a.dk.env, "", []byte(s))
		}})
	}
	for _, act := range matchOmniActions(q) {
		act := act
		hits = append(hits, searchHit{kind: act.kind, title: act.title, detail: act.detail, open: func() { act.run(a.ctx, a.dk) }})
	}
	a.mu.Lock()
	wins := a.cachedWins
	a.mu.Unlock()
	if len(wins) > 0 {
		ql := strings.ToLower(q)
		for i := len(wins) - 1; i >= 0; i-- {
			w := wins[i]
			if w.Title == "" || w.Title == searchTitle || w.Window == nil {
				continue
			}
			if strings.Contains(strings.ToLower(w.Title), ql) {
				win := w.Window
				hits = append(hits, searchHit{kind: "Window", title: w.Title, detail: appName(w.Title) + " · switch to window", open: func() {
					_ = win.Raise(a.ctx)
				}})
			}
		}
	}
	for _, i := range matchApps(q) {
		app := menuApps[i]
		hits = append(hits, searchHit{kind: "App", title: app.name, detail: app.label, open: func() { app.open(a.ctx, a.dk) }})
	}
	return hits
}

func (a *searchApp) findDB(ctx context.Context, st *settings.Store, vols []string, q string) (hits []searchHit, isSQL bool) {
	if title, detail, ok := evalSearchSQL(ctx, st, q); ok {
		val := title
		return []searchHit{{kind: "SQL", title: title, detail: detail, copyVal: val, open: func() {
			if val != "" && val != "SQL error" && val != "(0 rows)" {
				_ = copyClipboard(a.ctx, a.dk.env, "", []byte(val))
			}
		}}}, true
	}
	if st == nil || ctx.Err() != nil {
		return nil, false
	}
	if allNotes, err := loadNotes(ctx, a.dk.env); err == nil {
		for _, n := range searchNotes(allNotes, q) {
			hits = append(hits, searchHit{kind: "Note", title: n.Title, detail: singleLinePreview(n.Body, 48), copyVal: n.Body, open: func() { a.dk.openNotes(a.ctx) }})
		}
	}
	if ctx.Err() != nil {
		return nil, false
	}
	for _, wh := range searchWebHits(ctx, st, q, 12) {
		wh := wh
		hits = append(hits, searchHit{kind: wh.Kind, title: wh.Title, detail: wh.URL, copyVal: wh.URL, open: func() { a.dk.openGomium(a.ctx, wh.URL) }})
	}
	if ctx.Err() != nil {
		return nil, false
	}
	all, err := st.SearchFiles(ctx, q, 160)
	if err != nil || ctx.Err() != nil {
		return hits, false
	}
	count := 0
	for _, f := range all {
		if count >= 40 {
			break
		}
		if !slices.Contains(vols, f.Volume) {
			continue
		}
		count++
		p := vfs.FormatPath(f.Volume, f.Path)
		kind := "File"
		if f.Dir {
			kind = "Folder"
		}
		hits = append(hits, searchHit{kind: kind, title: path.Base(p), detail: path.Dir(p), copyVal: p, reveal: path.Dir(p), open: func() { a.dk.openPath(a.ctx, p, f.Dir) }})
	}
	return hits, false
}

func (a *searchApp) searchWorker(ctx context.Context) {
	// Snapshot open windows and indexed volumes once off the UI goroutine.
	if a.dk != nil && a.dk.m != nil {
		wctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		if ws, err := a.dk.m.Inspect(wctx); err == nil {
			a.mu.Lock()
			a.cachedWins = ws.Windows
			a.mu.Unlock()
			a.poke()
		}
		cancel()
	}
	vols := indexedVolumes(ctx, a.dk.env)
	st, _ := godeepDB(ctx, a.dk.env)

	const debounce = 35 * time.Millisecond
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.req:
		}
		// Coalesce rapid keystrokes so typing a word doesn't pile up SQLite scans.
		timer := time.NewTimer(debounce)
	coalesce:
		for {
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-a.req:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(debounce)
			case <-timer.C:
				break coalesce
			}
		}
		a.mu.Lock()
		gen, q := a.wantGen, a.wantQ
		a.mu.Unlock()
		if q == "" {
			continue
		}
		qctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		a.mu.Lock()
		a.cancelQuery = cancel
		a.mu.Unlock()

		if st == nil {
			st, _ = godeepDB(qctx, a.dk.env)
		}
		extra, isSQL := a.findDB(qctx, st, vols, q)

		a.mu.Lock()
		if a.wantGen == gen && qctx.Err() == nil {
			a.gotGen = gen
			a.gotSQL = isSQL
			a.gotHits = extra
			a.gotReady = true
			a.cancelQuery = nil
			a.mu.Unlock()
			cancel()
			a.poke()
		} else {
			a.cancelQuery = nil
			a.mu.Unlock()
			cancel()
		}
	}
}

func (a *searchApp) findSync(q string) {
	a.hits = nil
	defer func() { a.rows = make([]widget.Clickable, len(a.hits)) }()
	if q == "" {
		return
	}
	st, dbErr := godeepDB(a.ctx, a.dk.env)
	if title, detail, ok := evalSearchSQL(a.ctx, st, q); ok {
		val := title
		a.hits = append(a.hits, searchHit{kind: "SQL", title: title, detail: detail, copyVal: val, open: func() {
			if val != "" && val != "SQL error" && val != "(0 rows)" {
				_ = copyClipboard(a.ctx, a.dk.env, "", []byte(val))
			}
		}})
		return
	}
	if a.dk != nil && a.dk.m != nil {
		if ws, err := a.dk.m.Inspect(a.ctx); err == nil {
			a.mu.Lock()
			a.cachedWins = ws.Windows
			a.mu.Unlock()
		}
	}
	a.hits = a.findLocal(q)
	if dbErr != nil || st == nil {
		return
	}
	extra, _ := a.findDB(a.ctx, st, indexedVolumes(a.ctx, a.dk.env), q)
	a.hits = append(a.hits, extra...)
}

// matchApps are the menu's apps whose name or line has every word of q,
// those whose name starts with q first.
func matchApps(q string) []int {
	words := strings.Fields(strings.ToLower(q))
	var first, rest []int
	for i, a := range menuApps {
		text := strings.ToLower(a.name + " " + a.label)
		all := len(words) > 0
		for _, w := range words {
			all = all && strings.Contains(text, w)
		}
		switch {
		case !all:
		case strings.HasPrefix(strings.ToLower(a.name), words[0]) || strings.HasPrefix(strings.ToLower(a.label), words[0]):
			first = append(first, i)
		default:
			rest = append(rest, i)
		}
	}
	return append(first, rest...)
}

func (a *searchApp) run(i int) {
	if i >= 0 && i < len(a.hits) {
		a.close()
		a.hits[i].open()
	}
}

func (a *searchApp) Frame(gtx layout.Context) {
	a.drainAsync()
	if !a.begun {
		a.begun = true
		gtx.Execute(key.FocusCmd{Tag: &a.field})
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &a.field, Name: key.NameEscape},
			key.Filter{Focus: &a.field, Name: key.NameReturn, Optional: key.ModCommand},
			key.Filter{Focus: &a.field, Name: key.NameEnter, Optional: key.ModCommand},
			key.Filter{Focus: &a.field, Name: "C", Required: key.ModCommand},
			key.Filter{Focus: &a.field, Name: key.NameUpArrow},
			key.Filter{Focus: &a.field, Name: key.NameDownArrow},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			a.close()
			return
		case "C":
			if a.sel >= 0 && a.sel < len(a.hits) {
				h := a.hits[a.sel]
				val := h.copyVal
				if val == "" {
					val = h.title
				}
				if val != "" {
					_ = copyClipboard(a.ctx, a.dk.env, "", []byte(val))
					a.note = "Copied to clipboard"
				}
			}
		case key.NameReturn, key.NameEnter:
			if q := a.field.Text(); q != a.asked {
				a.find(q)
			}
			a.drainAsync()
			if e.Modifiers.Contain(key.ModCommand) && a.sel >= 0 && a.sel < len(a.hits) && a.hits[a.sel].reveal != "" {
				dir := a.hits[a.sel].reveal
				a.close()
				a.dk.openFiles(a.ctx, dir)
				return
			}
			a.run(a.sel)
			return
		case key.NameUpArrow:
			a.sel = max(0, a.sel-1)
			a.list.ScrollTo(max(0, a.sel-4))
		case key.NameDownArrow:
			a.sel = min(len(a.hits)-1, a.sel+1)
			a.sel = max(0, a.sel)
			a.list.ScrollTo(max(0, a.sel-4))
		}
	}
	for { // the field's own events
		if _, ok := a.field.Update(gtx); !ok {
			break
		}
	}
	if q := a.field.Text(); q != a.asked {
		a.note = ""
		a.find(q)
		a.list.ScrollTo(0)
	}
	for i := range a.rows {
		if a.rows[i].Clicked(gtx) {
			a.run(i)
			return
		}
	}
	paint.Fill(gtx.Ops, a.th.Bg)
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 14, Bottom: 6, Left: 14, Right: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return panel.CardEdge(gtx, a.th, a.th.ContrastBg, func(gtx layout.Context) layout.Dimensions {
					e := material.Editor(a.th, &a.field, "Search apps, files, conversions, windows, or =select ...")
					e.TextSize = 20
					e.HintColor = panel.Muted(a.th)
					return e.Layout(gtx)
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(a.hits) == 0 && strings.TrimSpace(a.asked) != "" {
				return layout.UniformInset(style.PageInset).Layout(gtx, panel.Line(a.th, 14, "Nothing found", panel.Muted(a.th)))
			}
			if len(a.hits) == 0 || gtx.Constraints.Max.X < gtx.Dp(540) {
				return layout.Inset{Top: 4, Bottom: 12, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return material.List(a.th, &a.list).Layout(gtx, len(a.hits), a.row)
				})
			}
			return layout.Inset{Top: 4, Bottom: 12, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(58, func(gtx layout.Context) layout.Dimensions {
						return material.List(a.th, &a.list).Layout(gtx, len(a.hits), a.row)
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(42, a.previewPane),
				)
			})
		}))
}

func (a *searchApp) previewPane(gtx layout.Context) layout.Dimensions {
	if a.sel < 0 || a.sel >= len(a.hits) {
		return layout.Dimensions{}
	}
	h := a.hits[a.sel]
	l := panel.Look(a.th)
	return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
		hints := "Return open · Cmd+C copy"
		if h.reveal != "" {
			hints += " · Cmd+Return reveal"
		}
		children := []layout.FlexChild{
			layout.Rigid(panel.Line(a.th, 11, strings.ToUpper(h.kind), l.Accent)),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, 22, h.title)
				lbl.MaxLines = 3
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, 12, h.detail)
				lbl.Color = l.Muted
				lbl.MaxLines = 4
				return lbl.Layout(gtx)
			}),
			layout.Flexed(1, layout.Spacer{}.Layout),
		}
		if a.note != "" {
			children = append(children, layout.Rigid(panel.Line(a.th, 11, a.note, style.Good)))
			children = append(children, layout.Rigid(layout.Spacer{Height: 4}.Layout))
		}
		children = append(children, layout.Rigid(panel.Line(a.th, 11, hints, l.Muted)))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (a *searchApp) row(gtx layout.Context, i int) layout.Dimensions {
	h := a.hits[i]
	return panel.Row(gtx, a.th, &a.rows[i], i == a.sel, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Rigid(column(64, panel.Line(a.th, 12, h.kind, panel.Muted(a.th)))),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.X = gtx.Constraints.Max.X * 3 / 5
				return panel.Line(a.th, 15, h.title, a.th.Fg)(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, panel.Line(a.th, 12, h.detail, panel.Muted(a.th))))
	})
}

// column gives w a fixed width in dp.
func column(width int, w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		px := min(gtx.Dp(unit.Dp(width)), gtx.Constraints.Max.X)
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = px, px
		rec := op.Record(gtx.Ops)
		d := w(gtx)
		call := rec.Stop()
		defer gioclip.Rect{Max: image.Pt(px, d.Size.Y)}.Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
		d.Size.X = px
		return d
	}
}
