package content

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/darianmavgo/chromiumgo/store"
)

func TestSQLiteIndexedDBPersistenceAndObservers(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	// Load 1: create object store, put a record, and verify IntersectionObserver + ResizeObserver fire.
	html1 := `<!doctype html><html><body>
		<div id="target" style="width:120px;height:40px;">hello</div>
		<div id="obs"></div>
		<script>
			const req = indexedDB.open("appdb", 1);
			req.onupgradeneeded = (ev) => {
				ev.target.result.createObjectStore("prefs", { keyPath: "id" });
			};
			req.onsuccess = (ev) => {
				const db = ev.target.result;
				const tx = db.transaction("prefs", "readwrite");
				tx.objectStore("prefs").put({ id: "theme", value: "dark" });
			};
			let ioHit = false, roHit = false;
			new IntersectionObserver((entries) => {
				if (entries.length && entries[0].isIntersecting) ioHit = true;
				document.getElementById("obs").textContent = (ioHit ? "IO" : "") + (roHit ? "RO" : "");
			}).observe(document.getElementById("target"));
			new ResizeObserver((entries) => {
				if (entries.length && entries[0].contentRect.width >= 100) roHit = true;
				document.getElementById("obs").textContent = (ioHit ? "IO" : "") + (roHit ? "RO" : "");
			}).observe(document.getElementById("target"));
		</script>
	</body></html>`
	p1, err := LoadHTMLWithOptions(context.Background(), "https://app.example/", html1, Options{
		ViewportWidth: 800,
		Store:         st,
		Settle:        50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Load 1: %v", err)
	}
	if len(p1.JSErrors) > 0 {
		t.Fatalf("Load 1 JS errors: %v", p1.JSErrors)
	}
	if got := p1.Doc.ByID("obs").TextContent(); got != "IORO" && got != "ROIO" {
		t.Fatalf("expected IntersectionObserver + ResizeObserver to fire, got %q", got)
	}

	// Load 2: fresh page on same origin reads persisted IndexedDB record from SQLite.
	html2 := `<!doctype html><html><body>
		<div id="out"></div>
		<script>
			const req = indexedDB.open("appdb", 1);
			req.onsuccess = (ev) => {
				const db = ev.target.result;
				const getReq = db.transaction("prefs", "readonly").objectStore("prefs").get("theme");
				getReq.onsuccess = (e) => {
					document.getElementById("out").textContent = e.target.result ? e.target.result.value : "missing";
				};
			};
		</script>
	</body></html>`
	p2, err := LoadHTMLWithOptions(context.Background(), "https://app.example/", html2, Options{
		ViewportWidth: 800,
		Store:         st,
		Settle:        50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Load 2: %v", err)
	}
	if len(p2.JSErrors) > 0 {
		t.Fatalf("Load 2 JS errors: %v", p2.JSErrors)
	}
	if got := p2.Doc.ByID("out").TextContent(); got != "dark" {
		t.Fatalf("expected persisted IndexedDB value 'dark', got %q", got)
	}
}
