package devtools

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/board/clock"
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
	recording "github.com/darianmavgo/gomium/web/trace"
	"github.com/darianmavgo/gomium/web/v8"
)

// Tracing is what the Performance panel records with
// (content/browser/devtools/protocol/tracing_handler.cc): events from the page and its
// scripts (pkg/web/trace), and those of the network from the tab's fetch.Watch.

func init() { Register("Tracing", newTracing) }

type tracing struct {
	s      *Session
	rec    *recording.Recorder
	gcs    *collections
	quiet  func()                     // ends the listening to the network
	leaves func() func(time.Duration) // ends the recording of workers
	wait   func(time.Duration)        // waits for what they still have of it
	ended  chan struct{}              // closed at the end of the recording
	sent   map[string]*fetch.Sent
	how    string // the compression of the stream that the recording is to be; "": events

	mu    sync.Mutex // for what follows: a page begins before it is shown
	parts []*tracedScripts
	deaf  func() // ends the wait for new pages; nil without samples
	every time.Duration
}

func newTracing(s *Session) Part {
	t := &tracing{s: s}
	return Part{
		Commands: Commands{
			"start":                 t.start,
			"end":                   t.end,
			"getCategories":         func(*Call) (any, error) { return map[string]any{"categories": traceCategories}, nil },
			"recordClockSyncMarker": t.sync,
		},
		Page:  t.page,
		Close: t.stop,
	}
}

var traceCategories = []string{
	"blink", "blink.console", "blink.user_timing", "cc", "devtools.timeline", recording.Screenshot, recording.Details, recording.Frames,
	recording.Scripts, recording.Sources, recording.Targets, "disabled-by-default-v8.cpu_profiler", "loading", "rail", "v8", "v8.execute",
}

// The most that screenshots may be, as in Chromium.
const (
	shotDimension = 4096
	shotCount     = 100_000
	shotBudget    = 500 * 500 * 4 * 450
)

