package gomiumgio

import (
	"context"
	_ "embed"
	"encoding/json"
	"maps"
	"net/url"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/devtools"
)

// chrome://inspect is Chromium's own page, with what the browser tells it: the tabs of the
// profile, and the workers and frames of other sites in them.
const (
	InspectURL = "chrome://inspect"
	inspectDo  = InspectURL + "/do" // command, and args, a list in JSON: what chrome.send is given
)

// Copied from Chromium (BSD-style license, The Chromium Authors).
var (
	//go:embed ntp/inspect.html
	inspectHTML string
	//go:embed ntp/inspect.css
	inspectCSS string
	//go:embed ntp/inspect.js
	inspectJS string
)

// inspectBridge is what the page's script has from the browser: chrome.send, assert.js, and
// fromBrowser, which calls functions of the page once it is ready for them.
const inspectBridge = `const assert = (v) => { if (!v) throw new Error("Assertion failed"); };
let inspectReady = false;
const inspectWaits = [];
window.fromBrowser = (name, ...args) => { inspectReady ? window[name](...args) : inspectWaits.push([name, ...args]); };
window.chrome = window.chrome || {};
chrome.send = (command, args) => {
	if (command === "init-ui") {
		inspectReady = true;
		for (const [name, ...args] of inspectWaits.splice(0)) window[name](...args);
	} else if (command !== "set-focus") {
		location.href = "` + inspectDo + `?" + new URLSearchParams({command, args: JSON.stringify(args || [])});
	}
};
`

// inspectPageHTML is the page in one piece. What the browser has nothing for is off: devices,
// tools for Node.js, and the server that Chromium starts from here, for nothing listens in
// Gomium without --remote-debugging-port.
func inspectPageHTML(font string) string {
	js := strings.Replace(inspectJS, "import {assert} from 'chrome://resources/js/assert.js';\n", inspectBridge, 1)
	return strings.NewReplacer(
		`<link rel="stylesheet" href="chrome://resources/css/text_defaults.css">`, "<style>body{font-family:"+font+";font-size:75%}button{font-family:"+font+"}</style>",
		`<link rel="stylesheet" href="inspect.css">`, "<style>"+inspectCSS+"</style>",
		`<script type="module" src="inspect.js"></script>`, "<script>(() => {"+js+"})()</script>",
		`<button id="tcp-discovery-config-open">`, `<button id="tcp-discovery-config-open" disabled>`,
		`class="action node-frontend-action">`, `class="action node-frontend-action" disabled>`,
	).Replace(inspectHTML)
}

func isInspect(at string) bool {
	at, _, _ = strings.Cut(builtInURL(at), "#")
	at, _, _ = strings.Cut(at, "?")
	return strings.TrimSuffix(at, "/") == InspectURL
}

// inspecting is what a tab has told chrome://inspect.
type inspecting struct {
	page *content.Page
	told string
	due  time.Time

	icons map[string]string // of pages, as data
	look  time.Time         // when to look for those that weren't there
}

// inspectPace is how often the page hears of what has come and gone, if anything.
const inspectPace = 200 * time.Millisecond

const iconsPace = 3 * time.Second

// inspectNow tells chrome://inspect what there is.
func (w *Tab) inspectNow(gtx layout.Context) {
	if !isInspect(w.currentURL()) {
		w.inspecting = inspecting{}
		return
	}
	if !w.web.has() {
		return
	}
	in := &w.inspecting
	if gtx.Now.Before(in.due) {
		gtx.Execute(op.InvalidateCmd{At: in.due})
		return
	}
	in.due = gtx.Now.Add(inspectPace)
	gtx.Execute(op.InvalidateCmd{At: in.due})
	if !gtx.Now.Before(in.look) {
		in.look = gtx.Now.Add(iconsPace)
		maps.DeleteFunc(in.icons, func(_, data string) bool { return data == "" })
	}
	js := w.inspectList()
	if js == in.told && in.page != nil && in.page == w.web.page {
		return
	}
	if !w.takeBack(0) || w.web.page == nil {
		return
	}
	p := w.web.page
	if p != in.page {
		in.page = p
		if w.win.incognito() {
			_ = p.Eval(`fromBrowser("showIncognitoWarning")`, "inspect")
		}
	}
	in.told = js
	_ = p.Eval(js, "inspect")
	if p.ConsumeDOMChanged() {
		w.web.dirtyLayout, w.web.dirtyPaint = true, true
	}
}

// inspectItem is what the page has of a target.
type inspectItem struct {
	Source string        `json:"source"`
	ID     string        `json:"id"`
	Type   string        `json:"type"`
	URL    string        `json:"url"`
	Name   string        `json:"name"`
	Icon   string        `json:"faviconUrl"`
	About  string        `json:"description"`
	Within []inspectItem `json:"guests,omitempty"`
}

func (w *Tab) inspectList() string {
	in := &w.inspecting
	if in.icons == nil {
		in.icons = map[string]string{}
	}
	var item func(k devtools.Known) inspectItem
	item = func(k devtools.Known) inspectItem {
		i := inspectItem{Source: "local", ID: k.ID, Type: k.Kind, URL: k.URL, Name: k.Title}
		if k.Kind == "page" && w.opt.Store != nil {
			data, ok := in.icons[k.URL]
			if !ok {
				ctx, cancel := context.WithTimeout(w.ctx, time.Second)
				data = content.NewIcons(w.opt.Store).DataOf(ctx, k.URL)
				cancel()
				in.icons[k.URL] = data
			}
			i.Icon = data
		}
		for _, b := range k.Below {
			i.Within = append(i.Within, item(b))
		}
		return i
	}
	list := []inspectItem{}
	for _, k := range devtools.Inspectable(&w.win.profile.seen, w.win.profile.shared) {
		list = append(list, item(k))
	}
	js, _ := json.Marshal(list)
	return `fromBrowser("populateTargets", "local", ` + string(js) + `)`
}

// inspectDoes does what the page asks for.
func (w *Tab) inspectDoes(q url.Values) {
	var args []string
	if json.Unmarshal([]byte(q.Get("args")), &args) != nil || len(args) < 2 || args[0] != "local" {
		return
	}
	p := w.win.profile
	name, isTab := strings.CutPrefix(args[1], "tab-")
	seat := p.seen.Tab(name)
	var in *content.Inspected
	if seat == nil && !isTab {
		in = devtools.FindInspected(&p.seen, p.shared, name)
	}
	switch what := q.Get("command"); {
	case seat != nil && (what == "inspect" || what == "pause"):
		panel := ""
		if what == "pause" {
			panel = "sources"
		}
		for _, o := range p.having(seat) {
			o.later(func() {
				if i := o.tabOf(seat); i >= 0 {
					seat.Show()
					o.tabs[i].openTools(panel, nil)
				}
			})
		}
	case seat != nil && what == "close":
		seat.Close()
	case in != nil && what == "inspect":
		w.win.inspectWorker(in)
	case in != nil && what == "close":
		in.Stop()
	}
}
