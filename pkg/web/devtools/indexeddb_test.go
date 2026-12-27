package devtools

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Databases, their stores, and deleting. The texts of errors are those of Chromium 162
// (inspector_indexed_db_agent.cc).
func TestIndexedDB(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><title>t</title><script>
var state = "", ends = 0;
const done = (r) => new Promise((yes, no) => { r.onsuccess = () => yes(r.result); r.onerror = () => no(r.error); });
const open = (name, up) => { const r = indexedDB.open(name, 3); r.onupgradeneeded = () => up(r.result); return done(r); };
const fill = async () => {
  const d = await open("shelf", (d) => {
    const s = d.createObjectStore("books", { keyPath: "id", autoIncrement: true });
    s.createIndex("by title", "title", { unique: true }); s.createIndex("tags", "tags", { multiEntry: true });
    d.createObjectStore("loose"); d.createObjectStore("pairs", { keyPath: ["a", "b"] });
  });
  d.onclose = () => ends++;
  window.d = d;
  const t = d.transaction(["books", "loose"], "readwrite");
  for (const title of ["one", "two", "three"]) t.objectStore("books").put({ title, tags: [title, "all"] });
  for (const k of [-1.5, 0, 7, new Date(5), "", "a", "\u00e9\ud800", "z\u4e00", [1, "x"], [1, ["y"]]]) t.objectStore("loose").put("v", k);
  await new Promise((yes) => t.oncomplete = yes);
};
const look = async () => { state = ""; state = JSON.stringify(await done(d.transaction("loose").objectStore("loose").getAllKeys())); };
fill().then(() => state = "ready", (e) => state = "failed: " + e);
</script>`})
	b := newTab(t, at)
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
	if got := state(""); got != "ready" {
		t.Fatal(got)
	}
	key := `"storageKey":"` + at + `/"`
	bucket := `"storageBucket":{` + key + `}`

	if _, events := c.ask("Storage.setStorageBucketTracking", `{`+key+`,"enable":true}`); !strings.Contains(events, `"id":"1"`) {
		t.Errorf("no bucket: %s", events)
	}
	c.want("Storage.deleteStorageBucket", `{"bucket":{`+key+`}}`, "Can't delete the default bucket.")
	c.want("Storage.trackIndexedDBForStorageKey", `{`+key+`}`, "{}")
	c.want("IndexedDB.enable", `{}`, "{}")
	c.want("IndexedDB.requestDatabaseNames", `{}`, "At least and at most one of security_origin, storage_key, and storage_bucket must be specified.")
	c.want("IndexedDB.requestDatabaseNames", `{"storageKey":"https://a.test/"}`, "No document for given frame found")
	c.want("IndexedDB.requestDatabaseNames", `{`+bucket+`}`, `{"databaseNames":["shelf"]}`)
	c.want("IndexedDB.requestDatabase", `{`+bucket+`,"databaseName":"none"}`, "Aborted upgrade.")
	c.want("IndexedDB.requestDatabaseNames", `{"securityOrigin":"`+at+`"}`, `{"databaseNames":["shelf"]}`)
	c.want("IndexedDB.requestDatabase", `{`+bucket+`,"databaseName":"shelf"}`, `{"databaseWithObjectStores":{"name":"shelf","objectStores":[`+
		`{"autoIncrement":true,"indexes":[{"keyPath":{"string":"title","type":"string"},"multiEntry":false,"name":"by title","unique":true},{"keyPath":{"string":"tags","type":"string"},"multiEntry":true,"name":"tags","unique":false}],"keyPath":{"string":"id","type":"string"},"name":"books"},`+
		`{"autoIncrement":false,"indexes":[],"keyPath":{"type":"null"},"name":"loose"},`+
		`{"autoIncrement":false,"indexes":[],"keyPath":{"array":["a","b"],"type":"array"},"name":"pairs"}],"version":3}}`)
	books := `{` + bucket + `,"databaseName":"shelf","objectStoreName":"books"`
	loose := `{` + bucket + `,"databaseName":"shelf","objectStoreName":"loose"`
	c.want("IndexedDB.getMetadata", books+`}`, `{"entriesCount":3,"keyGeneratorValue":4}`)
	c.want("IndexedDB.getMetadata", `{`+bucket+`,"databaseName":"shelf","objectStoreName":"none"}`, "Could not get transaction")

	c.want("IndexedDB.deleteObjectStoreEntries", loose+`,"keyRange":{"lower":{"type":"what"},"lowerOpen":false,"upperOpen":false}}`, "Can not parse key range")
	for _, d := range []struct{ key, want string }{
		{`{"type":"number","number":-1.5}`, `[0,7,"1970-01-01T00:00:00.005Z","","a","z一","é\ud800",[1,"x"],[1,["y"]]]`},
		{`{"type":"number","number":-0.0}`, `[7,"1970-01-01T00:00:00.005Z","","a","z一","é\ud800",[1,"x"],[1,["y"]]]`},
		{`{"type":"date","date":5}`, `[7,"","a","z一","é\ud800",[1,"x"],[1,["y"]]]`},
		{`{"type":"string","string":""}`, `[7,"a","z一","é\ud800",[1,"x"],[1,["y"]]]`},
		{`{"type":"string","string":"é\ud800"}`, `[7,"a","z一",[1,"x"],[1,["y"]]]`},
		{`{"type":"string","string":"z一"}`, `[7,"a",[1,"x"],[1,["y"]]]`},
		{`{"type":"array","array":[{"type":"number","number":1},{"type":"array","array":[{"type":"string","string":"y"}]}]}`, `[7,"a",[1,"x"]]`},
	} {
		c.want("IndexedDB.deleteObjectStoreEntries", loose+`,"keyRange":{"lower":`+d.key+`,"upper":`+d.key+`,"lowerOpen":false,"upperOpen":false}}`, "{}")
		if got := state("look()"); got != d.want {
			t.Errorf("without %s: %s, want %s", d.key, got, d.want)
		}
	}
	got, events := c.ask("IndexedDB.clearObjectStore", loose+`}`)
	if got != "{}" {
		t.Errorf("clear: %s", got)
	}
	if got := state("look()"); got != "[]" {
		t.Errorf("after clear: %s", got)
	}
	of := `"bucketId":"1",`
	if _, more := c.ask("IndexedDB.enable", `{}`); !strings.Contains(events+more, `Storage.indexedDBContentUpdated {`+of+`"databaseName":"shelf","objectStoreName":"loose","origin":"`+at+`",`+key+`}`) ||
		!strings.Contains(events+more, `Storage.indexedDBListUpdated {`+of+`"origin":"`+at+`",`+key+`}`) {
		t.Errorf("events: %s", events+more)
	}
	c.want("IndexedDB.deleteDatabase", `{`+bucket+`,"databaseName":"shelf"}`, "{}")
	c.want("IndexedDB.requestDatabaseNames", `{`+bucket+`}`, `{"databaseNames":[]}`)
	b.tick()
	if got := c.run("String(ends)"); got != "1" {
		t.Errorf("the page's connection has had %s close events", got)
	}
}

// The entries of stores and indexes, as Chromium 162 told of the same page.
func TestDatabaseEntries(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("testdata/indexeddb/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
	}
	at := site(t, map[string]string{"/": read("page.html")})
	b := newTab(t, at)
	c := connect(t, b)
	for end := time.Now().Add(20 * time.Second); c.run("state") != "ready"; b.tick() {
		if time.Now().After(end) {
			t.Fatal(c.run("state"))
		}
	}
	_, _ = c.ask("Runtime.enable", "{}")
	id := regexp.MustCompile(`"objectId":"[^"]*"`)
	clock := regexp.MustCompile(`\w{3} \w{3} \d\d \d{4} [\d:]+ GMT[-+]\d{4} \([^)]*\)`) // it differs from place to place
	plain := func(s string) any {
		var v any
		s = clock.ReplaceAllString(id.ReplaceAllString(s, `"objectId":"-"`), "a day")
		if json.Unmarshal([]byte(s), &v) != nil {
			return s
		}
		if m, _ := v.(map[string]any); m["code"] != nil {
			return m["message"]
		}
		return v
	}
	text := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	want := strings.Split(read("chromium.txt"), "\n")
	for i, q := range strings.Split(read("asked.txt"), "\n") {
		got, _ := c.ask("IndexedDB.requestData", `{"storageKey":"`+at+`/",`+q[1:])
		got = strings.ReplaceAll(got, at, "http://127.0.0.1:1")
		g, w := plain(got), plain(want[i])
		if reflect.DeepEqual(g, w) {
			continue
		}
		gm, _ := g.(map[string]any)
		wm, _ := w.(map[string]any)
		gl, _ := gm["objectStoreDataEntries"].([]any)
		wl, _ := wm["objectStoreDataEntries"].([]any)
		if len(gl) != len(wl) || len(gl) == 0 {
			t.Errorf("%s:\n got %s\nwant %s", q, text(g), text(w))
			continue
		}
		for j := range gl {
			if !reflect.DeepEqual(gl[j], wl[j]) {
				ge, we := gl[j].(map[string]any), wl[j].(map[string]any)
				for k := range we {
					if !reflect.DeepEqual(ge[k], we[k]) {
						t.Errorf("%s, %s of %d:\n got %s\nwant %s", q, k, j, text(ge[k]), text(we[k]))
					}
				}
			}
		}
	}
}
