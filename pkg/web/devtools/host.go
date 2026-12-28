package devtools

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"runtime"
	"strings"
	"sync"

	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// Bounds is where the frontend has left room for the page, in CSS pixels.
type Bounds struct {
	X, Y, Width, Height float64
	Apart               bool // in what Frontend.Room is for
}

// RoomTop is where the frontend's page has what Chromium shows around the inspected page
// when the tools aren't docked (device_mode_emulation_frame.html): the device toolbar.
// There that is a window of its own that shares the frontend's scripts and elements; here
// it is a second body of the same document, far above what the tools' window shows.
const RoomTop = -5000

// Window is what the browser's window does for the frontend. Its functions are
// called on the goroutine that has the frontend's page. Nil ones do nothing.
type Window struct {
	SetDocked    func(docked bool)
	SetBounds    func(Bounds) // of the inspected page
	Close        func()
	Restart      func() // the browser, with its windows and tabs as they are
	BringToFront func()
	OffRecord    bool                 // it is an incognito window
	Open         func(address string) // in a new tab
	Copy         func(text string)
	// Zoom makes the tools larger (1), smaller (-1) or as they were (0), and
	// ZoomFactor is how large they are; nil: 1. The page's goroutine asks.
	Zoom       func(step int)
	ZoomFactor func() float64
	// Menu opens a menu at a point of the frontend's page, and answers with
	// Frontend.MenuChose and then MenuShut, or only the latter.
	Menu func(x, y float64, items []MenuItem)
	// Certificates shows those of a site, its own first, as they are written (DER).
	Certificates func(chain [][]byte)
	Inspects     func(address string) // the page inspected, for the title "DevTools - ADDRESS"
	Loaded       func()               // the frontend can be shown
	// Live, if not nil, gets the frontend while its page still loads, as
	// content.Options.OnLive.
	Live func(*Frontend) func(do func()) bool
	// Save writes a file, for which the frontend has a name of its own or an address. ask
	// has the person say where it goes though they have said it before. done is told its
	// path, "" if they changed their mind. Append adds to one that was saved, and SaveEnd
	// says that nothing more comes. done may be called on any goroutine.
	Save    func(address string, data []byte, ask bool, done func(path string))
	Append  func(address string, data []byte, done func())
	SaveEnd func(address string)
	Folders *Folders // nil: there are none for local overrides and the workspace
}

// MenuItem is an entry of a menu: an item, a checkbox, a separator or a subMenu.
type MenuItem struct {
	Type    string     `json:"type"`
	ID      int        `json:"id"`
	Label   string     `json:"label"`
	Enabled *bool      `json:"enabled"` // nil: yes
	Checked bool       `json:"checked"`
	Items   []MenuItem `json:"subItems"`
}

// Frontend is the page of the developer tools, connected to a tab.
type Frontend struct {
	Page    *content.Page
	Session *Session

	win   Window
	jxl   bool            // the browser shows JPEG XL
	store *settings.Store // nil: preferences last as long as the frontend

	mu     sync.Mutex
	queue  []told
	posted bool
	prefs  map[string]string
	wanted map[int]bool // of Key: a key's code and what is held with it

	folders     map[string]*openFolder // by the name of their file system
	lastFolder  int
	watching    bool
	foldersShut bool
}

// told is a call to the frontend: a method of its DevToolsAPI and the arguments, as JSON.
type told struct{ method, args string }

