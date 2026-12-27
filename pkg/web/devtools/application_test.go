package devtools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
)

// protocol talks to a session as the frontend does.
type protocol struct {
	t   *testing.T
	b   *tab
	s   *Session
	got chan string
	id  int
}

func connect(t *testing.T, b *tab) *protocol {
	c := &protocol{t: t, b: b, got: make(chan string, 1000)}
	c.s = NewSession(b, func(m []byte) { c.got <- string(m) })
	t.Cleanup(c.s.Close)
	return c
}

// ask sends a command and returns its answer: the result or the error's message; and
// the events that came before, by lines.
func (c *protocol) ask(method, params string) (answer, events string) {
	c.t.Helper()
	c.id++
	b, _ := json.Marshal(map[string]any{"id": c.id, "method": method, "params": json.RawMessage(params)})
	c.s.Receive(b)
	var l []string
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		c.b.tick()
		for len(c.got) > 0 {
			var m struct {
				ID     int
				Method string
				Params json.RawMessage
				Result json.RawMessage
				Error  *Error
			}
			if err := json.Unmarshal([]byte(<-c.got), &m); err != nil {
				c.t.Fatal(err)
			}
			switch {
			case m.ID == 0:
				l = append(l, m.Method+" "+string(m.Params))
			case m.Error != nil:
				return m.Error.Message, strings.Join(l, "\n")
			default:
				return string(m.Result), strings.Join(l, "\n")
			}
		}
	}
	c.t.Fatalf("no answer to %s", method)
	return "", ""
}

func (c *protocol) want(method, params, want string) {
	c.t.Helper()
	if got, _ := c.ask(method, params); got != want {
		c.t.Errorf("%s %s\n got %s\nwant %s", method, params, got, want)
	}
}

// run runs a script in the page.
func (c *protocol) run(script string) string {
	c.t.Helper()
	s, _, err := c.b.page.Runtime.EvalText(script, "test")
	if err != nil {
		c.t.Fatal(err)
	}
	return s
}

