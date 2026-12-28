package devtools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// The tests here send the same commands to a page in Gomium and in Chromium, and what
// comes back has to be the same. testdata/NAME.txt has what Chromium 162 said. With
// DEVTOOLS_CHROMIUM, the path of a Chromium, a test asks that one and writes the file.

// asker is one who sends commands.
type asker interface {
	// do sends a command and returns all messages up to its answer.
	do(method, params string) []string
	// run runs a script in the page and returns the messages that come of it.
	run(script string) []string
}

// names gives what is different in each run the same name in all.
type names struct {
	sheets   map[string]string
	scripts  map[string]string
	site     string
	backend  map[string]string // to B1
	frames   map[string]string // to F1
	contexts map[string]string
	nodes    map[string]string // to N1, after a step "load": until then they are the same
}

func (l *names) short(of map[string]string, letter, v string) string {
	if of[v] == "" {
		of[v] = letter + strconv.Itoa(len(of)+1)
	}
	return of[v]
}

func (l *names) back(params string) string {
	for v, k := range l.backend {
		params = strings.ReplaceAll(params, `"`+k+`"`, v)
	}
	for v, k := range l.nodes {
		params = strings.ReplaceAll(params, `"`+k+`"`, v)
	}
	for v, k := range l.frames {
		params = strings.ReplaceAll(params, `"`+k+`"`, `"`+v+`"`)
	}
	return strings.ReplaceAll(strings.ReplaceAll(params, "SITE", l.site), "OTHER", otherHost(l.site))
}

// otherHost is the same server by its other name, OTHER in the steps: another origin.
func otherHost(site string) string { return strings.Replace(site, "127.0.0.1", "localhost", 1) }

// sheetId is a style sheet's number, which has the process in it and counts through all of the process's pages.
var sheetId = regexp.MustCompile(`style-sheet-\d+-\d+`)

// plain is a message with the names of l, its keys in order.
func (l *names) plain(t *testing.T, m string) string {
	var v any
	m = sheetId.ReplaceAllStringFunc(m, func(id string) string {
		if l.sheets == nil {
			l.sheets = map[string]string{}
		}
		if l.sheets[id] == "" {
			l.sheets[id] = fmt.Sprintf("style-sheet-PID-%d", len(l.sheets)+1)
		}
		return l.sheets[id]
	})
	d := json.NewDecoder(strings.NewReader(strings.ReplaceAll(strings.ReplaceAll(m, l.site, "SITE"), otherHost(l.site), "OTHER")))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		t.Fatalf("%v: %s", err, m)
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, c := range v {
				walk(c)
			}
		case map[string]any:
			if s, ok := v["id"].(string); ok && v["loaderId"] != nil { // a frame
				v["id"] = l.short(l.frames, "F", s)
			}
			for _, k := range sortedKeys(v) {
				switch id := fmt.Sprint(v[k]); k {
				case "backendNodeId":
					v[k] = l.short(l.backend, "B", id)
				case "objectId":
					v[k] = "O"
				case "scriptId":
					if id != "0" {
						v[k] = l.short(l.scripts, "S", id)
					}
				case "uniqueId", "executionContextUniqueId":
					v[k] = l.short(l.contexts, "U", id)
				case "loaderId":
					v[k] = "L"
				case "browserContextId":
					delete(v, k)
				case "sessionId":
					v[k] = "S"
				case "parentFrameId", "targetId":
					v[k] = l.short(l.frames, "F", id)
				case "networkRequestId":
					v[k] = "R"
				case "timestamp":
					v[k] = "T"
				case "frameId":
					v[k] = l.short(l.frames, "F", id)
				default:
					if s, ok := v[k].(string); ok && k == "parentId" { // of a frame
						v[k] = l.short(l.frames, "F", s)
						continue
					}
					if n, ok := v[k].(json.Number); ok && l.nodes != nil && n != "0" && strings.HasSuffix(strings.ToLower(k), "id") {
						v[k] = l.short(l.nodes, "N", id)
						continue
					}
					walk(v[k])
				}
			}
		}
	}
	walk(v)
	if o, ok := v.(map[string]any); ok {
		delete(o, "id")
		delete(o, "sessionId")
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	_ = e.Encode(v)
	return b.String()
}

