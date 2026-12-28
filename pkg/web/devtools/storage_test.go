package devtools

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// What a site keeps, its quota and clearing it. The texts of errors are those of
// Chromium 162 (storage_handler.cc).
func TestStorageOverview(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Add("Set-Cookie", "a=1")
		_, _ = w.Write([]byte(`<!doctype html><title>t</title><script>
var state = "";
const db = () => new Promise((yes, no) => { const r = indexedDB.open("d", 1); r.onupgradeneeded = () => r.result.createObjectStore("s"); r.onsuccess = () => yes(r.result); r.onerror = () => no(r.error); });
const fill = async () => {
  localStorage.l = "1"; sessionStorage.s = "2";
  const d = await db(), t = d.transaction("s", "readwrite"); t.objectStore("s").put("x".repeat(5000), 1);
  await new Promise((yes) => t.oncomplete = yes); d.close();
  await (await caches.open("c")).put("/kept", new Response("y".repeat(7000)));
};
const look = async () => {
  state = "";
  const e = await navigator.storage.estimate();
  state = [localStorage.l, sessionStorage.s, (await indexedDB.databases()).length, (await caches.keys()).length, document.cookie, e.quota].join(" ");
};
fill().then(look, (e) => state = "failed: " + e);
</script>`))
	}))
	defer s.Close()
	b := newTab(t, "")
	b.fetcher.SetCookieJar(cookies.NewCookieJar())
	b.Navigate(s.URL + "/")
	c := connect(t, b)
	state := func(from string) string {
		t.Helper()
		if from != "" {
			c.run(from)
		}
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			b.tick()
			if s := c.run("state"); s != "" {
				return s
			}
		}
		t.Fatal("the page isn't done")
		return ""
	}
	at := `"origin":"` + s.URL + `"`
	key := `"storageKey":"` + s.URL + `/"`
	if got := state(""); !strings.HasPrefix(got, "1 2 1 1 a=1 ") {
		t.Fatalf("the page has %s", got)
	}

	c.want("Storage.getUsageAndQuota", `{"origin":"nowhere"}`, "nowhere is not a valid URL")
	c.want("Storage.overrideQuotaForOrigin", `{`+at+`,"quotaSize":-1}`, "quotaSize must be non-negative")
	c.want("Storage.clearDataForStorageKey", `{"storageKey":"nowhere","storageTypes":"all"}`, "Unable to deserialize storage key")
	c.want("Storage.clearDataForOrigin", `{`+at+`,"storageTypes":"sweets"}`, "No valid storage type specified")

	used, _ := c.ask("Storage.getUsageAndQuota", `{`+at+`}`)
	if !strings.Contains(used, `"overrideActive":false`) || strings.Contains(used, `"storageType":"indexeddb","usage":0`) || strings.Contains(used, `"storageType":"cache_storage","usage":0`) {
		t.Errorf("usage: %s", used)
	}
	c.want("Storage.overrideQuotaForOrigin", `{`+at+`,"quotaSize":5000000}`, "{}")
	if got, _ := c.ask("Storage.getUsageAndQuota", `{`+at+`}`); !strings.Contains(got, `"overrideActive":true,"quota":5000000`) {
		t.Errorf("with a quota: %s", got)
	}
	if got := state("look()"); !strings.HasPrefix(got, "1 2 1 1 a=1 107374") { // Chromium tells a page 10 GiB above what it uses, whatever the client sets
		t.Errorf("with a quota the page has %s", got)
	}
	c.want("Storage.overrideQuotaForOrigin", `{`+at+`}`, "{}")
	if got, _ := c.ask("Storage.getUsageAndQuota", `{`+at+`}`); !strings.Contains(got, `"overrideActive":false`) {
		t.Errorf("the quota stays: %s", got)
	}

	for _, d := range []struct{ kinds, want string }{
		{"local_storage", " 2 1 1 a=1 "},
		{"indexeddb, cookies", " 2 0 1  "},
		{"cache_storage", " 2 0 0  "},
	} {
		c.want("Storage.clearDataForStorageKey", `{`+key+`,"storageTypes":"`+d.kinds+`"}`, "{}")
		if got := state("look()"); !strings.HasPrefix(got, d.want) {
			t.Errorf("without %s the page has %q, want %q", d.kinds, got, d.want)
		}
	}
	if got, _ := c.ask("Storage.getUsageAndQuota", `{`+at+`}`); !strings.Contains(got, `"usage":0,`) && !strings.HasSuffix(got, `"usage":0}`) {
		t.Errorf("when all is cleared: %s", got)
	}
}