// The table of cookies. The texts of errors are those of Chromium 162.
func TestCookies(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/" {
			w.Header().Add("Set-Cookie", "a=1; HttpOnly; SameSite=Strict; Priority=High")
			w.Header().Add("Set-Cookie", "b=22; Path=/deep")
		}
	}))
	defer s.Close()
	b := newTab(t, "")
	b.fetcher.SetCookieJar(cookies.NewCookieJar())
	b.Navigate(s.URL + "/")
	c := connect(t, b)
	port := s.URL[strings.LastIndex(s.URL, ":")+1:]
	a := `{"name":"a","value":"1","domain":"127.0.0.1","path":"/","expires":-1,"size":2,"httpOnly":true,"secure":false,"session":true,"sameSite":"Strict","priority":"High","sourceScheme":"NonSecure","sourcePort":` + port + `}`
	deep := `{"name":"b","value":"22","domain":"127.0.0.1","path":"/deep","expires":-1,"size":3,"httpOnly":false,"secure":false,"session":true,"priority":"Medium","sourceScheme":"NonSecure","sourcePort":` + port + `}`
	c.want("Network.getCookies", `{}`, `{"cookies":[`+a+`]}`)
	c.want("Network.getCookies", `{"urls":["`+s.URL+`/deep/x","`+s.URL+`/"]}`, `{"cookies":[`+a+`,`+deep+`]}`)
	c.want("Storage.getCookies", `{}`, `{"cookies":[`+a+`,`+deep+`]}`)

	// Edited as the table does: also what no page may.
	c.want("Network.setCookie", `{"name":"a","value":"new","url":"`+s.URL+`/","domain":"","path":"/","secure":false,"httpOnly":true,"sameSite":"Lax","expires":4000000000,"priority":"Low"}`, `{"success":true}`)
	c.want("Network.getCookies", `{}`, `{"cookies":[{"name":"a","value":"new","domain":"127.0.0.1","path":"/","expires":`+c.expires()+`,"size":4,"httpOnly":true,"secure":false,"session":false,"sameSite":"Lax","priority":"Low","sourceScheme":"NonSecure","sourcePort":80}]}`)
	c.want("Network.setCookie", `{"name":"n","value":"1","url":"`+s.URL+`/","sameSite":"None"}`, `{"success":false}`)
	c.want("Network.setCookie", `{"name":"n","value":"1"}`, "At least one of the url or domain needs to be specified")
	c.want("Network.setCookie", `{"name":"n;","value":"1","domain":"a.test"}`, "Sanitizing cookie failed")
	c.want("Network.setCookie", `{"name":"n","value":"1","url":"ftp://a.test/"}`, "URL must have scheme http or https")
	c.want("Network.setCookie", `{"name":"p","value":"1","domain":".a.test","path":"/","secure":true,"sameSite":"None","partitionKey":{"topLevelSite":"https://b.test","hasCrossSiteAncestor":true}}`, `{"success":true}`)
	c.want("Network.getCookies", `{"urls":["https://x.a.test/"]}`, `{"cookies":[]}`)
	if got, _ := c.ask("Network.getAllCookies", `{}`); !strings.Contains(got, `"domain":".a.test"`) || !strings.Contains(got, `"sourceScheme":"Secure","sourcePort":443,"partitionKey":{"topLevelSite":"https://b.test","hasCrossSiteAncestor":true}`) {
		t.Errorf("all: %s", got)
	}
	c.want("Network.deleteCookies", `{"name":"p","domain":".a.test","path":"/"}`, `{}`)
	if n := b.fetcher.Cookies.Count(); n != 3 {
		t.Errorf("%d cookies: one of another partition is gone", n)
	}
	c.want("Network.deleteCookies", `{"name":"p","domain":".a.test","path":"/","partitionKey":{"topLevelSite":"https://b.test","hasCrossSiteAncestor":true}}`, `{}`)
	c.want("Network.deleteCookies", `{"name":"b","url":"`+s.URL+`/"}`, `{}`)
	if n := b.fetcher.Cookies.Count(); n != 1 {
		t.Errorf("%d cookies", n)
	}
	c.want("Storage.clearCookies", `{}`, `{}`)
	c.want("Network.getAllCookies", `{}`, `{"cookies":[]}`)
}

// expires is when the jar lets a cookie of the far future end: after 400 days.
func (c *protocol) expires() string {
	for _, k := range c.b.fetcher.Cookies.All() {
		if k.Name == "a" {
			b, _ := json.Marshal(shownCookie(k).Expires)
			return string(b)
		}
	}
	return "none"
}