func (t *tracing) start(c *Call) (any, error) {
	var in struct {
		Categories  *string `json:"categories"`
		Options     *string `json:"options"`
		Interval    float64 `json:"bufferUsageReportingInterval"`
		Mode        string  `json:"transferMode"`
		Format      string  `json:"streamFormat"`
		Compression string  `json:"streamCompression"`
		Config      *struct {
			Included []string `json:"includedCategories"`
			Excluded []string `json:"excludedCategories"`
		} `json:"traceConfig"`
		Size  *int `json:"screenshotMaxSize"`
		Count *int `json:"screenshotMaxCount"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	shots := recording.Shots{Size: 500, Most: 450}
	if in.Size != nil {
		shots.Size = *in.Size
	}
	if in.Count != nil {
		shots.Most = *in.Count
	}
	switch {
	case shots.Size <= 0 || shots.Size > shotDimension:
		return nil, invalid("screenshotMaxSize must be in [1, %d].", shotDimension)
	case shots.Most <= 0 || shots.Most > shotCount:
		return nil, invalid("screenshotMaxCount must be in [1, %d].", shotCount)
	case shots.Size*shots.Size*4*shots.Most > shotBudget:
		return nil, invalid("screenshotMaxSize^2 * 4 * screenshotMaxCount (%d) exceeds the per-session screenshot memory budget (%d).",
			shots.Size*shots.Size*4*shots.Most, shotBudget)
	case t.s.target.Watch().Trace.On() != nil:
		return nil, &Error{Code: serverError, Message: "Tracing has already been started (possibly in another tab)."}
	case in.Config != nil && (in.Categories != nil || in.Options != nil):
		return nil, invalid("Either trace config (preferred), or categories+options should be specified, but not both.")
	case in.Mode == "ReturnAsStream" && in.Format == "proto":
		return nil, &Error{Code: serverError, Message: "Gomium gives a recording only as JSON"}
	}
	t.how, t.every = "", time.Millisecond
	if in.Mode == "ReturnAsStream" {
		t.how = cmp.Or(in.Compression, "none")
	}
	list := ""
	if in.Config != nil {
		l := slices.Clone(in.Config.Included)
		for _, x := range in.Config.Excluded {
			l = append(l, "-"+x)
		}
		list = strings.Join(l, ",")
	} else if in.Categories != nil {
		list = *in.Categories
	}
	r := recording.NewRecorder(t.s.FrameID(), list)
	r.Shots = shots
	t.rec, t.ended, t.sent = r, make(chan struct{}), map[string]*fetch.Sent{}
	frames := []any{}
	if p := t.s.page; p != nil && p.Process() != 0 {
		frames = append(frames, p.TraceFrame(r))
	}
	r.Add(recording.Event{Name: "TracingStartedInBrowser", Cat: recording.Details, Ph: "I", At: clock.Now(), Process: recording.Browser, Thread: recording.Main,
		Args: recording.Args{"data": recording.Args{"frameTreeNodeId": 1, "frames": frames, "persistentIds": true}}})
	if p := t.s.page; p != nil && p.TraceFirst(r) {
		r.Shots.Most--
	}
	watch := t.s.target.Watch()
	watch.Trace.Set(r)
	if r.Wants(profilerCategory) {
		t.every = time.Millisecond
		if r.Wants(profilerCategory + ".hires") {
			t.every = 100 * time.Microsecond
		}
		t.s.sampling(t.every)
		t.deaf = watch.Begin(func(rt any) { t.follow(rt.(*js.Runtime)) })
	}
	t.page(t.s.page)
	t.leaves = watch.Trace.Follow(t.worker(r, t.every))
	t.quiet = watch.Listen(func(step any) { t.network(r, step) })
	if in.Interval > 0 {
		t.report(r, t.ended, time.Duration(max(in.Interval, 100)*float64(time.Millisecond)))
	}
	return nil, nil
}

// page is told of the page that is shown.
func (t *tracing) page(p *content.Page) {
	if t.rec == nil {
		return
	}
	if p == nil {
		return
	}
	p.Record(true)
	if p.Process() != 0 && (t.gcs == nil || t.gcs.process != p.Process()) {
		t.forget()
		t.gcs = traceCollections(t.rec, p.Process())
	}
	if t.deaf == nil || p.Runtime == nil {
		return
	}
	t.follow(p.Runtime)
	t.mu.Lock()
	t.parts[len(t.parts)-1].process = p.Process()
	t.mu.Unlock()
}

// report tells now and then how full the recorder is.
func (t *tracing) report(r *recording.Recorder, ended chan struct{}, every time.Duration) {
	var next func()
	next = func() {
		select {
		case <-ended:
			return
		default:
		}
		n, _ := r.Len()
		full := float64(n) / recording.MaxEvents
		t.s.Event("Tracing.bufferUsage", map[string]any{"percentFull": full, "eventCount": 0, "value": full})
		time.AfterFunc(every, next)
	}
	time.AfterFunc(every, next)
}

// stop ends the recording and throws it away.
func (t *tracing) stop() {
	if t.rec == nil {
		return
	}
	t.quiet()
	if t.deaf != nil {
		t.deaf()
		t.mu.Lock()
		if n := len(t.parts); n > 0 {
			t.s.sampler.Stop(t.parts[n-1].p)
		}
		t.parts, t.deaf = nil, nil
		t.mu.Unlock()
	}
	close(t.ended)
	t.forget()
	t.wait = t.leaves()
	t.s.target.Watch().Trace.Set(nil)
	if t.s.page != nil {
		t.s.page.Record(false)
	}
	t.rec = nil
}

// forget ends the recording of garbage collections.
func (t *tracing) forget() {
	if t.gcs != nil {
		t.gcs.ended.Store(true)
		t.gcs = nil
	}
}

// The functions that run, as V8 has them in a recording: one profile for each page.

const profilerCategory = "disabled-by-default-v8.cpu_profiler"

type tracedScripts struct {
	rt      *js.Runtime
	p       *v8.Profile
	process int // 0 for a page that was never shown
}

// follow begins a profile of the scripts of rt, and ends the one before.
func (t *tracing) follow(rt *js.Runtime) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n := len(t.parts); n > 0 {
		if t.parts[n-1].rt == rt {
			return
		}
		t.s.sampler.Stop(t.parts[n-1].p)
	}
	t.s.sampler.On(rt)
	t.parts = append(t.parts, &tracedScripts{rt: rt, p: t.s.sampler.Start()})
}

// profiled adds the profiles to the events.
func (t *tracing) profiled(r *recording.Recorder) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, one := range t.parts {
		if one.process == 0 {
			continue
		}
		addProfile(r, one.p, one.rt, fmt.Sprintf("0x%x", i+1), one.process, recording.Main)
	}
}

// addProfile adds the profile p of the scripts of rt to r.
func addProfile(r *recording.Recorder, p *v8.Profile, rt *js.Runtime, id string, process, thread int) {
	tree, seen := p.Tree()
	nodes := []any{}
	for i := range tree {
		n := &tree[i]
		kind := "other"
		if n.Script != nil {
			kind = "JS"
		}
		m := map[string]any{"id": i + 1, "callFrame": tracedFrame{frameOf(n, rt), kind}}
		if n.Parent != 0 {
			m["parent"] = n.Parent
		}
		nodes = append(nodes, m)
	}
	samples, deltas := sampleTimes(seen)
	add := func(name string, at time.Time, data recording.Args) {
		r.Add(recording.Event{Name: name, Cat: profilerCategory, Ph: "P", At: at, ID: id, Process: process, Thread: thread, Args: recording.Args{"data": data}})
	}
	add("Profile", p.Begun(), recording.Args{"startTime": recording.Micros(p.Begun()), "source": "Internal"})
	add("ProfileChunk", clock.Now(), recording.Args{"source": "Internal", "cpuProfile": map[string]any{"nodes": nodes, "samples": samples}, "timeDeltas": deltas})
}

// slowWorker is how long the end of a recording waits for the workers' part of it.
const slowWorker = 2 * time.Second

// worker records the workers of the page in r, each on its own goroutine.
func (t *tracing) worker(r *recording.Recorder, every time.Duration) recording.Follower {
	return func(w *recording.Thread) func() {
		rt := w.Runtime.(*js.Runtime)
		rt.Record(true)
		w.Page.Now(r, "TracingSessionIdForWorker", recording.Details, recording.Args{"data": recording.Args{
			"url": w.URL, "workerId": w.ID, "workerThreadId": w.Page.Thread, "frame": w.Page.Around().Frame(r)}})
		if !r.Wants(profilerCategory) {
			return func() { rt.Record(false) }
		}
		sampler := js.NewSampler()
		sampler.Every(every)
		sampler.On(rt)
		p := sampler.Start()
		return func() {
			sampler.Stop(p)
			sampler.On(nil)
			addProfile(r, p, rt, fmt.Sprintf("0x%x", w.Page.Thread), w.Page.Process, w.Page.Thread)
			rt.Record(false)
		}
	}
}

type tracedFrame struct {
	callFrame
	Kind string `json:"codeType"`
}

func (t *tracing) sync(c *Call) (any, error) {
	var in struct {
		ID string `json:"syncId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if t.rec == nil {
		return nil, &Error{Code: serverError, Message: "Tracing is not started"}
	}
	t.rec.Add(recording.Event{Name: "clock_sync", Cat: "__metadata", Ph: "c", At: clock.Now(), Process: recording.Browser, Thread: recording.Main, Args: recording.Args{"sync_id": in.ID}})
	return nil, nil
}

