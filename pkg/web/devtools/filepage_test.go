package devtools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
)

// All files keep things together, as "file:///". The answers are those of Chromium 162
// for such a page.
func TestFilePageStorage(t *testing.T) {
	dir := t.TempDir()
	write := func(name, markup string) string {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(markup), 0o600); err != nil {
			t.Fatal(err)
		}
		return "file:///" + strings.TrimPrefix(filepath.ToSlash(dir), "/") + "/" + name
	}
	first := write("page.html", `<!doctype html><title>One</title><script>var state = "", other = new BroadcastChannel("q");
other.onmessage = (e) => state = e.origin + " " + e.data;
localStorage.setItem("a", "b"); sessionStorage.setItem("c", "d"); indexedDB.open("cupboard").onsuccess = async (e) => {
	e.target.result.close(); await caches.open("x"); new BroadcastChannel("q").postMessage(await navigator.locks.request("l", () => "got"));
}</script><iframe srcdoc="<script>parent.postMessage(localStorage.getItem('a'), '*')</script>"></iframe>`)
	second := write("other.html", `<!doctype html><title>Two</title>`)
	b := newTab(t, "")
	b.bus = content.NewBroadcastBus()
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	b.store = settings.Open(vol)
	b.fetcher.SetCookieJar(cookies.NewCookieJar())
	b.Navigate(first)
	c := connect(t, b)
	b.shown = c.s.Shows
	var state string
	for end := time.Now().Add(20 * time.Second); state == "" && time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.tick()
		state = c.run("state")
	}
	if state != "null got" {
		t.Errorf("the page has %q", state)
	}
	if got := c.run(`document.querySelector("iframe").contentWindow.localStorage.getItem("a")`); got != "b" {
		t.Errorf("a frame written in the page has %q", got)
	}
	local, session := `{"storageId":{"storageKey":"file:///","isLocalStorage":true}}`, `{"storageId":{"storageKey":"file:///","isLocalStorage":false}}`
	c.want("Storage.getStorageKeyForFrame", `{"frameId":"`+c.s.FrameID()+`"}`, `{"storageKey":"file:///"}`)
	if got, _ := c.ask("Page.getFrameTree", `{}`); !strings.Contains(got, `"securityOrigin":"file://"`) {
		t.Errorf("the frame is %s", got)
	}
	c.want("DOMStorage.getDOMStorageItems", local, `{"entries":[["a","b"]]}`)
	c.want("DOMStorage.getDOMStorageItems", session, `{"entries":[["c","d"]]}`)
	c.want("DOMStorage.getDOMStorageItems", `{"storageId":{"securityOrigin":"file://","isLocalStorage":true}}`, `{"entries":[["a","b"]]}`)
	c.want("IndexedDB.requestDatabaseNames", `{"securityOrigin":"file://"}`, `{"databaseNames":["cupboard"]}`)
	c.want("CacheStorage.requestCacheNames", `{"storageKey":"file:///"}`, `{"caches":[{"cacheId":"file:///|x","cacheName":"x","securityOrigin":"file://","storageKey":"file:///"}]}`)
	if got, _ := c.ask("Storage.getUsageAndQuota", `{"origin":"file:///C:/a.html"}`); !strings.Contains(got, `"overrideActive":false`) {
		t.Errorf("usage: %s", got)
	}
	b.Navigate(second)
	c.want("IndexedDB.requestDatabaseNames", `{"storageKey":"file:///"}`, `{"databaseNames":["cupboard"]}`)
	c.want("Storage.clearDataForOrigin", `{"origin":"file://","storageTypes":"local_storage,indexeddb"}`, `{}`)
	c.want("DOMStorage.getDOMStorageItems", local, `{"entries":[]}`)
	c.want("IndexedDB.requestDatabaseNames", `{"storageKey":"file:///"}`, `{"databaseNames":[]}`)
}
