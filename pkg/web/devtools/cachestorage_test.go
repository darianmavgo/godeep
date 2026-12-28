package devtools

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// Caches, their entries and deleting. The texts of errors are those of Chromium 162
// (inspector_cache_storage_agent.cc).
func TestCacheStorage(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><title>t</title><script>
var state = "";
const fill = async () => {
  const c = await caches.open("jars"), put = (u, text, init, headers) => c.put(new Request(u, { headers }), new Response(text, init));
  await put("/b?x#y", "plum", { status: 201, statusText: "Made", headers: { "X-Lid": "red" } });
  await put("/a/Deep", "fig", { headers: { Vary: "X-Who" } }, { "X-Who": "me" });
  await put("/none", null);
  await caches.open("empty");
  state = "ready";
};
fill().catch((e) => state = "failed: " + e);
</script>`})
	b := newTab(t, at)
	c := connect(t, b)
	for end := time.Now().Add(20 * time.Second); c.run("state") == "" && time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.tick()
	}
	if got := c.run("state"); got != "ready" {
		t.Fatal(got)
	}
	key := at + "/"
	cache := func(name string) string {
		return `{"cacheId":"` + key + `|` + name + `","cacheName":"` + name + `","securityOrigin":"` + at + `","storageKey":"` + key + `"}`
	}
	jars := `{"cacheId":"` + key + `|jars"`
	c.want("Storage.trackCacheStorageForStorageKey", `{"storageKey":"`+key+`"}`, "{}")
	c.want("CacheStorage.requestCacheNames", `{}`, "At least and at most one of security_origin, storage_key, storage_bucket must be specified")
	c.want("CacheStorage.requestCacheNames", `{"storageKey":"https://a.test/"}`, "No frame found for given storage key")
	c.want("CacheStorage.requestCacheNames", `{"storageKey":"what"}`, "Not able to deserialize storage key")
	c.want("CacheStorage.requestCacheNames", `{"securityOrigin":"http://a.test"}`, `{"caches":[]}`)
	c.want("CacheStorage.requestCacheNames", `{"securityOrigin":"`+at+`"}`, `{"caches":[`+cache("jars")+`,`+cache("empty")+`]}`)
	c.want("CacheStorage.requestEntries", `{"cacheId":"jars"}`, "Invalid cache id")
	c.want("CacheStorage.requestEntries", jars+`,"skipCount":-1}`, "skipCount must be non-negative")

	when := regexp.MustCompile(`"responseTime":[1-9][0-9.]+`)
	entries := func(more string) string {
		got, _ := c.ask("CacheStorage.requestEntries", jars+more+`}`)
		return when.ReplaceAllString(strings.ReplaceAll(got, at, ""), `"responseTime":0`)
	}
	deep := `{"requestHeaders":[{"name":"x-who","value":"me"}],"requestMethod":"GET","requestURL":"/a/Deep","responseHeaders":[{"name":"content-type","value":"text/plain;charset=UTF-8"},{"name":"vary","value":"X-Who"}],"responseStatus":200,"responseStatusText":"","responseTime":0,"responseType":"default"}`
	plum := `{"requestHeaders":[],"requestMethod":"GET","requestURL":"/b?x#y","responseHeaders":[{"name":"content-type","value":"text/plain;charset=UTF-8"},{"name":"x-lid","value":"red"}],"responseStatus":201,"responseStatusText":"Made","responseTime":0,"responseType":"default"}`
	bare := `{"requestHeaders":[],"requestMethod":"GET","requestURL":"/none","responseHeaders":[],"responseStatus":200,"responseStatusText":"","responseTime":0,"responseType":"default"}`
	for more, want := range map[string]string{
		``:                              deep + `,` + plum + `,` + bare + `],"returnCount":3}`,
		`,"skipCount":1,"pageSize":1`:   plum + `],"returnCount":3}`,
		`,"pathFilter":"dEEp"`:          deep + `],"returnCount":1}`,
		`,"skipCount":9,"pageSize":100`: `],"returnCount":3}`,
	} {
		if got := entries(more); got != `{"cacheDataEntries":[`+want {
			t.Errorf("entries%s\n got %s\nwant %s", more, got, want)
		}
	}
	c.want("CacheStorage.requestCachedResponse", jars+`,"requestURL":"`+at+`/b?x","requestHeaders":[]}`, `{"response":{"body":"cGx1bQ=="}}`)
	c.want("CacheStorage.requestCachedResponse", jars+`,"requestURL":"`+at+`/none","requestHeaders":[]}`, `{"response":{"body":""}}`)
	c.want("CacheStorage.requestCachedResponse", jars+`,"requestURL":"`+at+`/a/Deep","requestHeaders":[]}`, "Unable to read cached response: not found.")
	c.want("CacheStorage.requestCachedResponse", jars+`,"requestURL":"`+at+`/a/Deep","requestHeaders":[{"name":"X-Who","value":"me"}]}`, `{"response":{"body":"Zmln"}}`)

	c.want("CacheStorage.deleteEntry", jars+`,"request":"`+at+`/a/Deep"}`, "Error deleting cache entry: not found.")
	if got, events := c.ask("CacheStorage.deleteEntry", jars+`,"request":"`+at+`/b?x"}`); got != "{}" || !strings.Contains(events, `Storage.cacheStorageContentUpdated {"bucketId":"1","cacheName":"jars","origin":"`+at+`","storageKey":"`+key+`"}`) {
		t.Errorf("deleted: %s, %s", got, events)
	}
	if got, events := c.ask("CacheStorage.deleteCache", jars+`}`); got != "{}" || !strings.Contains(events, `Storage.cacheStorageListUpdated {"bucketId":"1","origin":"`+at+`","storageKey":"`+key+`"}`) {
		t.Errorf("deleted: %s, %s", got, events)
	}
	c.want("CacheStorage.deleteCache", jars+`}`, "Error requesting cache names: not found.")
	c.want("CacheStorage.requestCacheNames", `{"storageKey":"`+key+`"}`, `{"caches":[`+cache("empty")+`]}`)
}

// A tab that is loaded again has no page for a while.
func TestCacheEventsAfterReload(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><title>One</title>`})
	b := newTab(t, at+"/")
	c := connect(t, b)
	c.want("Storage.trackCacheStorageForStorageKey", `{"storageKey":"`+at+`/"}`, "{}")
	c.s.Goes(nil)
	c.s.Goes(b.page)
	_, events := c.ask("Runtime.evaluate", `{"awaitPromise":true,"expression":"caches.open('pages').then((c) => c.put('/added', new Response('new')))"}`)
	if !strings.Contains(events, "Storage.cacheStorageListUpdated ") || !strings.Contains(events, `Storage.cacheStorageContentUpdated {"bucketId":"1","cacheName":"pages"`) {
		t.Errorf("told %q", events)
	}
}