func (t *tracing) end(c *Call) (any, error) {
	r := t.rec
	if r == nil {
		return nil, &Error{Code: serverError, Message: "Tracing is not started"}
	}
	t.profiled(r)
	t.stop()
	how, agent := t.how, ""
	if t.s.page != nil {
		agent = t.s.page.UserAgent()
	}
	answer := c.Later()
	answer(nil, nil)
	wait := t.wait
	// The page goes on meanwhile: pictures and long lists take time.
	time.AfterFunc(0, func() {
		wait(slowWorker)
		_, full := r.Len()
		l := r.Take()
		done := map[string]any{"dataLossOccurred": full}
		t.s.guard("Tracing", func() {
			if how == "" {
				t.tell(l)
				return
			}
			done["stream"], done["traceFormat"], done["streamCompression"] = t.s.stream(traceFile(l, agent, how == "gzip")), "json", how
		})
		t.s.Event("Tracing.tracingComplete", done)
	})
	return nil, nil
}

// settle gives the events of the network to the pages that asked: a document's own
// request comes before there is a page.
func settle(l []recording.Event) {
	at := 0
	for i := range l {
		if l[i].Process == 0 {
			l[i].Process = cmp.Or(at, recording.Browser)
		} else if l[i].Process != recording.Browser && at == 0 {
			at = l[i].Process
		}
	}
	for _, e := range l {
		data, _ := e.Args["data"].(recording.Args)
		if main, _ := data["isLoadingMainFrame"].(bool); e.Name != "navigationStart" || !main {
			continue
		}
		for i := range l {
			if d, ok := l[i].Args["data"].(recording.Args); ok && d["requestId"] != nil && !l[i].At.Before(e.At) {
				l[i].Process = e.Process
			}
		}
	}
}

