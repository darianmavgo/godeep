package content

import (
	"net/http"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

func TestKeyOfBucket(t *testing.T) {
	for _, key := range []string{"https://a.test", "https://a.test^https://b.test"} {
		in := inBucket(key, "one")
		if site, name := cutBucket(in); site != key || name != "one" {
			t.Errorf("%s: %q %q", in, site, name)
		}
		if got := OwnKey(SerializedKey(in)); got != key {
			t.Errorf("%s is told as %s", in, got)
		}
		if site, name := cutBucket(key); site != key || name != "" {
			t.Errorf("%s: %q %q", key, site, name)
		}
	}
}

// Each bucket has databases, caches and files of its own, and they go with it.
func TestStorageBuckets(t *testing.T) {
	got := outOf(t, `
		const out = [], no = (p) => p.then(() => "ok", (e) => e.name + ": " + e.message), all = navigator.storageBuckets;
		const put = (from, v) => new Promise((ok, bad) => {
			const r = from.open("d");
			r.onerror = () => bad(r.error);
			r.onupgradeneeded = () => r.result.createObjectStore("s");
			r.onsuccess = () => {
				const t = r.result.transaction("s", "readwrite"), s = t.objectStore("s"), had = s.get("k");
				if (v) s.put(v, "k");
				t.oncomplete = () => { r.result.close(); ok(had.result); };
			};
		});
		const one = await all.open("one"), two = await all.open("two", { quota: 5000, expires: Date.now() + 1e6, persisted: true });
		out.push(String(all), String(one), one.name, one.indexedDB === one.indexedDB, one.caches === one.caches, one.indexedDB !== indexedDB);
		await put(indexedDB, "plain"); await put(one.indexedDB, "first");
		out.push(await put(indexedDB), await put(one.indexedDB), await put(two.indexedDB));
		await (await caches.open("c")).put("/x", new Response("plain")); await (await one.caches.open("c")).put("/x", new Response("first"));
		out.push(await (await caches.match("/x")).text(), await (await one.caches.match("/x")).text(), await two.caches.match("/x"), await two.caches.keys());
		const dir = await one.getDirectory(), f = await dir.getFileHandle("f.txt", { create: true });
		const w = await f.createWritable(); await w.write("four"); await w.close();
		const root = await navigator.storage.getDirectory(), names = [];
		for await (const k of root.keys()) names.push(k);
		out.push(JSON.stringify(dir.name), names.length, await root.resolve(f), await dir.resolve(f), await (await f.getFile()).text());
		out.push(await one.persisted(), await one.persist(), await one.expires(), typeof await two.expires(), (await two.estimate()).quota, (await one.estimate()).usage >= 9);
		await one.setExpires(Date.now() + 5e5);
		out.push(typeof await one.expires(), (await all.keys()).join("+"));
		out.push(await no(all.open("A")), await no(all.open("x", { quota: 0 })), await no(all.open("x", { expires: 5 })), await no(all.delete("_")));
		await all.delete("one");
		out.push((await all.keys()).join("+"), await no(one.persisted()), await no(one.getDirectory()));
		const again = await all.open("one");
		out.push(await put(again.indexedDB), (await again.caches.keys()).length, (await (await again.getDirectory()).keys().next()).done, await put(indexedDB));
		return out.join("|");`, http.NotFound)
	want := `[object StorageBucketManager]|[object StorageBucket]|one|true|true|true|plain|first||plain|first|||""|0||f.txt|four|false|false||number|5000|true|number|one+two|` +
		`TypeError: The bucket name 'A' is not a valid name.|TypeError: The bucket's quota cannot equal zero.|TypeError: The bucket expiration is invalid.|TypeError: The bucket name _ is not a valid name.|` +
		`two|UnknownError: Unknown error occurred while getting persisted.|InvalidStateError: An operation that depends on state cached in an interface object was made but the state had changed since it was read from disk.||0|true|plain`
	if got != want {
		t.Errorf("the page got\n%s\nwant\n%s", got, want)
	}
}

// Workers have the buckets of their site, without persist. What is an own name of the
// interfaces is as in Chromium 162.
func TestBucketsInWorker(t *testing.T) {
	got := outOf(t, `
		const names = (C) => Object.getOwnPropertyNames(C.prototype).sort().join();
		const one = await navigator.storageBuckets.open("one");
		const out = [one.constructor === StorageBucket, navigator.storageBuckets instanceof StorageBucketManager, names(StorageBucket), names(StorageBucketManager)];
		await (await one.caches.open("c")).put("/x", new Response("first"));
		const w = new Worker(URL.createObjectURL(new Blob(["(async () => {" +
			"const b = await navigator.storageBuckets.open('one'); await navigator.storageBuckets.open('two');" +
			"postMessage([typeof b.persist, typeof StorageBucket, (await b.caches.keys()).join(), (await navigator.storageBuckets.keys()).join()].join(' '));" +
			"})().catch((e) => postMessage(String(e)))"])));
		out.push(await new Promise((ok) => { w.onmessage = (e) => ok(e.data); w.onerror = (e) => ok(e.message); }));
		out.push((await navigator.storageBuckets.keys()).join());
		return out.join(" ");`, http.NotFound)
	if want := "true true caches,constructor,estimate,expires,getDirectory,indexedDB,name,persist,persisted,setExpires constructor,delete,keys,open undefined function c one,two one,two"; got != want {
		t.Errorf("the page got\n%s\nwant\n%s", got, want)
	}
}

// Buckets are there in another run with what is in them, but for those whose time is over,
// and go when the site's data is cleared.
func TestBucketsKept(t *testing.T) {
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := settings.Open(vol)
	run := func(script string, clear bool) string {
		t.Helper()
		bus := NewBroadcastBus()
		f := fetch.New()
		p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", `<body><p id=out>-</p><script>(async () => {`+script+
			`})().catch((e) => String(e)).then((v) => { document.getElementById("out").textContent = v; });</script>`,
			Options{Fetcher: f, Store: st, Broadcast: bus, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		text := "-"
		for end := time.Now().Add(10 * time.Second); text == "-" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			p.Tick()
			text = p.Doc.ByID("out").TextContent()
		}
		if clear {
			if err := bus.ForgetSite(t.Context(), st, "https://a.test"); err != nil {
				t.Error(err)
			}
		}
		return text
	}
	look := `const all = navigator.storageBuckets, out = [(await all.keys()).join()];
		const b = await all.open("one"), root = await b.getDirectory();
		out.push(typeof await b.expires(), (await b.estimate()).quota === 5000, await (await b.caches.match("/x"))?.text(), (await b.indexedDB.databases()).length);
		for await (const k of root.keys()) out.push(k);
		return out.join(" ");`
	if got := run(`const all = navigator.storageBuckets, b = await all.open("one", { quota: 5000, expires: Date.now() + 1e7 });
		await all.open("old", { expires: Date.now() + 20 });
		await (await b.caches.open("c")).put("/x", new Response("kept"));
		await new Promise((yes) => { const r = b.indexedDB.open("d"); r.onupgradeneeded = () => r.result.createObjectStore("s"); r.onsuccess = () => { r.result.close(); yes(); }; });
		await (await b.getDirectory()).getFileHandle("f", { create: true });
		await new Promise((yes) => setTimeout(yes, 30));
		return "done";`, false); got != "done" {
		t.Fatal(got)
	}
	if got, want := run(look, true), "one number true kept 1 f"; got != want {
		t.Errorf("another run has %q, want %q", got, want)
	}
	if got, want := run(look, false), " object false  0"; got != want {
		t.Errorf("after the clearing there is %q, want %q", got, want)
	}
}
