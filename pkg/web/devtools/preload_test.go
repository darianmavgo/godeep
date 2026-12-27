package devtools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// preloadEvents are the events by what they are about, without what differs each time. Of
// what wants the pages only the last word counts, and its order is by chance in Chromium.
// The sets of rules are counted from first.
func preloadEvents(t *testing.T, site string, first int, events []string) string {
	t.Helper()
	volatile := regexp.MustCompile(`"(loaderId|pipelineId|initiatingFrameId|requestId)":"[^"]*",?|"backendNodeId":\d+,?|"nodeIds":\[[^\]]*\],?`)
	number := regexp.MustCompile(`"\d+\.(\d+)"`)
	about := map[string][]string{}
	for _, e := range events {
		var m struct {
			Method string
			Params struct {
				Key     struct{ Action, URL string }
				Sources []map[string]any `json:"preloadingAttemptSources"`
			}
		}
		e = strings.ReplaceAll(e, site, "AT")
		if err := json.Unmarshal([]byte(e), &m); err != nil {
			t.Fatal(err, e)
		}
		if !strings.HasPrefix(m.Method, "Preload.") {
			continue
		}
		var v any
		clean := func(s string) string {
			s = strings.ReplaceAll(number.ReplaceAllStringFunc(volatile.ReplaceAllString(s, ""), func(id string) string {
				n, _ := strconv.Atoi(number.FindStringSubmatch(id)[1])
				return `"#` + strconv.Itoa(n-first) + `"`
			}), ",}", "}")
			if err := json.Unmarshal([]byte(s), &v); err != nil {
				t.Fatal(err, s)
			}
			b, _ := json.Marshal(v)
			return string(b)
		}
		k := m.Method + " " + m.Params.Key.Action + " " + m.Params.Key.URL
		if m.Params.Sources != nil {
			var l []string
			for _, s := range m.Params.Sources {
				links := len(s["nodeIds"].([]any))
				b, _ := json.Marshal(s)
				l = append(l, strings.Repeat("link ", links)+clean(string(b)))
			}
			slices.Sort(l)
			about[k] = l
			continue
		}
		about[k] = append(about[k], clean(e))
	}
	var out []string
	for k, l := range about {
		if strings.HasPrefix(k, "Preload.preloadingAttempt") {
			l = slices.Insert(l, 0, "wanted:")
		}
		out = append(out, strings.Join(l, "\n"))
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// Speculation rules come and go, and links with the mouse on them: what is told of that is
// what Chromium 162 tells (testdata/preload).
func TestPreload(t *testing.T) {
	html, err := os.ReadFile("testdata/preload/page.html")
	if err != nil {
		t.Fatal(err)
	}
	told, err := os.ReadFile("testdata/preload/chromium162.txt")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/404" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(html)
	}))
	defer srv.Close()
	b := newTab(t, srv.URL+"/")
	c := connect(t, b)
	type step struct {
		method, params string
		want           []string
	}
	var steps []step
	for line := range strings.Lines(strings.ReplaceAll(string(told), "\r\n", "\n")) {
		line = strings.TrimSuffix(line, "\n")
		if e, ok := strings.CutPrefix(line, "  event "); ok {
			s := &steps[len(steps)-1]
			s.want = append(s.want, e)
		} else if line != "wait" && !strings.HasPrefix(line, " ") {
			method, params, _ := strings.Cut(line, " ")
			if params == "" {
				params = "{}"
			}
			steps = append(steps, step{method: method, params: params})
		}
	}
	firstSet, begun := regexp.MustCompile(`"ruleSet":\{"id":"\d+\.(\d+)"`), -1
	for _, s := range steps {
		want := preloadEvents(t, "http://127.0.0.1:1", 0, s.want)
		var events []string
		got := ""
		hear := func(told string) {
			for e := range strings.Lines(told) {
				if method, params, ok := strings.Cut(strings.TrimSpace(e), " "); ok {
					events = append(events, `{"method":"`+method+`","params":`+params+`}`)
				}
			}
			if m := firstSet.FindStringSubmatch(told); m != nil && begun < 0 {
				begun, _ = strconv.Atoi(m[1])
			}
			got = preloadEvents(t, srv.URL, begun, events)
		}
		answer, first := c.ask(s.method, s.params)
		hear(first)
		if strings.Contains(answer, "exception") {
			t.Fatal(s.params, answer)
		}
		for end := time.Now().Add(5 * time.Second); got != want && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			_, more := c.ask("Page.enable", "{}")
			hear(more)
		}
		if got != want {
			t.Errorf("%s %s:\n%s\nwant\n%s", s.method, s.params, got, want)
		}
	}

	// The request is in the Network list, by the same name and as a document of its own.
	c.ask("Network.enable", "{}")
	_, events := c.ask("Runtime.evaluate", `{"expression":"add({prefetch:[{urls:['/n']}]});1"}`)
	asked := regexp.MustCompile(`(?m)^Network\.requestWillBeSent (.*)$`)
	for end := time.Now().Add(5 * time.Second); !(asked.MatchString(events) && strings.Contains(events, `"Ready"`)) && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		_, more := c.ask("Page.enable", "{}")
		events += "\n" + more
	}
	var r struct {
		RequestID, LoaderID, DocumentURL, Type string
		Initiator                              struct{ Type, URL string }
	}
	if m := asked.FindStringSubmatch(events); m == nil {
		t.Fatalf("no request in\n%s", events)
	} else if err := json.Unmarshal([]byte(m[1]), &r); err != nil {
		t.Fatal(err)
	}
	if r.Type != "Prefetch" || r.LoaderID != r.RequestID || r.DocumentURL != srv.URL+"/n" || r.Initiator.Type != "script" || r.Initiator.URL != srv.URL+"/" {
		t.Errorf("the request is told as %+v", r)
	}
	if !regexp.MustCompile(`(?m)^Preload\.prefetchStatusUpdated .*"requestId":"` + regexp.QuoteMeta(r.RequestID) + `"`).MatchString(events) {
		t.Errorf("no prefetch by the request %s in\n%s", r.RequestID, events)
	}
}