// pauses has each garbage collection end before it would cross the begin or end of what the
// thread does. Go knows only to a step of the system's clock when it was, up to 2 ms, and
// the front end leaves out what lies half in another event.
func pauses(l []recording.Event) {
	for i := range l {
		g := &l[i]
		if g.Name != "MajorGC" || g.Ph != "X" {
			continue
		}
		for j := range l {
			o := &l[j]
			if j == i || o.Ph != "X" || o.Thread != g.Thread || o.Process != g.Process {
				continue
			}
			end, ends := g.At.Add(g.Dur), o.At.Add(o.Dur)
			switch {
			case !o.At.After(g.At) && ends.After(g.At) && ends.Before(end):
				g.Dur = ends.Sub(g.At)
			case o.At.After(g.At) && o.At.Before(end) && ends.After(end):
				g.Dur = o.At.Sub(g.At)
			}
		}
	}
}

// piece is about how many bytes of events one message has.
const piece = 256 << 10

func (t *tracing) tell(l []recording.Event) {
	settle(l)
	outerFirst(l)
	list := []any{}
	size := 0
	send := func() {
		if len(list) > 0 {
			t.s.Event("Tracing.dataCollected", map[string]any{"value": list})
		}
		list, size = []any{}, 0
	}
	events(l, func(b json.RawMessage) {
		list = append(list, b)
		if size += len(b); size > piece {
			send()
		}
	})
	send()
}

// traceFile is a recording as a file of its own.
func traceFile(l []recording.Event, agent string, zipped bool) []byte {
	var b bytes.Buffer
	between := "{\"traceEvents\":[\n"
	events(l, func(e json.RawMessage) {
		b.WriteString(between)
		b.Write(e)
		between = ",\n"
	})
	about, _ := json.Marshal(map[string]any{"user-agent": agent})
	b.WriteString("\n],\"metadata\":")
	b.Write(about)
	b.WriteString("}")
	if !zipped {
		return b.Bytes()
	}
	var small bytes.Buffer
	z := gzip.NewWriter(&small)
	_, _ = z.Write(b.Bytes())
	_ = z.Close()
	return small.Bytes()
}

// events gives add those of a recording, with the names of its processes first.
func events(l []recording.Event, give func(json.RawMessage)) {
	settle(l)
	pauses(l)
	nest(l)
	add := func(m map[string]any) {
		if b, err := json.Marshal(m); err == nil {
			give(b)
		}
	}
	name := func(what string, process, thread int, is string) {
		add(map[string]any{"name": what, "cat": "__metadata", "ph": "M", "ts": 0, "pid": process, "tid": thread, "args": map[string]any{"name": is}})
	}
	name("process_name", recording.Browser, 0, "Browser")
	name("thread_name", recording.Browser, recording.Main, "CrBrowserMain")
	known, others := map[int]bool{recording.Browser: true}, map[[2]int]bool{}
	for i := range l {
		if n := l[i].Process; !known[n] {
			known[n] = true
			name("process_name", n, 0, "Renderer")
			name("thread_name", n, recording.Main, "CrRendererMain")
			name("thread_name", n, recording.Compositor, "Compositor")
		}
		if t := [2]int{l[i].Process, l[i].Thread}; t[1] >= recording.Rasterizer && !others[t] {
			others[t] = true
			is := "DedicatedWorker thread"
			if t[1] < recording.FirstWorker {
				is = "CompositorTileWorker" + strconv.Itoa(t[1]-recording.Rasterizer+1)
			}
			name("thread_name", t[0], t[1], is)
		}
	}
	for i := range l {
		add(eventJSON(&l[i]))
	}
}

