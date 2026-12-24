package content

import (
	"context"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

// idbLoad opens a page that has a function done(text) and a promise for each
// request, and gives what it said.
func idbLoad(t *testing.T, st *settings.Store, body string) string {
	t.Helper()
	p, err := LoadHTMLWithOptions(context.Background(), "https://app.example/", `<!doctype html><p id=o></p><script>
		const done = (s) => { document.getElementById("o").textContent = s; };
		const got = (r) => new Promise((ok, no) => { r.onsuccess = () => ok(r.result); r.onerror = (e) => { e.preventDefault(); no(r.error); }; });
		const open = (name, v, up) => { const r = indexedDB.open(name, v); r.onupgradeneeded = (e) => up && up(r.result, r.transaction, e); return got(r); };
		(async () => {`+body+`})().catch((e) => done("failed: " + e));</script>`, Options{Store: st, Settle: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := p.Doc.ByID("o").TextContent()
	for _, err := range p.JSErrors {
		s += " " + err.Error()
	}
	return s
}

func TestIndexedDB(t *testing.T) {
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := settings.Open(vol)
	ctx := context.Background()
	want := func(name, body, want string) {
		t.Helper()
		if s := idbLoad(t, st, body); s != want {
			t.Errorf("%s: %q, want %q", name, s, want)
		}
	}
	want("indexes and types", `
		const db = await open("people", 3, (db) => {
			const s = db.createObjectStore("p", { keyPath: "id", autoIncrement: true });
			s.createIndex("age", "age"); s.createIndex("tag", "tags", { multiEntry: true });
		});
		const s = db.transaction("p", "readwrite").objectStore("p");
		s.put({ name: "A", age: 30, tags: ["x", "y"], when: new Date(5) }); s.put({ name: "B", age: 4, tags: ["y"], bytes: new Uint8Array([1, 2]) });
		const by = (await got(s.index("age").getAll())).map((r) => r.name), y = await got(s.index("tag").count("y"));
		done(by + " " + y + " " + (await got(s.get(1))).when.getTime() + " " + (await got(s.get(2))).bytes[1]);`, "B,A 2 5 2")
	want("kept for the next page", `
		let up = 0;
		const db = await open("people", undefined, () => up++), names = [];
		await new Promise((ok) => { db.transaction("p").objectStore("p").openCursor(null, "prev").onsuccess = (e) => { const c = e.target.result; if (!c) return ok(); names.push(c.value.name); c.continue(); }; });
		done(up + " " + db.version + " " + names + " " + db.transaction("p").objectStore("p").indexNames.length);`, "0 3 B,A 2")
	want("an aborted transaction", `
		const db = await open("people"), t = db.transaction("p", "readwrite");
		await got(t.objectStore("p").delete(1));
		const over = new Promise((ok) => { t.onabort = ok; }); t.abort(); await over;
		done(String(await got(db.transaction("p").objectStore("p").count())));`, "2")

	// What an older godeep has kept.
	for _, q := range []string{
		`INSERT INTO web_idb_stores(origin, db_name, store_name, key_path, version) VALUES('https://app.example', 'old', 'login', '', 1), ('https://app.example', 'old', 'draft', 'id', 1)`,
		`INSERT INTO web_idb_records(origin, db_name, store_name, key, value) VALUES('https://app.example', 'old', 'login', 'token', '"abc"'), ('https://app.example', 'old', 'login', 'mine', '"old"'),
			('https://app.example', 'old', 'draft', '7', '{"id":7,"text":"hello","to":"Z"}')`,
	} {
		if _, err := st.Query(ctx, q, true); err != nil {
			t.Fatal(err)
		}
	}
	up := `(db, t) => { db.createObjectStore("login").put("new", "mine"); db.createObjectStore("draft", { keyPath: "id" }).createIndex("to", "to"); }`
	want("carried over", `
		const db = await open("old", 9, `+up+`), t = db.transaction(["login", "draft"]);
		done(await got(t.objectStore("login").get("token")) + " " + await got(t.objectStore("login").get("mine")) + " " + (await got(t.objectStore("draft").index("to").get("Z"))).text);`, "abc new hello")
	want("not again after it was deleted", `
		await got(indexedDB.deleteDatabase("old"));
		const db = await open("old", 9, `+up+`);
		done(String(await got(db.transaction("login").objectStore("login").count())));`, "1")
}
