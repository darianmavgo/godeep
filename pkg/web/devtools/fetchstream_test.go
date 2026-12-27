package devtools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestTakeBody compares reading held answers as streams with testdata/takebody.txt,
// what Chromium 162 said.
func TestTakeBody(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		part := func(s string) {
			_, _ = rw.Write([]byte(s))
			rw.(http.Flusher).Flush()
		}
		switch r.URL.Path {
		case "/":
			rw.Header().Set("Content-Type", "text/html")
			part(`<!doctype html><link rel=icon href="data:,"><body>x`)
		case "/slow":
			part("one ")
			time.Sleep(300 * time.Millisecond)
			part("two h\u00e9 three")
		case "/bytes":
			part("\x00\xff\xfe\x01")
		case "/none":
			rw.WriteHeader(http.StatusNoContent)
		case "/endless":
			for r.Context().Err() == nil {
				part("abcdefghij")
				time.Sleep(20 * time.Millisecond)
			}
		default:
			part("whole")
		}
	}))
	defer s.Close()
	ids := regexp.MustCompile(`"id":\d+,?`)
	ask := func(c asker) string {
		var b strings.Builder
		var got []string
		call := func(method, params string) string {
			l := c.do(method, params)
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); l = append(l, c.run("0")...) {
				for _, m := range l {
					if ids.MatchString(m) && !strings.Contains(m, `"method":"`) && !strings.Contains(m, `"type":"number"`) {
						for _, m := range l {
							if strings.Contains(m, `"method":"`) {
								got = append(got, m)
							}
						}
						return m
					}
				}
			}
			t.Fatal("no answer to ", method, " after\n", b.String())
			return ""
		}
		say := func(method, params string) string {
			var m struct {
				Result struct {
					Stream string
					Data   string
					EOF    bool
					Base64 bool `json:"base64Encoded"`
				}
				Error *Error
			}
			a := call(method, params)
			if err := json.Unmarshal([]byte(a), &m); err != nil {
				t.Fatal(err)
			}
			if m.Error != nil {
				fmt.Fprintf(&b, "  %s: %d %s\n", method, m.Error.Code, m.Error.Message)
			} else {
				fmt.Fprintf(&b, "  %s: stream=%v %q eof=%v base64=%v\n", method, m.Result.Stream != "", m.Result.Data, m.Result.EOF, m.Result.Base64)
			}
			if m.Result.EOF {
				return ""
			}
			return m.Result.Stream + m.Result.Data
		}
		call("Fetch.enable", `{"patterns":[{"urlPattern":"*"},{"urlPattern":"*","requestStage":"Response"}]}`)
		held := func(path string) (id string) {
			got = nil
			fmt.Fprintf(&b, "=== %s\n", path)
			got = append(got, c.run(`document.title="";fetch("`+path+`").then(r=>r.text()).then(x=>document.title="got "+x,e=>document.title=e.name);0`)...)
			for range 100 {
				for _, m := range got {
					var e struct {
						Method string
						Params struct {
							RequestID          string
							ResponseStatusCode int
						}
					}
					if json.Unmarshal([]byte(m), &e) != nil || e.Method != "Fetch.requestPaused" {
						continue
					}
					if e.Params.ResponseStatusCode != 0 {
						return e.Params.RequestID
					}
					got = nil
					if path == "/early" {
						say("Fetch.takeResponseBodyAsStream", `{"requestId":"`+e.Params.RequestID+`"}`)
					}
					call("Fetch.continueRequest", `{"requestId":"`+e.Params.RequestID+`"}`)
					break
				}
				got = append(got, c.run("0")...)
			}
			t.Fatal("not held: ", path)
			return ""
		}
		end := func() {
			for range 50 {
				a := call("Runtime.evaluate", `{"expression":"document.title"}`)
				if _, v, ok := strings.Cut(a, `"value":"`); ok && v[0] != '"' {
					v, _, _ = strings.Cut(v, `"`)
					fmt.Fprintf(&b, "  page: %s\n", v)
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			fmt.Fprint(&b, "  page: nothing\n")
		}
		for _, path := range []string{"/slow", "/bytes", "/none"} {
			id := held(path)
			f := say("Fetch.takeResponseBodyAsStream", `{"requestId":"`+id+`"}`)
			if path == "/slow" {
				say("Fetch.takeResponseBodyAsStream", `{"requestId":"`+id+`"}`)
				say("Fetch.getResponseBody", `{"requestId":"`+id+`"}`)
				say("Fetch.continueRequest", `{"requestId":"`+id+`"}`)
				say("Fetch.continueResponse", `{"requestId":"`+id+`"}`)
				say("IO.read", `{"handle":"`+f+`","offset":1}`)
				say("IO.read", `{"handle":"`+f+`","size":0}`)
				say("IO.read", `{"handle":"`+f+`","size":2}`)
			}
			if f != "" {
				for say("IO.read", `{"handle":"`+f+`"}`) != "" {
				}
				say("IO.read", `{"handle":"`+f+`"}`)
				say("IO.close", `{"handle":"`+f+`"}`)
				say("IO.read", `{"handle":"`+f+`"}`)
			}
			body := `,"body":"bWluZQ=="`
			if path == "/bytes" {
				body = ""
			}
			say("Fetch.fulfillRequest", `{"requestId":"`+id+`","responseCode":200`+body+`}`)
			end()
		}
		id := held("/endless")
		f := say("Fetch.takeResponseBodyAsStream", `{"requestId":"`+id+`"}`)
		say("IO.read", `{"handle":"`+f+`","size":25}`)
		say("IO.read", `{"handle":"`+f+`","size":5}`)
		say("Fetch.failRequest", `{"requestId":"`+id+`","errorReason":"Failed"}`)
		end()
		id = held("/whole")
		say("Fetch.getResponseBody", `{"requestId":"`+id+`"}`)
		say("Fetch.takeResponseBodyAsStream", `{"requestId":"`+id+`"}`)
		say("Fetch.continueRequest", `{"requestId":"`+id+`"}`)
		end()
		id = held("/early")
		say("Fetch.takeResponseBodyAsStream", `{"requestId":"x"}`)
		say("Fetch.continueRequest", `{"requestId":"`+id+`"}`)
		end()
		call("Fetch.disable", "")
		say("Fetch.takeResponseBodyAsStream", `{"requestId":"x"}`)
		return b.String()
	}
	const file = "testdata/takebody.txt"
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, path, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	g, w := strings.Split(ask(newOwn(t, s.URL+"/")), "=== "), strings.Split(strings.ReplaceAll(string(b), "\r", ""), "=== ")
	for i := range w {
		if i >= len(g) || g[i] != w[i] {
			t.Errorf("--- got\n%s--- in Chromium\n%s", g[min(i, len(g)-1)], w[i])
		}
	}
}
