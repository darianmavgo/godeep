package content

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestFetchIntegrity has fetch give a page only what the page's checksum allows.
func TestFetchIntegrity(t *testing.T) {
	sum := func(s string) string {
		b := sha256.Sum256([]byte(s))
		return "sha256-" + base64.StdEncoding.EncodeToString(b[:])
	}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("top")) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/top" {
			_, _ = w.Write([]byte("top"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<title></title><script>
const said = async (...a) => { try { return await (await fetch(...a)).text(); } catch (e) { return e.name; } };
(async () => {
  const good = "` + sum("top") + `", bad = "` + sum("other") + `", out = [];
  out.push(await said("/top", { integrity: good }), await said("/top", { integrity: bad }));
  out.push(await said("/top", { integrity: bad + " " + good }), await said("/top", { integrity: "md5-x" }));
  out.push(await said(new Request("/top", { integrity: bad })), await said("data:,top", { integrity: bad }));
  out.push(await said("` + other.URL + `/", { mode: "no-cors", integrity: good }));
  document.title = out.join(" ");
})();
</script>`))
	}))
	defer srv.Close()
	p, _ := loadParts(t, srv.URL+"/", Options{})
	got, want := "", "top TypeError top top TypeError TypeError TypeError"
	for end := time.Now().Add(10 * time.Second); got == "" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		got, _ = p.Doc.Title()
	}
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