func TestDOMStorage(t *testing.T) {
	at := site(t, map[string]string{"/": `<script>localStorage.setItem("b", "2"); localStorage.a = "1"; sessionStorage.s = "x";
		heard = []; onstorage = (e) => heard.push([e.key, e.oldValue, e.newValue, e.storageArea === localStorage].join());</script>`})
	b := newTab(t, "")
	b.bus = content.NewBroadcastBus()
	b.Navigate(at + "/")
	c := connect(t, b)
	c.want("Storage.getStorageKey", `{"frameId":"`+c.s.FrameID()+`"}`, `{"storageKey":"`+at+`/"}`)
	c.want("Storage.getStorageKey", `{"frameId":"x"}`, "Frame tree node for given frame not found")
	local := `{"securityOrigin":"` + at + `","storageKey":"` + at + `/","isLocalStorage":true}`
	session := strings.Replace(local, "true", "false", 1)
	c.want("DOMStorage.getDOMStorageItems", `{"storageId":`+local+`}`, `{"entries":[["a","1"],["b","2"]]}`)
	c.want("DOMStorage.getDOMStorageItems", `{"storageId":`+session+`}`, `{"entries":[["s","x"]]}`)
	c.want("DOMStorage.getDOMStorageItems", `{"storageId":{"storageKey":"https://a.test/","isLocalStorage":true}}`, "Frame not found for the given storage id")

	c.want("DOMStorage.enable", `{}`, `{}`)
	c.run(`localStorage.a = "3"; localStorage.a = "3"; localStorage.c = "4"; delete localStorage.b; delete localStorage.b; sessionStorage.clear(); sessionStorage.clear()`)
	_, events := c.ask("DOMStorage.enable", `{}`)
	want := []string{
		`DOMStorage.domStorageItemUpdated {"key":"a","newValue":"3","oldValue":"1","storageId":` + local + `}`,
		`DOMStorage.domStorageItemAdded {"key":"c","newValue":"4","storageId":` + local + `}`,
		`DOMStorage.domStorageItemRemoved {"key":"b","storageId":` + local + `}`,
		`DOMStorage.domStorageItemsCleared {"storageId":` + session + `}`,
	}
	if events != strings.Join(want, "\n") {
		t.Errorf("events\n%s\nwant\n%s", events, strings.Join(want, "\n"))
	}

	// Edited: the page reads it and hears of it.
	c.want("DOMStorage.setDOMStorageItem", `{"storageId":`+local+`,"key":"a","value":"5"}`, `{}`)
	c.want("DOMStorage.removeDOMStorageItem", `{"storageId":`+local+`,"key":"c"}`, `{}`)
	c.want("DOMStorage.setDOMStorageItem", `{"storageId":`+session+`,"key":"t","value":"6"}`, `{}`)
	if got := c.run(`JSON.stringify(localStorage) + sessionStorage.t + " " + heard.join(" ")`); got != `{"a":"5"}6 a,3,5,true c,4,,true t,,6,false` {
		t.Errorf("the page has %s", got)
	}
	c.want("DOMStorage.clear", `{"storageId":`+local+`}`, `{}`)
	c.want("DOMStorage.getDOMStorageItems", `{"storageId":`+local+`}`, `{"entries":[]}`)
	c.want("DOMStorage.disable", `{}`, `{}`)
	c.run(`localStorage.z = 1`)
	if _, events := c.ask("DOMStorage.disable", `{}`); events != "" {
		t.Errorf("after disable: %s", events)
	}
}

