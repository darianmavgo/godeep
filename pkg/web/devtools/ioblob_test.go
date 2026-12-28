package devtools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBlobStreams reads Blobs of a script. The answers are those of Chromium's own test
// inspector-protocol/io/blob-streams.js.
func TestBlobStreams(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		_, _ = rw.Write([]byte("<!doctype html>"))
	}))
	defer s.Close()
	c := newOwn(t, s.URL+"/")
	do := func(method, params string) string {
		t.Helper()
		for _, m := range c.do(method, params) {
			var a struct {
				ID     int
				Result json.RawMessage
				Error  *Error
			}
			if _ = json.Unmarshal([]byte(m), &a); a.ID != 0 {
				if a.Error != nil {
					return a.Error.Message
				}
				return string(a.Result)
			}
		}
		return "nothing"
	}
	object := func(js string) string {
		t.Helper()
		text, _ := json.Marshal(js)
		var a struct{ Result struct{ ObjectID string } }
		if _ = json.Unmarshal([]byte(do("Runtime.evaluate", `{"expression":`+string(text)+`}`)), &a); a.Result.ObjectID == "" {
			t.Fatalf("%s gives no object", js)
		}
		return a.Result.ObjectID
	}
	name := func(id string) string {
		t.Helper()
		var a struct{ UUID string }
		if got := do("IO.resolveBlob", `{"objectId":`+quoted(id)+`}`); json.Unmarshal([]byte(got), &a) != nil || len(a.UUID) != 36 {
			t.Fatalf("resolveBlob: %s", got)
		}
		return a.UUID
	}
	text := object(`globalThis.b = new Blob(["0123456789".repeat(100000)], {type: "text/plain"})`)
	uuid := name(text)
	if again := name(object("b")); again != uuid {
		t.Errorf("the same blob is %s and then %s", uuid, again)
	}
	binary := name(object(`new Blob(["\0\1\2\3\4\5\6\7\x08\x09".repeat(100)])`))
	if binary == uuid {
		t.Error("two blobs have one name")
	}
	for _, step := range []struct{ params, want string }{
		{`"handle":"blob:` + uuid + `","offset":0,"size":27`, `{"base64Encoded":false,"data":"012345678901234567890123456","eof":false}`},
		{`"handle":"blob:` + uuid + `","size":5`, `{"base64Encoded":false,"data":"78901","eof":false}`},
		{`"handle":"blob:` + uuid + `","offset":999996,"size":10`, `{"base64Encoded":false,"data":"6789","eof":true}`},
		{`"handle":"blob:` + uuid + `","offset":0,"size":-1`, `Invalid max read size`},
		{`"handle":"blob:` + binary + `","offset":0,"size":16`, `{"base64Encoded":true,"data":"AAECAwQFBgcICQABAgMEBQ==","eof":false}`},
	} {
		if got := do("IO.read", "{"+step.params+"}"); got != step.want {
			t.Errorf("read %s: %s, want %s", step.params, got, step.want)
		}
	}
	if got := do("IO.close", `{"handle":"blob:`+uuid+`"}`); got != "{}" {
		t.Errorf("close: %s", got)
	}
	if got := do("IO.resolveBlob", `{"objectId":`+quoted(object("({})"))+`}`); got != "Object id doesn't reference a Blob" {
		t.Errorf("no blob: %s", got)
	}
	if got := do("IO.resolveBlob", `{"objectId":"boo"}`); !strings.Contains(got, "Invalid remote object id") {
		t.Errorf("bad id: %s", got)
	}
}