// hostScript is what Chromium's embedder has in the page before devtools_compatibility.js.
const hostScript = `(() => {
  const host = globalThis.__devtoolsHost;
  delete globalThis.__devtoolsHost;
  globalThis.DevToolsHost = {
    sendMessageToEmbedder: (m) => { host("message", String(m)); },
    platform: () => %q,
    zoomFactor: () => host("zoomFactor", ""),
    copyText: (t) => { host("copy", String(t)); },
    isHostedMode: () => false,
    isolatedFileSystem: (%s)(host),
    upgradeDraggedFileSystemPermissions() {},
    showContextMenuAtPoint: (x, y, items) => { host("menu", JSON.stringify({x, y, items})); },
  };
  // A file picked to be written (Recorder's exports, "Save image as") is asked for once it is whole.
  const picked = new Map();
  let picks = 0;
  globalThis.showSaveFilePicker = async ({ suggestedName = "" } = {}) => ({ kind: "file", name: suggestedName, async createWritable() {
    const parts = [];
    return {
      async write(d) { parts.push(d?.type === "write" ? d.data : d); },
      async close() {
        const data = new Uint8Array(await new Blob(parts).arrayBuffer()).toBase64();
        const { promise, resolve } = Promise.withResolvers();
        picked.set(++picks, resolve);
        host("picked", JSON.stringify({ id: picks, name: suggestedName, data }));
        if (!await promise) throw new DOMException("The user aborted a request.", "AbortError");
      },
    };
  } });
  const own = {
    picked(id, kept) { picked.get(id)(kept); picked.delete(id); },
    room(w, h) { size = [w, h]; fit(); globalThis.dispatchEvent(new Event("resize")); },
    setUseSoftMenu(yes) { soft = yes; DevToolsAPI.setUseSoftMenu(yes && !inside); },
  };
  globalThis.__devtoolsTell = (method, args) => { (own[method] ? own : DevToolsAPI)[method](...JSON.parse(args)); };

  // The window that AdvancedApp opens for the device toolbar; see RoomTop.
  let el = null, size = null, soft = false, inside = false, apart = false;
  const fit = () => { if (el && size) { el.style.width = size[0] + "px"; el.style.height = size[1] + "px"; } };
  const over = (at, own) => new Proxy(at, { get(_, k) {
    if (Object.hasOwn(own, k)) return own[k]();
    const v = at[k];
    return typeof v === "function" ? v.bind(at) : v;
  } });
  const begin = () => {
    const body = document.body, plain = body.getBoundingClientRect;
    el = document.createElement("body");
    size ??= [innerWidth, innerHeight];
    el.style.cssText = "position:absolute;left:0;top:%dpx";
    fit();
    const view = over(globalThis, { innerWidth: () => el.offsetWidth, innerHeight: () => el.offsetHeight });
    const doc = over(document, { body: () => el, defaultView: () => view });
    Object.defineProperty(el, "ownerDocument", { value: doc });
    // InspectedPagePlaceholder keeps the page within the body of its document.
    body.getBoundingClientRect = () => apart ? el.getBoundingClientRect() : plain.call(body);
    document.documentElement.append(el);
    for (const k of ["pointerdown", "mousedown", "keydown", "contextmenu"]) document.addEventListener(k, (e) => {
      const now = el.contains(e.target);
      if (now !== inside) { inside = now; DevToolsAPI.setUseSoftMenu(soft && !now); }
    }, true);
    Emulation.AdvancedApp.instance().deviceModeEmulationFrameLoaded(doc);
    // The document has these styles already, and at its end they would win over the tools' own.
    for (const s of el.querySelectorAll(":scope > style")) s.remove();
  };
  const open = globalThis.open;
  globalThis.open = (to, ...more) => {
    if (!String(to).includes("/device_mode_emulation_frame.html")) return open.call(globalThis, to, ...more);
    setTimeout(begin, 0);
    return {};
  };
  const send = DevToolsHost.sendMessageToEmbedder;
  DevToolsHost.sendMessageToEmbedder = (m) => {
    if (String(m).includes('"setIsDocked"')) apart = !JSON.parse(m).params[0];
    send(m);
  };
})()`

// platform is the system as Chromium names it to the frontend.
func platform() string {
	switch runtime.GOOS {
	case "darwin":
		return "mac"
	case "windows":
		return "windows"
	}
	return "linux"
}

