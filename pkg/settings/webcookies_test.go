package settings

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"godeep/fs/memfs"
)

// Builds from before web_cookie_jar and this one take turns with a database:
// each sees what the other did, and what only this one knows isn't lost.
func TestCookiesWithOlderBuilds(t *testing.T) {
	ctx := t.Context()
	vol := memfs.New("GODEEPDATA")
	old := Open(vol)
	old.schema = slices.Index(migrations, webJarSchema)
	older := func(sql string) {
		t.Helper()
		if _, err := old.Query(ctx, sql, true); err != nil {
			t.Fatal(err)
		}
	}
	insert := `INSERT OR REPLACE INTO web_cookies(domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms) VALUES`
	older(insert + `('a.test','/','sid','1',1,1,1,2,9000,100), ('a.test','/','gone','1',0,0,0,1,9000,100)`)
	older(`INSERT INTO web_cookies_partitioned(partition_key, domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms)
		VALUES('https://top.test cross-site','b.test','/','p','1',0,1,0,4,9000,100)`)

	s := Open(vol)
	at := int64(500)
	load := func(want ...string) {
		t.Helper()
		all, err := s.WebCookiesLoad(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range all {
			got = append(got, fmt.Sprintf("%s=%s %s host:%v pri:%d used:%d from:%d:%d %s", c.Name, c.Value, c.Domain, c.HostOnly, c.Priority, c.LastAccessMS, c.SourceScheme, c.SourcePort, c.PartitionKey))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("the jar has\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	p := "p=1 b.test host:false pri:0 used:500 from:0:0 https://top.test cross-site"
	load("sid=1 a.test host:true pri:0 used:500 from:0:0 ", "gone=1 a.test host:false pri:0 used:500 from:0:0 ", p)

	// This build writes all it knows, and one for the host next to one for all below it.
	mine := WebCookie{Domain: "a.test", Path: "/", Name: "sid", Value: "2", HostOnly: true, Secure: true, ExpiresMS: 9000, CreatedMS: 600, Priority: CookieHigh, SourceScheme: 2, SourcePort: 443}
	below := mine
	below.HostOnly, below.Value, below.Priority = false, "3", CookieLow
	for _, c := range []WebCookie{mine, below} {
		if err := s.WebCookiePut(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	mine.LastAccessMS = 700
	if err := s.WebCookiesUsed(ctx, []WebCookie{mine}); err != nil {
		t.Fatal(err)
	}
	gone := "gone=1 a.test host:false pri:0 used:500 from:0:0 "
	load("sid=2 a.test host:true pri:2 used:700 from:2:443 ", "sid=3 a.test host:false pri:1 used:600 from:2:443 ", gone, p)

	// The older build has the last one, deletes a cookie and sets one anew.
	if err := s.WebCookieDelete(ctx, below); err != nil {
		t.Fatal(err)
	}
	if r, err := old.Query(ctx, `SELECT value, host_only FROM web_cookies WHERE name = 'sid'`, false); err != nil || len(r.Rows) != 1 || r.Rows[0][0] != "2" || r.Rows[0][1] != "1" {
		t.Errorf("the older build has %v, %v", r, err)
	}
	older(`DELETE FROM web_cookies WHERE name = 'gone'`)
	older(insert + `('a.test','/','sid','4',1,1,0,1,9000,800), ('c.test','/','new','1',1,0,0,1,9000,800)`)
	at = 900
	load("sid=4 a.test host:true pri:2 used:900 from:2:443 ", "new=1 c.test host:true pri:0 used:900 from:0:0 ", p)
	load("sid=4 a.test host:true pri:2 used:900 from:2:443 ", "new=1 c.test host:true pri:0 used:900 from:0:0 ", p)

	if err := s.WebCookiePrune(ctx, 9000); err != nil {
		t.Fatal(err)
	}
	load()
}
