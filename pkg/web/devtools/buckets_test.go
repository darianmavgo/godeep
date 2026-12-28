package devtools

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The buckets of a site, what is in them and its files, as Chromium 162 tells of them.
func TestSiteBuckets(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>t</title><iframe sandbox srcdoc="x"></iframe><script>
var state = "";
const write = async (dir, name, text) => { const w = await (await dir.getFileHandle(name, { create: true })).createWritable(); await w.write(text); await w.close(); };
const open = async () => {
  const b = await navigator.storageBuckets.open("one", { quota: 5000 });
  await new Promise((yes) => { const r = b.indexedDB.open("in", 1); r.onupgradeneeded = () => r.result.createObjectStore("s"); r.onsuccess = () => { r.result.close(); yes(); }; });
  await (await b.caches.open("c")).put("/kept", new Response("kept"));
  const dir = await b.getDirectory();
  await write(await dir.getDirectoryHandle("d", { create: true }), "a.txt", "four");
  await write(await navigator.storage.getDirectory(), "plain.txt", "12345");
  state = "done";
};
</script>`))
	}))
	defer s.Close()
	b := newTab(t, "")
	b.Navigate(s.URL + "/")
	c := connect(t, b)
	wait := func(why string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %s", why)
			}
			b.tick()
		}
	}
	key := `"storageKey":"` + s.URL + `/"`
	told := func(event string) func() bool {
		all := ""
		return func() bool {
			_, events := c.ask("Runtime.evaluate", `{"expression":"1"}`)
			all += events
			return strings.Contains(all, event)
		}
	}
	numbers := regexp.MustCompile(`"(id|bucketId)":"\d+"|"(responseTime|lastModified)":[\d.]+`)
	ask := func(method, params, want string) {
		t.Helper()
		got, _ := c.ask(method, params)
		got = strings.ReplaceAll(numbers.ReplaceAllString(got, `"$1$2":N`), s.URL, "S")
		if !strings.Contains(got, want) {
			t.Errorf("%s %s\n gave %s\n want %s", method, params, got, want)
		}
	}
	wait("page", func() bool { return c.run("typeof open + document.readyState") == "functioncomplete" })
	c.want("Storage.setStorageBucketTracking", `{`+key+`,"enable":true}`, "{}")
	c.run(`open().catch((e) => { state = String(e); })`)
	wait("state", func() bool { return c.run("state") != "" })
	if got := c.run("state"); got != "done" {
		t.Fatal(got)
	}
	wait("bucket", told(`"name":"one"`))

	one := `{"storageBucket":{` + key + `,"name":"one"}`
	ask("IndexedDB.requestDatabaseNames", one+`}`, `{"databaseNames":["in"]}`)
	ask("IndexedDB.requestDatabaseNames", `{`+key+`}`, `{"databaseNames":[]}`)
	ask("IndexedDB.requestDatabaseNames", `{"storageBucket":{`+key+`,"name":"two"}}`, "Couldn't retrieve bucket")
	ask("CacheStorage.requestCacheNames", one+`}`, `"cacheId":"S/|one|c"`)
	ask("CacheStorage.requestCacheNames", `{`+key+`}`, `{"caches":[]}`)
	ask("CacheStorage.requestEntries", `{"cacheId":"`+s.URL+`/|one|c","skipCount":0,"pageSize":9}`, `"returnCount":1`)
	at := func(rest string) string { return `{"bucketFileSystemLocator":{` + key + rest + `}}` }
	ask("FileSystem.getDirectory", at(`,"bucketName":"one","pathComponents":[]`), `{"directory":{"name":"","nestedDirectories":["d"],"nestedFiles":[]}}`)
	ask("FileSystem.getDirectory", at(`,"bucketName":"one","pathComponents":["d"]`), `{"directory":{"name":"d","nestedDirectories":[],"nestedFiles":[{"name":"a.txt","lastModified":N,"size":4,"type":"text/plain"}]}}`)
	ask("FileSystem.getDirectory", at(`,"pathComponents":[]`), `"nestedDirectories":[],"nestedFiles":[{"name":"plain.txt"`)
	ask("FileSystem.getDirectory", at(`,"bucketName":"two","pathComponents":[]`), "Storage Bucket not found.")
	ask("Storage.getStorageKey", `{}`, "Target is not a supported worker type for storage inspection.")

	c.want("Storage.deleteStorageBucket", `{"bucket":{`+key+`}}`, "Can't delete the default bucket.")
	if got, events := c.ask("Storage.deleteStorageBucket", `{"bucket":{`+key+`,"name":"one"}}`); got != "{}" || !strings.Contains(events, "Storage.storageBucketDeleted") {
		wait("end of the bucket", told("Storage.storageBucketDeleted"))
	}
	ask("IndexedDB.requestDatabaseNames", one+`}`, "Couldn't retrieve bucket")
	ask("FileSystem.getDirectory", at(`,"pathComponents":[]`), `"plain.txt"`)
}
