package webref

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/cookies"
)

// A Partitioned cookie copied from Chromium stays in its partition, by either
// way into godeep.db.
func TestSyncPartitionedCookie(t *testing.T) {
	var in []CDPCookie
	if err := json.Unmarshal([]byte(`[
		{"name":"sid","value":"a","domain":"widget.test","path":"/","session":true,"secure":true,"sameSite":"None",
			"partitionKey":{"topLevelSite":"https://shop.test","hasCrossSiteAncestor":true}},
		{"name":"gone","value":"b","domain":"widget.test","path":"/","session":true,"secure":true,"sameSite":"None",
			"partitionKey":{"topLevelSite":"","hasCrossSiteAncestor":true}}]`), &in); err != nil {
		t.Fatal(err)
	}
	rows := ConvertCDPCookies(in, []string{"widget.test"}, time.Now())
	if len(rows) != 1 {
		t.Fatalf("%d cookies, want the one whose partition is known", len(rows))
	}
	frame, _ := url.Parse("https://widget.test/")
	for name, sql := range map[string]string{
		"put":   "",
		"sync":  FormatCookieUpsertSQL(rows),
		"state": FormatBrowserStateSQL(BrowserState{Cookies: rows}),
	} {
		st := settings.Open(memfs.New("GODEEPDATA"))
		if sql == "" {
			if err := st.WebCookiePut(t.Context(), rows[0]); err != nil {
				t.Fatal(err)
			}
		} else if _, err := st.Query(t.Context(), sql, true); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		jar, err := cookies.OpenCookieJarStore(t.Context(), st)
		if err != nil {
			t.Fatal(err)
		}
		for top, want := range map[string]int{"https://www.shop.test/": 1, "https://news.test/": 0, "https://widget.test/": 0} {
			page, _ := url.Parse(top)
			if got := jar.CookiesInPartition(frame, cookies.PartitionKey(page, frame, false), false, false, http.MethodGet); len(got) != want {
				t.Errorf("%s: under %s: %v, want %d", name, top, got, want)
			}
		}
	}
}
