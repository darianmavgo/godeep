package devtools

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"godeep/pkg/web/content"
)

// The page and what is wanted are those of Chromium's own tests
// inspector-protocol/network/reporting-api-*.js, without the sending.
func TestReportingAPI(t *testing.T) {
	var asked []string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/plain" {
			_, _ = w.Write([]byte("<!doctype html><title>Plain</title>"))
			return
		}
		w.Header().Set("Reporting-Endpoints", `main-endpoint="https://reports.example/main", default="https://reports.example/default", csp="/reports"`)
		w.Header().Set("Content-Security-Policy-Report-Only", "script-src 'none'; object-src 'none'; report-to csp")
		_, _ = w.Write([]byte("\n<!DOCTYPE html>\n<html lang=\"en\">\n  <head>\n    <meta charset=\"utf-8\">\n    <title>Page</title>\n  </head>\n  <body>\n    <script>\n      var ran = 1;\n    </script>\n  </body>\n</html>\n"))
	})
	open, safe := httptest.NewServer(h), httptest.NewTLSServer(h)
	defer open.Close()
	defer safe.Close()
	roots := x509.NewCertPool()
	roots.AddCert(safe.Certificate())
	b := newTab(t, "")
	b.fetcher.TLS, b.bus = &tls.Config{RootCAs: roots}, content.NewBroadcastBus()
	b.Navigate(open.URL + "/report")
	c := connect(t, b)
	b.shown = c.s.Shows
	b.tick()
	varies := regexp.MustCompile(`"(id|timestamp)":("[0-9A-F]{32}"|[\d.e+]+)`)
	events := func(method, params string) string {
		t.Helper()
		b.tick()
		_, got := c.ask(method, params)
		var l []string
		for _, e := range strings.Split(got, "\n") {
			if e, ok := strings.CutPrefix(e, "Network.reportingApi"); ok {
				l = append(l, strings.NewReplacer(open.URL, "OPEN", safe.URL, "SAFE").Replace(varies.ReplaceAllString(e, `"$1":0`)))
			}
		}
		return strings.Join(l, "\n")
	}
	report := func(at string) string {
		return `ReportAdded {"report":{"body":{"blockedURL":"inline","columnNumber":13,"disposition":"report","documentURL":"` + at + `/report","effectiveDirective":"script-src-elem","lineNumber":9,` +
			`"originalPolicy":"script-src 'none'; object-src 'none'; report-to csp","referrer":"","sample":"","sourceFile":"` + at + `/report","statusCode":200},` +
			`"completedAttempts":0,"depth":0,"destination":"csp","id":0,"initiatorUrl":"` + at + `/report","status":"Queued","timestamp":0,"type":"csp-violation"}}`
	}
	is := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n%s\nwant\n%s", what, got, want)
		}
	}
	const on = `{"enable":true}`
	is("a report from before", events("Network.enableReportingApi", on), report("OPEN"))
	is("twice", events("Network.enableReportingApi", on), "")
	b.Navigate(open.URL + "/plain")
	is("a page without", events("Network.enableReportingApi", on), "")
	b.Navigate(safe.URL + "/report")
	endpoints := `EndpointsChangedForOrigin {"endpoints":[{"groupName":"csp","url":"SAFE/reports"},{"groupName":"default","url":"https://reports.example/default"},{"groupName":"main-endpoint","url":"https://reports.example/main"}],"origin":"SAFE"}`
	is("a page with endpoints", events("Network.enableReportingApi", on), endpoints+"\n"+report("SAFE"))
	is("off", events("Network.enableReportingApi", `{"enable":false}`), "")
	is("on again", events("Network.enableReportingApi", on), report("SAFE")+"\n"+endpoints)
	c.want("Network.enableReportingApi", `{}`, "Invalid parameters")
	if c.run("String(ran)") != "1" {
		t.Error("the script didn't run")
	}
	for _, a := range asked {
		if a != "GET /report" && a != "GET /plain" && a != "GET /favicon.ico" {
			t.Errorf("asked for %s", a)
		}
	}
}