// outerFirst sorts the events by time as the front end does, and has of two that begin and
// end in the same microsecond the outer one first: that was recorded later.
func outerFirst(l []recording.Event) {
	slices.Reverse(l)
	slices.SortStableFunc(l, func(a, b recording.Event) int {
		return cmp.Or(cmp.Compare(recording.Micros(a.At), recording.Micros(b.At)), cmp.Compare(eventMicros(&b), eventMicros(&a)))
	})
	for i := 0; i < len(l); { // what has no duration stays in the order it came
		j := i + 1
		if l[i].Ph != "X" {
			for j < len(l) && l[j].Ph != "X" && recording.Micros(l[j].At) == recording.Micros(l[i].At) {
				j++
			}
			slices.Reverse(l[i:j])
		}
		i = j
	}
}

// nest has no event of a thread end inside another one that began later. A frame is loaded
// beside the scripts of its page, where Chromium has one after the other; the front end and
// Lighthouse take that for granted. The first of two such ends where the other begins.
func nest(l []recording.Event) {
	order := make([]*recording.Event, 0, len(l))
	for i := range l {
		if l[i].Ph == "X" {
			order = append(order, &l[i])
		}
	}
	slices.SortStableFunc(order, func(a, b *recording.Event) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(b.Dur, a.Dur))
	})
	open := map[[2]int][]*recording.Event{}
	for _, e := range order {
		id := [2]int{e.Process, e.Thread}
		around := open[id]
		for n := len(around); n > 0; n-- {
			o := around[n-1]
			if end := o.At.Add(o.Dur); end.After(e.At) {
				if !end.Before(e.At.Add(e.Dur)) {
					break
				}
				o.Dur = e.At.Sub(o.At)
			}
			around = around[:n-1]
		}
		open[id] = append(around, e)
	}
}

// eventMicros is how long e takes, in microseconds of the recording's clock: rounded so that an
// event ends no later than the one around it. It is -1 for a moment.
func eventMicros(e *recording.Event) int64 {
	if e.Ph != "X" {
		return -1
	}
	return recording.Micros(e.At.Add(e.Dur)) - recording.Micros(e.At)
}

func eventJSON(e *recording.Event) map[string]any {
	args := e.Args
	if args == nil {
		args = recording.Args{}
	}
	if shot, ok := args["snapshot"].(*image.YCbCr); ok {
		var b bytes.Buffer
		_ = jpeg.Encode(&b, shot, &jpeg.Options{Quality: 80})
		shown := maps.Clone(args)
		shown["snapshot"] = base64.StdEncoding.EncodeToString(b.Bytes())
		args = shown
	}
	m := map[string]any{"name": e.Name, "cat": e.Cat, "ph": e.Ph, "ts": recording.Micros(e.At), "pid": e.Process, "tid": e.Thread, "args": args}
	switch e.Ph {
	case "X":
		m["dur"] = eventMicros(e)
	case "I", "R":
		m["s"] = "t"
	}
	if e.ID != "" {
		if m["id"] = e.ID; e.Name != "EventTiming" && (e.Ph == "b" || e.Ph == "n" || e.Ph == "e") { // a track of the process
			delete(m, "id")
			m["id2"] = map[string]any{"local": e.ID}
		}
	}
	return m
}

// askedFor is who asked for s, as Chromium's SetInitiator has it.
func askedFor(s *fetch.Sent) recording.Args {
	by := recording.Args{"type": "other", "fetchType": ""}
	switch s.Kind {
	case "style":
		by["fetchType"] = "link"
	case "image":
		by["fetchType"] = "img"
	case "xhr":
		by["fetchType"] = "xmlhttprequest"
	case "":
		by["fetchType"] = "fetch"
	case "font":
		by["fetchType"] = "css"
	case "script", "video", "audio", "track", "iframe":
		by["fetchType"] = s.Kind
	}
	if s.By == nil {
		return by
	}
	if by["type"] = s.By.Type; s.By.URL != "" {
		by["url"] = s.By.URL
	}
	if s.By.Line > 0 {
		by["lineNumber"], by["columnNumber"] = s.By.Line-1, s.By.Col-1
	}
	return by
}