// TestApplicationPanel opens the panel in the frontend and goes to the tables.
func TestApplicationPanel(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sw.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(`onactivate = (e) => e.waitUntil(clients.claim()); onfetch = () => {};`))
			return
		}
		if r.URL.Path == "/m.json" {
			_, _ = w.Write([]byte(`{"name": "Jam Jars", "short_name": "Jars", "description": "Keeps jam", "start_url": "/?app", "display": "standalone", "theme_color": "#803020", "background_color": "linen", "orientation": "sideways",
"icons": [{"src": "/icon.png", "sizes": "144x144", "type": "image/png"}],
"shortcuts": [{"name": "New jar", "url": "/new"}],
"protocol_handlers": [{"protocol": "web+jam", "url": "/open?%s"}],
"display_override": ["window-controls-overlay"]}`))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Add("Set-Cookie", "biscuit=crumbs; HttpOnly; SameSite=Strict")
		_, _ = w.Write([]byte(`<title>One</title><link rel=manifest href=/m.json><script type=speculationrules>{"prefetch":[{"urls":["/early"]}]}</script><script>navigator.serviceWorker.register("/sw.js"); localStorage.setItem("shelf", "books"); indexedDB.open("cupboard", 2).onupgradeneeded = (e) => e.target.result.createObjectStore("jars", { autoIncrement: true }).createIndex("by lid", "lid").objectStore.put({ lid: "tin", fruit: ["plum", "pear"] }); caches.open("pantry").then((c) => c.put("/jam", new Response("plum", { headers: { "X-Lid": "red" } })))</script>`))
	}))
	defer s.Close()
	b := newTab(t, "")
	b.bus = content.NewBroadcastBus()
	b.fetcher.SetCookieJar(cookies.NewCookieJar())
	b.Navigate(s.URL + "/")
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher, AsyncImages: true}, b, Window{}, "resources")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	text := func() string {
		s, _, err := f.Page.Runtime.EvalText(deepText, "test")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	until := func(what string) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !strings.Contains(text(), what); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				shot(t, f.Page, "application-failed")
				t.Fatalf("no %q in\n%s", what, text())
			}
			b.tick()
			f.Page.Tick()
		}
	}
	// open shows an item of the tree, found by its text. One under another is looked for
	// there: each kind of storage has an item with the page's address.
	open := func(under, name, key string) {
		t.Helper()
		until(name)
		script := `(() => { const find = (n, name) => { if (n.shadowRoot) { const r = find(n.shadowRoot, name); if (r) return r; }
			if (n.tagName === "LI" && n.textContent.trim().startsWith(name)) return n;
			for (const c of n.children || []) { const r = find(c, name); if (r) return r; } return null; };
			const under = ` + strconv.Quote(under) + `;
			const parent = under && find(document.body, under); if (under && !parent?.nextElementSibling) return "none";
			const li = find(under ? parent.nextElementSibling : document.body, ` + strconv.Quote(name) + `); if (!li) return "none";
			li.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, cancelable: true, detail: 1 })); li.focus();
			li.dispatchEvent(new KeyboardEvent("keydown", { key: ` + "`" + key + "`" + `, bubbles: true, cancelable: true })); return "opened"; })()`
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(2 * time.Millisecond) {
			got, _, err := f.Page.Runtime.EvalText(script, "test")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(got, "opened") {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("no %q under %q in\n%s", name, under, text())
			}
			b.tick()
			f.Page.Tick()
		}
	}
	open("", "Manifest", "Enter")
	until("Jam Jars")
	until("unknown 'orientation' value ignored.")
	until("New jar")
	until("web+jam")
	shot(t, f.Page, "application-manifest")
	open("", "Service workers", "Enter")
	until("activated and is running")
	until("Periodic sync")
	shot(t, f.Page, "application-workers")
	open("", "Ads", "Enter")
	until("Viewport ad density")
	until("Highlight ad-related resources")
	shot(t, f.Page, "application-ads")
	open("", "Device bound sessions", "ArrowRight")
	open("", "Speculative loads", "Enter")
	until("Speculations initiated by this page")
	shot(t, f.Page, "application-speculative")
	open("Speculative loads", "Rules", "Enter")
	until("1 ready")
	shot(t, f.Page, "application-rules")
	open("Speculative loads", "Speculations", "Enter")
	until("/early")
	until("Ready")
	shot(t, f.Page, "application-speculations")
	open("", "Storage", "Enter")
	until("storage quota")
	until("Clear selected")
	shot(t, f.Page, "application-storage")
	open("", "Cookies", "ArrowRight")
	open("Cookies", s.URL, "Enter")
	until("biscuit")
	shot(t, f.Page, "application-cookies")
	open("", "Local storage", "ArrowRight")
	open("Local storage", s.URL, "Enter")
	until("books")
	if _, _, err := b.page.Runtime.EvalText(`localStorage.setItem("lid", "on the jar")`, "test"); err != nil {
		t.Fatal(err)
	}
	until("on the jar")
	shot(t, f.Page, "application-tree")
	open("", "IndexedDB", "ArrowRight")
	open("IndexedDB", "cupboard", "ArrowRight")
	open("IndexedDB", "jars", "ArrowRight")
	until("by lid")
	open("IndexedDB", "cupboard", "Enter")
	until("Object stores")
	shot(t, f.Page, "application-databases")
	open("IndexedDB", "jars", "Enter")
	until("Total entries: 1")
	until("fruit")
	shot(t, f.Page, "application-entries")
	open("IndexedDB", "by lid", "Enter")
	until(`"tin"`)
	shot(t, f.Page, "application-index")
	open("", "Cache storage", "ArrowRight")
	open("Cache storage", "pantry", "Enter")
	until("/jam")
	until("Total entries")
	shot(t, f.Page, "application-caches")
}