func sortedKeys(m map[string]any) []string {
	var l []string
	for k := range m {
		l = append(l, k)
	}
	// The first nodes get the first names.
	for i := range l {
		for j := i + 1; j < len(l); j++ {
			if (l[j] == "backendNodeId") != (l[i] == "backendNodeId") && l[j] == "backendNodeId" || (l[i] != "backendNodeId" && l[j] < l[i]) {
				l[i], l[j] = l[j], l[i]
			}
		}
	}
	return l
}

// steps that name a node by a selector or search are more than one command. Selectors in the
// parameters of NODE stand for nodes too.
var ofNode = regexp.MustCompile(`"(targetNodeId|insertBeforeNodeId)": "([^"]+)"`)

var rootOfAnswer = regexp.MustCompile(`"root":\{"nodeId":(\d+)`)

func byName(c asker, root int, step string, plain func([]string) string) (string, bool) {
	what, rest, _ := strings.Cut(step, " ")
	var b strings.Builder
	last := func(l []string) (m struct {
		Result struct {
			NodeID      int    `json:"nodeId"`
			SearchID    string `json:"searchId"`
			ResultCount int    `json:"resultCount"`
			Result      struct {
				ObjectID string `json:"objectId"`
			}
		}
	}) {
		_ = json.Unmarshal([]byte(l[len(l)-1]), &m)
		return m
	}
	say := func(l []string) {
		b.WriteString(plain(l))
	}
	id := func(sel string) string {
		l := c.do("DOM.querySelector", fmt.Sprintf(`{"nodeId":%d,"selector":%q}`, root, sel))
		say(l)
		return strconv.Itoa(last(l).Result.NodeID)
	}
	switch {
	case what == "BOX":
		sel, before := strings.CutSuffix(rest, "::before")
		n := `{"nodeId":` + id(sel) + `}`
		if before {
			l := c.do("DOM.describeNode", n)
			n = `{` + regexp.MustCompile(`"backendNodeId":\d+`).FindString(l[0][strings.Index(l[0], `"pseudoElements"`):]) + `}`
		}
		say(c.do("DOM.getBoxModel", n))
		say(c.do("DOM.getContentQuads", n))
	case what == "LISTENERS": // of what a script gives
		src, more, _ := strings.Cut(rest, " {")
		q, _ := json.Marshal(map[string]string{"expression": src, "objectGroup": "g"})
		l := c.do("Runtime.evaluate", string(q))
		say(c.do("DOMDebugger.getEventListeners", `{"objectId":`+strconv.Quote(last(l).Result.Result.ObjectID)+strings.TrimSuffix(", "+more, ", ")+strings.Repeat("}", 1-strings.Count(more, "}"))))
	case what == "HEARD": // LISTENERS of a node by its id, in the page that it is in
		l := c.do("DOM.resolveNode", `{"nodeId":`+rest+`,"objectGroup":"g"}`)
		if m := regexp.MustCompile(`"objectId":("[^"]*")`).FindStringSubmatch(l[len(l)-1]); m != nil {
			l = c.do("DOMDebugger.getEventListeners", `{"objectId":`+m[1]+`,"depth":-1}`)
		}
		say(l)
	case what == "PROPS": // a line for each property of what a script gives: whether it is its own, writable, enumerable and configurable, and its value
		q, _ := json.Marshal(map[string]string{"expression": rest, "objectGroup": "g"})
		l := c.do("Runtime.evaluate", string(q))
		l = c.do("Runtime.getProperties", `{"objectId":`+strconv.Quote(last(l).Result.Result.ObjectID)+`,"ownProperties":false,"generatePreview":true}`)
		var r struct {
			Result struct {
				Result []struct {
					Name                                      string
					IsOwn, Writable, Enumerable, Configurable bool
					Value                                     *struct {
						Type, Subtype, Description string
						Value                      any
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(strings.Trim(plain(l[len(l)-1:]), "\n")), &r); err != nil {
			panic(err)
		}
		for _, p := range r.Result.Result {
			fmt.Fprintf(&b, "%s %v %v %v %v", p.Name, p.IsOwn, p.Writable, p.Enumerable, p.Configurable)
			if v := p.Value; v != nil {
				if v.Type == "function" {
					v.Description = ""
				}
				fmt.Fprintf(&b, " %s %s %v %q", v.Type, v.Subtype, v.Value, v.Description)
			}
			b.WriteByte(10)
		}
	case what == "FIND":
		text, more, has := strings.Cut(rest, ` {"include`)
		if has {
			more = `,"include` + strings.TrimSuffix(more, "}")
		}
		q, _ := json.Marshal(text)
		l := c.do("DOM.performSearch", `{"query":`+string(q)+more+`}`)
		m := last(l).Result
		fmt.Fprintf(&b, "%d found\n", m.ResultCount)
		if m.ResultCount > 0 {
			say(c.do("DOM.getSearchResults", fmt.Sprintf(`{"searchId":%q,"fromIndex":0,"toIndex":%d}`, m.SearchID, m.ResultCount)))
		}
	case strings.HasPrefix(rest, "NODE "):
		sel, more, has := strings.Cut(strings.TrimPrefix(rest, "NODE "), " {")
		n := id(sel)
		if !has {
			say(c.do(what, `{"nodeId":`+n+`}`))
			break
		}
		more = ofNode.ReplaceAllStringFunc(more, func(s string) string {
			m := ofNode.FindStringSubmatch(s)
			return `"` + m[1] + `": ` + id(m[2])
		})
		say(c.do(what, `{"nodeId":`+n+`, `+more))
	default:
		return "", false
	}
	return b.String(), true
}

var attachedTo = regexp.MustCompile(`"Target\.attachedToTarget".*?"sessionId":"([^"]+)"`)

// like runs steps in a page of the site: "Domain.method PARAMS", "run SCRIPT"
// or, for one whose messages come as time will have it, "load SCRIPT": they aren't compared.
// "in Domain.method PARAMS" asks the target that was attached to last.
func like(t *testing.T, name string, pages map[string]string, steps ...string) {
	at := site(t, pages)
	say := func(c asker) string {
		l := &names{site: at, backend: map[string]string{}, frames: map[string]string{}, contexts: map[string]string{}, scripts: map[string]string{}}
		var b strings.Builder
		root := 1
		session := ""
		// Whether something can be scrolled is told with the next picture, whenever that is: it
		// is noted at the next step "run".
		var later []string
		plain := func(got []string) string {
			var b strings.Builder
			// Chromium tells of a frame's context before or after its element, as it comes.
			of := func(m string) int {
				if strings.Contains(m, `"Runtime.executionContextCreated"`) || strings.Contains(m, `"Runtime.executionContextDestroyed"`) {
					return 0
				}
				return 1
			}
			slices.SortStableFunc(got, func(a, b string) int { return of(a) - of(b) })
			for _, m := range got {
				if strings.Contains(m, `"DOM.scrollableFlagUpdated"`) {
					later = append(later, m)
					continue
				}
				if id := attachedTo.FindStringSubmatch(m); id != nil {
					session = id[1]
				}
				if id := rootOfAnswer.FindStringSubmatch(m); id != nil {
					root, _ = strconv.Atoi(id[1])
				}
				b.WriteString(l.plain(t, m))
			}
			return b.String()
		}
		for _, step := range steps {
			fmt.Fprintf(&b, "=== %s\n", step)
			if s, ok := byName(c, root, step, plain); ok {
				b.WriteString(s)
				continue
			}
			what, rest, _ := strings.Cut(step, " ")
			var got []string
			switch what {
			case "run":
				got = c.run(rest)
				b.WriteString(plain(got))
				for _, m := range later {
					b.WriteString(l.plain(t, m))
				}
				later, got = nil, nil
			case "begin": // run, and not waiting for what is below /slow, which "late" does
				if o, is := c.(*own); is {
					got = o.begin(rest)
				} else {
					got = c.run(rest)
				}
			case "late":
				if o, is := c.(*own); is {
					got = o.late()
				} else {
					time.Sleep(1200 * time.Millisecond)
					got = c.run("0")
				}
			case "load":
				c.run(rest)
				for range 5 { // it takes longer on a busy computer
					c.run("0")
				}
				l.backend, l.nodes = map[string]string{}, map[string]string{}
			case "in":
				what, rest, _ = strings.Cut(rest, " ")
				got = c.do(what, l.back(rest)+`,"sessionId":"`+session+`"`)
			default:
				got = c.do(what, l.back(rest))
			}
			b.WriteString(plain(got))
		}
		return b.String()
	}
	file := filepath.Join("testdata", name+".txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, chromium, at+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "=== ")
	got := strings.Split(say(newOwn(t, at+"/")), "=== ")
	if len(got) != len(want) {
		t.Fatalf("%s is of other steps", file)
	}
	for i := range got {
		if g, w := strings.Split(got[i], "\n"), strings.Split(want[i], "\n"); got[i] != want[i] {
			at := 0
			for at < len(g) && at < len(w) && g[at] == w[at] {
				at++
			}
			around := func(l []string) string { return strings.Join(l[min(len(l), max(0, at-12)):min(len(l), at+12)], "\n") }
			t.Errorf("%s: line %d\n--- got\n%s\n--- want\n%s", w[0], at, around(g), around(w))
		}
	}
}

// own is a client of a page in Gomium.
type own struct {
	t      *testing.T
	b      *tab
	s      *Session
	got    []string
	id     int
	byTime bool // run waits a while, whatever the frames do
}

func newOwn(t *testing.T, address string) *own {
	o := &own{t: t, b: newTab(t, address)}
	o.b.page.ShowMotion()
	o.settle(300 * time.Millisecond)
	o.s = NewSession(o.b, func(m []byte) { o.got = append(o.got, string(m)) })
	return o
}

// settle waits that long and for some turns of the page, which a busy machine may not
// have given by then, and then until all frames have loaded what they are to show.
func (o *own) settle(least time.Duration) {
	for begun, turns := time.Now(), 1; ; time.Sleep(2 * time.Millisecond) {
		o.b.tick()
		if turns++; turns <= 40 || time.Since(begun) < least { // few turns go in that time on a busy computer
			continue
		}
		if o.b.page != nil && o.b.page.EnsureJS() == nil {
			if s, _, err := o.b.page.Runtime.EvalText(allLoaded, "test"); err == nil && s == "true" {
				break
			}
		}
		if time.Since(begun) > 20*time.Second {
			o.t.Fatal("the frames don't load")
		}
	}
	o.b.tick()
}

const allLoaded = `String([...document.querySelectorAll("iframe")].every((f) => {
	const d = f.contentDocument;
	if (f.src.startsWith("http://127.0.0.1:1/")) return true;
	if (!d) return !!f.src && (new URL(f.src).origin !== location.origin || f.sandbox.length > 0); // which can't be seen
	return d.readyState === "complete" && (f.srcdoc ? d.URL === "about:srcdoc" : !f.src || d.URL === f.src);
}))`

func (o *own) take() []string {
	l := o.got
	o.got = nil
	return l
}

func (o *own) do(method, params string) []string {
	o.id++
	if params == "" {
		params = "{}"
	}
	o.s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":%q,"params":%s}`, o.id, method, params)))
	o.b.tick()
	l := o.take()
	for end := time.Now().Add(10 * time.Second); strings.Contains(params, `,"sessionId":`) && !slices.ContainsFunc(l, func(m string) bool {
		id := answerID.FindStringSubmatch(m)
		return id != nil && id[1] == strconv.Itoa(o.id)
	}) && time.Now().Before(end); time.Sleep(time.Millisecond) { // on its own goroutine
		o.b.tick()
		l = append(l, o.take()...)
	}
	return l
}

// begin runs a script and doesn't wait for the pages below /slow, as late does.
func (o *own) begin(script string) []string {
	if err := o.b.page.EnsureJS(); err != nil {
		o.t.Fatal(err)
	}
	if _, _, err := o.b.page.Runtime.EvalText(script, "test"); err != nil {
		o.t.Fatal(err)
	}
	o.calm(100 * time.Millisecond)
	return o.take()
}

// calm has the page go on for d at least, and until nothing has been told for some
// of its turns, of which there are few in that time on a busy computer.
func (o *own) calm(d time.Duration) {
	told, still := len(o.got), 0
	for end := time.Now().Add(d); time.Now().Before(end) || still < 60; time.Sleep(2 * time.Millisecond) {
		o.b.tick()
		if still++; len(o.got) != told {
			told, still = len(o.got), 0
		}
	}
}

func (o *own) late() []string {
	o.settle(100 * time.Millisecond)
	return o.take()
}

func (o *own) run(script string) []string {
	if o.byTime {
		return o.begin(script)
	}
	if err := o.b.page.EnsureJS(); err != nil {
		o.t.Fatal(err)
	}
	if _, _, err := o.b.page.Runtime.EvalText(script, "test"); err != nil {
		o.t.Fatal(err)
	}
	o.settle(100 * time.Millisecond)
	return o.take()
}

// chromium is a client of a page in a Chromium.
type chromium struct {
	t  *testing.T
	c  *websocket.Conn
	in chan string
	id int
}

func newChromium(t *testing.T, path, address string) *chromium {
	dir := t.TempDir()
	cmd := exec.Command(path, "--headless=new", "--mute-audio", "--no-first-run", "--window-size=800,600", "--remote-debugging-port=0", "--user-data-dir="+dir, address)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &chromium{t: t, in: make(chan string, 1000)}
	t.Cleanup(func() {
		c.send("Browser.close", "{}")
		time.AfterFunc(5*time.Second, func() { _ = cmd.Process.Kill() })
		_ = cmd.Wait()
		time.Sleep(300 * time.Millisecond) // for its folder
	})
	var l []struct {
		Type, URL string
		Socket    string `json:"webSocketDebuggerUrl"`
	}
	for end := time.Now().Add(30 * time.Second); c.c == nil; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("Chromium doesn't answer")
		}
		b, err := os.ReadFile(filepath.Join(dir, "DevToolsActivePort"))
		if err != nil {
			continue
		}
		port, _, _ := strings.Cut(string(b), "\n")
		r, err := http.Get("http://127.0.0.1:" + strings.TrimSpace(port) + "/json/list")
		if err != nil {
			continue
		}
		b, _ = io.ReadAll(r.Body)
		r.Body.Close()
		if json.Unmarshal(b, &l) != nil {
			continue
		}
		for _, one := range l {
			if one.Type == "page" && one.URL == address {
				if c.c, _, err = websocket.Dial(t.Context(), one.Socket, nil); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	c.c.SetReadLimit(1 << 28)
	go func() {
		for {
			_, b, err := c.c.Read(context.Background())
			if err != nil {
				return
			}
			c.in <- string(b)
		}
	}()
	c.do("Emulation.setDeviceMetricsOverride", `{"width":800,"height":600,"deviceScaleFactor":1,"mobile":false}`)
	time.Sleep(time.Second) // the page loads
	return c
}

func (c *chromium) send(method, params string) {
	c.id++
	if params == "" {
		params = "{}"
	}
	if err := c.c.Write(context.Background(), websocket.MessageText, []byte(fmt.Sprintf(`{"id":%d,"method":%q,"params":%s}`, c.id, method, params))); err != nil {
		c.t.Error(err)
	}
}

var answerID = regexp.MustCompile(`^\{(?:"error":\{[^{}]*\},)?"id":(\d+),`)

func (c *chromium) do(method, params string) (l []string) {
	c.send(method, params)
	for {
		select {
		case m := <-c.in:
			l = append(l, m)
			if id := answerID.FindStringSubmatch(m); id != nil && id[1] == strconv.Itoa(c.id) {
				return l
			}
		case <-time.After(20 * time.Second):
			c.t.Fatalf("no answer to %s", method)
		}
	}
}

func (c *chromium) run(script string) (l []string) {
	b, _ := json.Marshal(map[string]string{"expression": script})
	for _, m := range c.do("Runtime.evaluate", string(b)) {
		if !answerID.MatchString(m) {
			l = append(l, m)
		} else if strings.Contains(m, `"exceptionDetails"`) {
			c.t.Fatal(m)
		}
	}
	for {
		select {
		case m := <-c.in:
			l = append(l, m)
		case <-time.After(400 * time.Millisecond):
			return l
		}
	}
}
