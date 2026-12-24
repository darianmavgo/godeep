package gomiumgio

import (
	"io"
	"net/http"
	"testing"
)

// The tabs of a window have what a site keeps together: one hears another's
// BroadcastChannel, and a site that asks for its storage to be cleared
// (Clear-Site-Data), also when it answers a navigation, has it cleared for all.
func TestTabsShareASite(t *testing.T) {
	s := newWebSite(t)
	s.page("shop.test/", `<!doctype html><title>first</title><script>
		localStorage.k = sessionStorage.k = "v";
		const db = indexedDB.open("d", 1);
		db.onupgradeneeded = () => db.result.createObjectStore("s");
		db.onsuccess = () => document.title = "ready";
		new BroadcastChannel("c").onmessage = async (e) => {
			if (e.data === "hello") return document.title = "heard hello";
			document.title = ["has", localStorage.getItem("k") ?? "none", localStorage.length, sessionStorage.getItem("k") ?? "none", (await indexedDB.databases()).length].join(" ");
		};
	</script>`)
	s.page("shop.test/second", `<!doctype html><title>second</title><script>new BroadcastChannel("c").postMessage("hello")</script>`)
	s.at("shop.test/out", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Clear-Site-Data", `"storage"`)
		_, _ = io.WriteString(w, `<!doctype html><title>out</title><script>new BroadcastChannel("c").postMessage("look")</script>`)
	})
	b := s.open(t, s.profile(), "https://shop.test/")
	b.title("ready")
	b.win.OpenTab("https://shop.test/second", false)
	b.title("heard hello")
	b.win.OpenTab("https://shop.test/out", false)
	b.title("has none 0 none 0")
}
