package content

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// The log tells why a server refused a request, but no values.
func TestReasonOf(t *testing.T) {
	answer := func(status, message, details string) string {
		return fmt.Sprintf(`{"error": {"code": 400, "message": %q, "errors": [], "status": %q, "details": [%s]}}`, message, status, details)
	}
	for _, c := range [][2]string{
		{answer("FAILED_PRECONDITION", "Precondition check failed.", ""), "FAILED_PRECONDITION Precondition check failed."},
		{answer("INVALID_ARGUMENT", "Invalid value at 'context.client.screen_width_points' (TYPE_INT32), 853.6", `{"fieldViolations": [{"field": "context.client.screen_width_points"}]}`),
			"INVALID_ARGUMENT Invalid value at 'context.client.screen_width_points' (TYPE_INT32), … 'context.client.screen_width_points'"},
		{answer("PERMISSION_DENIED", "No access for some.one@example.com, key AIza12345 at https://example.com/x?id=5", `{"reason": "API_KEY_INVALID"}`),
			"PERMISSION_DENIED No access for … key … at … API_KEY_INVALID"},
		{`<html>Bad request</html>`, ""},
		{`{"error": "no"}`, ""},
	} {
		if got := reasonOf([]byte(c[0])); got != c[1] {
			t.Errorf("%s\n got %q\nwant %q", c[0], got, c[1])
		}
	}
	if got := reasonOf([]byte(answer("X", strings.Repeat("word ", 500), ""))); len(got) > 250 {
		t.Errorf("%d bytes", len(got))
	}
}

// A refused request leaves its reason in the log, and the whole answer in the
// network panel.
func TestFailedRequestIsNoted(t *testing.T) {
	const said = `{"error": {"code": 400, "message": "Precondition check failed.", "status": "FAILED_PRECONDITION"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, said)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<body>-<script>fetch("/api?who=me&ctier=L&n1=5", { method: "POST", body: "{}" }).then((r) => r.text()).then((t) => { document.body.textContent = t; });</script>`)
	}))
	defer srv.Close()
	var log []string
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), WallClock: true, MediaLog: func(s string) { log = append(log, s) }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(10 * time.Second); p.Doc.First("body").TextContent() != said && time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		p.Tick()
	}
	want := regexp.MustCompile(`^request POST answered with status 400: FAILED_PRECONDITION Precondition check failed\.; sent \d\d:\d\d:\d\d\.\d{3}, took \d+ ms, \d+ bytes; parameters ctier,who$`)
	if len(log) != 1 || !want.MatchString(log[0]) {
		t.Errorf("log %q, want %s", log, want)
	}
	all := p.NetworkSnapshot()
	if last := all[len(all)-1]; last.Status != 400 || last.ResBody != said {
		t.Errorf("the panel has %+v", last)
	}
}
