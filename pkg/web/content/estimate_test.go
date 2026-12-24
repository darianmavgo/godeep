package content

import (
	"testing"
)

func TestStorageEstimate(t *testing.T) {
	p := framed(t, map[string]string{"/": `<!doctype html><script>
var log = [];
(async () => {
  const now = async () => { const e = await navigator.storage.estimate(); log.push(Object.keys(e.usageDetails) + " " + (e.quota - e.usage) / 2 ** 30 + " " + (Object.values(e.usageDetails).reduce((a, b) => a + b, 0) === e.usage)); return e.usageDetails; };
  await now();
  localStorage.x = "y".repeat(1000);
  await now();
  const c = await caches.open("a");
  await c.put("/q", new Response("z".repeat(5000)));
  const one = (await now()).caches;
  await new Promise((r) => { const q = indexedDB.open("d", 1); q.onupgradeneeded = () => q.result.createObjectStore("s").put("w".repeat(20000), 1); q.onsuccess = r; });
  const f = await (await navigator.storage.getDirectory()).getFileHandle("f", { create: true }), w = await f.createWritable();
  await w.write("v".repeat(3000)); await w.close();
  const all = await now();
  log.push(one >= 5000 && one < 6000, all.indexedDB >= 20000 && all.indexedDB < 21000, all.fileSystem);
  await caches.delete("a"); 
  await now();
})().catch((e) => log.push(String(e))).then(() => log.push("end"));
</script><iframe sandbox="allow-scripts" srcdoc="<script>navigator.storage.estimate().catch((e) => parent.postMessage(String(e), '*'))</script>"></iframe><script>onmessage = (e) => { said = e.data; }; said = "";</script>`}, nil)
	until(t, p, "the page", func() bool { return eval(t, p, `log.at(-1)`) == "end" })
	const want = ` 10 true| 10 true|caches 10 true|caches,fileSystem,indexedDB 10 true|true|true|3000|fileSystem,indexedDB 10 true|end`
	if got := eval(t, p, `log.join("|")`); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	until(t, p, "the frame", func() bool {
		return eval(t, p, `said`) == "TypeError: Failed to execute 'estimate' on 'StorageManager': The operation is not supported in this context."
	})
}

// The size of an answer that a page may not read isn't told by what is counted.
func TestOpaqueSize(t *testing.T) {
	entry := func(kind string, size int) *cacheEntry {
		return &cacheEntry{url: "http://a/", meta: `{"r":{"type":"` + kind + `","url":"http://b/"}}`, size: size}
	}
	if a, b := entry("opaque", 10).counted(), entry("opaque", 1000).counted(); a != b {
		t.Errorf("%d and %d for the same address", a, b)
	}
	if n := entry("basic", 10).counted(); n != 10 {
		t.Errorf("a page's own answer of 10 bytes counts %d", n)
	}
}