// network records what the fetcher tells of, on any goroutine; Watch has it be one at a time.
// settle says later which process the events are of.
func (t *tracing) network(r *recording.Recorder, step any) {
	add := func(name string, at time.Time, data recording.Args) {
		r.Add(recording.Event{Name: name, Cat: recording.Timeline, Ph: "I", At: at, Thread: recording.Main, Args: recording.Args{"data": data}})
	}
	switch s := step.(type) {
	case *fetch.Sent:
		t.sent[s.ID] = s
		kind := resourceType(s.Kind)
		switch kind {
		case "XHR", "Fetch", "EventSource":
			kind = "Other" // as in Chromium, unlike Network
		}
		data := recording.Args{"requestId": s.ID, "frame": cmp.Or(s.Frame, r.Frame), "url": s.URL, "requestMethod": s.Method, "priority": priority(s), "resourceType": kind,
			"fetchPriorityHint": "auto"}
		if r.Wants(recording.Stacks) {
			data["sampleTraceId"] = recording.Sample()
		}
		if s.Kind == "document" {
			add("ResourceWillSendRequest", s.At, recording.Args{"requestId": s.ID})
		} else {
			data["initiator"], data["isLinkPreload"], data["renderBlocking"] = askedFor(s), s.By != nil && s.By.Preload, blocking(s)
		}
		add("ResourceSendRequest", s.At, data)
	case *fetch.Answered:
		q := t.sent[s.ID]
		if q == nil || s.Barred {
			return
		}
		if s.Kept == "memory" {
			add("ResourceMarkAsCached", s.At, recording.Args{"requestId": s.ID})
		}
		kind, _, _ := strings.Cut(s.Header.Get("Content-Type"), ";")
		data := recording.Args{"requestId": s.ID, "frame": cmp.Or(q.Frame, r.Frame), "statusCode": s.Status, "mimeType": strings.ToLower(strings.TrimSpace(kind)), "encodedDataLength": 0,
			"fromCache": s.Kept != "", "fromServiceWorker": false, "protocol": s.Protocol, "headers": pairs(s.Header, spelling(s.Protocol)),
			"responseTime": float64(s.At.UnixMicro()) / 1000, "connectionId": 0, "connectionReused": false}
		if s.Kept == "" {
			wait := float64(s.At.Sub(q.At).Microseconds()) / 1000
			data["timing"] = recording.Args{"requestTime": recording.Seconds(q.At), "proxyStart": -1, "proxyEnd": -1, "dnsStart": -1, "dnsEnd": -1, "connectStart": -1, "connectEnd": -1,
				"sslStart": -1, "sslEnd": -1, "workerStart": -1, "workerReady": -1, "sendStart": 0, "sendEnd": 0, "pushStart": 0, "pushEnd": 0,
				"receiveHeadersStart": wait, "receiveHeadersEnd": wait}
		}
		add("ResourceReceiveResponse", s.At, data)
	case *fetch.Came:
		if q := t.sent[s.ID]; q != nil {
			add("ResourceReceivedData", s.At, recording.Args{"requestId": s.ID, "frame": cmp.Or(q.Frame, r.Frame), "encodedDataLength": s.Bytes})
		}
	case *fetch.Ended:
		if t.sent[s.ID] != nil {
			delete(t.sent, s.ID)
			add("ResourceFinish", s.At, recording.Args{"requestId": s.ID, "didFail": s.Err != nil, "encodedDataLength": s.WireBytes, "decodedBodyLength": len(s.Body), "finishTime": recording.Seconds(s.At)})
		}
	}
}

// blocking is GetRenderBlockingStringFromBehavior.
func blocking(s *fetch.Sent) string {
	how := ""
	if s.By != nil {
		how = s.By.Blocks
	}
	switch how {
	case "Blocking":
		return "blocking"
	case "NonBlockingDynamic":
		return "dynamically_injected_non_blocking"
	case "InBodyParserBlocking":
		return "in_body_parser_blocking"
	case "PotentiallyBlocking":
		return "potentially_blocking"
	}
	return "non_blocking"
}

func pairs(h http.Header, spell func(string) string) []recording.Args {
	l := []recording.Args{}
	for name, values := range h {
		for _, v := range values {
			l = append(l, recording.Args{"name": spell(name), "value": v})
		}
	}
	return l
}