// Open loads the frontend for t. opt is for its page; its Fetcher may be nil and is
// not used: the frontend has one of its own, which knows only the frontend's files.
// panel, such as "network", is the one to show; "": the last one.
func Open(ctx context.Context, opt content.Options, t Target, win Window, panel string) (*Frontend, error) {
	f, err := hosted(ctx, &opt, win)
	if err != nil {
		return nil, err
	}
	if win.Live != nil {
		opt.OnLive = func(*content.Page) func(func()) bool { return win.Live(f) }
	}
	at, q := app, url.Values{}
	if i, ok := t.(inspected); ok {
		f.Session, at = newWorkerSession(i, func(m []byte) { f.protocol(m) }), workerApp
	} else {
		f.Session = NewTabSession(t, func(m []byte) { f.protocol(m) })
		q = url.Values{"targetType": {"tab"}, "can_dock": {fmt.Sprint(win.SetDocked != nil)}}
	}
	if panel != "" {
		q.Set("panel", panel)
	}
	p, err := content.LoadWithOptions(ctx, at+"?"+q.Encode(), opt)
	if err != nil {
		f.Session.Close()
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Page = p
	return f, nil
}

// hosted makes opt that of a page of the frontend, which has win around it.
func hosted(ctx context.Context, opt *content.Options, win Window) (*Frontend, error) {
	f := &Frontend{win: win, store: opt.Store, prefs: map[string]string{}, jxl: showsJXL(opt.Fetcher.Mode())}
	if f.store != nil {
		m, err := f.kept().Map(ctx)
		if err != nil {
			return nil, err
		}
		f.prefs = m
	}
	own := &fetch.Fetcher{Bundle: bundle, DisableCache: true}
	if opt.Fetcher != nil {
		own.SetMode(opt.Fetcher.Mode())
	}
	opt.Fetcher = own
	opt.WallClock = true
	opt.Prepare = f.prepare
	return f, nil
}

// TraceApp is the page in which the Performance panel shows a recording that was saved with
// its scripts. The panel opens a window for it (content.WindowOpen), and gives it the
// recording by postMessage.
const TraceApp = Address + "trace_app.html"

// HostTrace makes opt that of a window that the tools have opened for TraceApp: it has the
// files of the frontend, and is connected to no page. The content.Referral of the window
// must have the origin of Address: no other page may open one.
func HostTrace(ctx context.Context, opt *content.Options, win Window) (*Frontend, error) {
	return hosted(ctx, opt, win)
}

// Close ends the session and the page. Call it where the page may be used.
func (f *Frontend) Close() error {
	if f.Session == nil {
		return f.Page.Close()
	}
	f.Session.Close()
	f.closeFolders()
	return f.Page.Close()
}

// Show goes to a panel, such as "console". Any goroutine may call it, as Pick.
func (f *Frontend) Show(panel string) { f.tell("showPanel", panel) }

// Pick has the person choose an element in the page, or no longer (Ctrl+Shift+C).
func (f *Frontend) Pick() { f.tell("enterInspectElementMode") }

// MenuChose says which item of the menu was chosen, and MenuShut that it is gone.
func (f *Frontend) MenuChose(id int) { f.tell("contextMenuItemSelected", id) }
func (f *Frontend) MenuShut()        { f.tell("contextMenuCleared") }

// Room says how large the window around the inspected page is, in CSS pixels of the
// tools, when they aren't docked.
func (f *Frontend) Room(w, h float64) { f.tell("room", w, h) }

// Key tells the tools of a key that the inspected page had no use for, and reports whether
// they do something with it (Chromium's DevToolsEventForwarder). name is what events call
// it, and code its keyCode.
func (f *Frontend) Key(name string, code int, held content.Held) bool {
	mods := 0
	for i, on := range []bool{held.Shift, held.Ctrl, held.Alt, held.Meta} {
		if on {
			mods |= 1 << i
		}
	}
	f.mu.Lock()
	wants := f.wanted[code|mods<<16]
	f.mu.Unlock()
	if wants {
		f.tell("keyEventUnhandled", obj{"type": "keydown", "key": name, "code": "", "keyCode": code, "modifiers": mods})
	}
	return wants
}

// OwnMenus has the frontend draw its menus itself, for a window without Window.Menu's.
func (f *Frontend) OwnMenus(yes bool) { f.tell("setUseSoftMenu", yes) }

func (f *Frontend) kept() settings.Table[string] {
	return settings.ForPackage[string](f.store, "godeep/pkg/web/devtools")
}

func (f *Frontend) prepare(p *content.Page) error {
	f.mu.Lock()
	f.Page = p
	f.mu.Unlock()
	if err := p.Runtime.Register("__devtoolsHost", f.called); err != nil {
		return err
	}
	if err := p.Runtime.Eval(fmt.Sprintf(hostScript, platform(), fileScript, RoomTop), "devtools-host"); err != nil {
		return err
	}
	if f.Session != nil {
		if err := p.Runtime.Eval(cssKept, "devtools-host"); err != nil {
			return err
		}
	}
	src, ok := File("devtools_compatibility.js")
	if !ok {
		return fmt.Errorf("devtools: the frontend lacks devtools_compatibility.js")
	}
	return p.Runtime.Eval(string(src), Address+"devtools_compatibility.js")
}

// tell calls a method of the frontend's DevToolsAPI later, in order, from any goroutine.
func (f *Frontend) tell(method string, args ...any) {
	if args == nil {
		args = []any{} // not null
	}
	b, err := json.Marshal(args)
	if err != nil {
		log.Printf("devtools: %s: %v", method, err)
		return
	}
	f.push(told{method, string(b)})
}

// protocol hands a message of the session to the frontend: it is an object already.
func (f *Frontend) protocol(m []byte) { f.push(told{"dispatchMessage", "[" + string(m) + "]"}) }

func (f *Frontend) push(t told) {
	f.mu.Lock()
	f.queue = append(f.queue, t)
	p, first := f.Page, !f.posted
	if p == nil {
		first = false
	}
	f.posted = f.posted || first
	f.mu.Unlock()
	if first {
		// PostAll never waits: the frontend may be stuck, and this may be the tab's goroutine.
		p.Runtime.PostAll(f.drain)
	}
}

// drain gives the frontend the first message that waits. Each is a task of its own, as in
// Chromium: the lines of a tree come in many, and a frame may be shown between them.
func (f *Frontend) drain() {
	f.mu.Lock()
	p := f.Page
	if len(f.queue) == 0 || p.Runtime == nil {
		f.queue, f.posted = nil, false
		f.mu.Unlock()
		return
	}
	t := f.queue[0]
	f.queue[0] = told{}
	f.queue = f.queue[1:]
	f.mu.Unlock()
	if _, err := p.Runtime.Call("__devtoolsTell", t.method, t.args); err != nil {
		log.Printf("devtools: %s: %v", t.method, err)
	}
	f.mu.Lock()
	f.posted = len(f.queue) > 0 && p.Runtime != nil
	more := f.posted
	f.mu.Unlock()
	if more {
		p.Runtime.PostAll(f.drain)
	}
}

// called is what the frontend's DevToolsHost calls.
func (f *Frontend) called(a []any) (any, error) {
	if len(a) < 2 {
		return nil, nil
	}
	text, _ := a[1].(string)
	switch a[0] {
	case "copy":
		if f.win.Copy != nil {
			f.win.Copy(text)
		}
	case "file":
		return f.fileCall(text), nil
	case "zoomFactor":
		if f.win.ZoomFactor == nil {
			return 1.0, nil
		}
		return f.win.ZoomFactor(), nil
	case "picked":
		var m struct {
			ID   int
			Name string
			Data []byte
		}
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			return nil, err
		}
		if f.win.Save == nil {
			f.tell("picked", m.ID, false)
			break
		}
		// As FileSystemAccessManagerImpl makes the name safe.
		name := strings.NewReplacer("%", "_", "/", "_", "\\", "_").Replace(m.Name)
		f.win.Save(Address+"picked/"+url.PathEscape(name), m.Data, true, func(path string) { f.tell("picked", m.ID, path != "") })
	case "menu":
		var m struct {
			X, Y  float64
			Items []MenuItem
		}
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			return nil, err
		}
		if f.win.Menu == nil || len(m.Items) == 0 {
			f.MenuShut()
		} else {
			f.win.Menu(m.X, m.Y, m.Items)
		}
	case "message":
		var m struct {
			ID     int64             `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			return nil, err
		}
		if answer, ok := f.message(m.Method, m.Params); ok {
			f.tell("embedderMessageAck", m.ID, answer)
		} else {
			f.tell("embedderMessageAck", m.ID)
		}
	}
	return nil, nil
}

// message does what the frontend asks of the browser (DevToolsUIBindings, and
// DevToolsEmbedderMessageDispatcher for the names). What isn't here has no answer.
func (f *Frontend) message(method string, params []json.RawMessage) (answer any, ok bool) {
	str := func(i int) (s string) {
		if i < len(params) {
			_ = json.Unmarshal(params[i], &s)
		}
		return s
	}
	yes := func(i int) (b bool) {
		if i < len(params) {
			_ = json.Unmarshal(params[i], &b)
		}
		return b
	}
	num := func(i int) (n int) {
		if i < len(params) {
			_ = json.Unmarshal(params[i], &n)
		}
		return n
	}
	call := func(fn func()) {
		if fn != nil {
			fn()
		}
	}
	switch method {
	case "dispatchProtocolMessage":
		if f.Session != nil {
			f.Session.Receive([]byte(str(0)))
		}
	case "loadCompleted":
		call(f.win.Loaded)
	case "bringToFront":
		call(f.win.BringToFront)
	case "closeWindow":
		call(f.win.Close)
	case "setIsDocked":
		if f.win.SetDocked != nil {
			f.win.SetDocked(yes(0))
		}
		return nil, true
	case "setInspectedPageBounds":
		var b Bounds
		if len(params) > 0 && json.Unmarshal(params[0], &b) == nil && f.win.SetBounds != nil {
			if b.Apart = b.Y < 0; b.Apart {
				zoom := 1.0
				if f.win.ZoomFactor != nil {
					zoom = f.win.ZoomFactor()
				}
				b.Y -= RoomTop * zoom
			}
			f.win.SetBounds(b)
		}
	case "inspectedURLChanged":
		if f.win.Inspects != nil {
			f.win.Inspects(str(0))
		}
	case "zoomIn", "zoomOut", "resetZoom":
		if f.win.Zoom != nil {
			f.win.Zoom(map[string]int{"zoomIn": 1, "zoomOut": -1}[method])
		}
	case "openInNewTab":
		if u, err := url.Parse(str(0)); err == nil && (u.Scheme == "http" || u.Scheme == "https") && f.win.Open != nil {
			f.win.Open(u.String())
		}
	case "getPreferences":
		return f.prefs, true
	case "getPreference":
		return f.prefs[str(0)], true
	case "setWhitelistedShortcuts":
		var keys []struct{ KeyCode, Modifiers int }
		if json.Unmarshal([]byte(str(0)), &keys) == nil {
			f.mu.Lock()
			for _, k := range keys {
				if k.Modifiers != 0 || k.KeyCode >= 112 && k.KeyCode <= 123 { // F1 to F12
					if f.wanted == nil {
						f.wanted = map[int]bool{}
					}
					f.wanted[k.KeyCode|k.Modifiers<<16] = true
				}
			}
			f.mu.Unlock()
		}
	case "setPreference":
		f.prefer(str(0), str(1), false)
	case "removePreference":
		f.prefer(str(0), "", true)
	case "clearPreferences":
		for name := range f.prefs {
			f.prefer(name, "", true)
		}
	case "getSyncInformation":
		return map[string]any{"isSyncActive": false, "arePreferencesSynced": false}, true
	case "getHostConfig":
		// Of Chromium's themes Gomium has the default one, and that for incognito windows.
		config := map[string]any{"isOffTheRecord": f.win.OffRecord, "userColorSource": "baseline-default",
			"devToolsAdsPanel": map[string]any{"enabled": true}, "deviceBoundSessionsDebugging": map[string]any{"enabled": true},
			"devToolsAnimationStylesInStylesTab": map[string]any{"enabled": true},
			"devToolsFlexibleLayout":             map[string]any{"verticalDrawerEnabled": true}, "devToolsJpegXlImageFormat": map[string]any{"enabled": f.jxl},
			"devToolsComments": map[string]any{"enabled": true}, "caretBlinkInterval": 530}
		f.putFlags(config)
		return config, true
	case "setChromeFlag":
		f.setFlag(str(0), yes(1))
	case "requestRestart":
		if f.win.Restart != nil {
			f.win.Restart()
		}
	case "requestFileSystems":
		f.loadFolders()
	case "addFileSystem":
		f.addFolder(str(0))
	case "removeFileSystem":
		f.removeFolder(str(0))
	case "indexPath":
		f.index(num(0), str(1), str(2))
	case "searchInPath":
		f.search(num(0), str(1), str(2))
	case "loadNetworkResource":
		return f.resource(str(0)), true
	case "save":
		f.save(str(0), str(1), yes(2), yes(3))
	case "append":
		if address := str(0); f.win.Append != nil {
			f.win.Append(address, []byte(str(1)), func() { f.tell("appendedToURL", address) })
		}
	case "close":
		if f.win.SaveEnd != nil {
			f.win.SaveEnd(str(0))
		}
	case "showCertificateViewer":
		var chain [][]byte
		if json.Unmarshal([]byte(str(0)), &chain) == nil && len(chain) > 0 && f.win.Certificates != nil {
			f.win.Certificates(chain)
		}
	case "canShowSurvey":
		return map[string]any{"canShowSurvey": false}, true
	}
	return nil, false
}

// resource is loadNetworkResource, for the frontend's own files. Source maps of
// sites come through the page (Network.loadNetworkResource).
func (f *Frontend) resource(address string) any {
	if u, err := url.Parse(address); err == nil {
		if res := bundle(u); res != nil {
			return map[string]any{"statusCode": res.StatusCode}
		}
	}
	return map[string]any{"statusCode": 404, "netError": -300, "netErrorName": "net::ERR_INVALID_URL", "urlValid": false}
}

func (f *Frontend) save(address, text string, ask, coded bool) {
	if f.win.Save == nil {
		f.tell("canceledSaveURL", address)
		return
	}
	data := []byte(text)
	if coded {
		var b []byte
		if err := json.Unmarshal([]byte(`"`+text+`"`), &b); err != nil {
			f.tell("canceledSaveURL", address)
			return
		}
		data = b
	}
	f.win.Save(address, data, ask, func(path string) {
		if path == "" {
			f.tell("canceledSaveURL", address)
		} else {
			f.tell("savedURL", address, path)
		}
	})
}

func (f *Frontend) prefer(name, value string, gone bool) {
	was, had := f.prefs[name]
	if gone {
		delete(f.prefs, name)
	} else {
		f.prefs[name] = value
	}
	if f.store == nil || had == !gone && was == value {
		return
	}
	var err error
	if ctx := context.Background(); gone {
		err = f.kept().Delete(ctx, name)
	} else {
		err = f.kept().Put(ctx, name, value)
	}
	if err != nil {
		log.Printf("devtools: preference %s: %v", name, err)
	}
}
