package devtools

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	v8value "github.com/darianmavgo/gomium/web/v8/value"
)

// Animation: the Animations panel (blink's inspector_animation_agent.cc). Not there
// yet: those of CSS that follow scrolling, which scripts don't see either.

func init() { Register("Animation", newAnimation) }

type animation struct {
	s     *Session
	on    bool
	stop  func()
	rate  float64
	pages []*content.Page // whose animations are told of
	ids   map[motionID]string
	last  int
	css   map[string]string
	was   map[string]*motionSeen
	of    map[string]motionID // those the client was told of
	gone  map[string]bool     // those it has released
	soon  map[string]bool     // an update of them is on its way
}

type motionID struct {
	page *content.Page
	id   int
}

// motionSeen is what the client knows of an animation, or would if it had begun.
type motionSeen struct {
	state   string
	start   float64
	effect  string
	frames  string
	count   int
	line    string
	current *content.MotionInfo
}

func newAnimation(s *Session) Part {
	a := &animation{s: s, rate: 1, ids: map[motionID]string{}, css: map[string]string{}}
	a.forget()
	return Part{
		Commands: Commands{
			"enable":            func(*Call) (any, error) { a.enable(); return nil, nil },
			"disable":           func(*Call) (any, error) { a.disable(); return nil, nil },
			"getPlaybackRate":   func(*Call) (any, error) { return fields{"playbackRate": a.pace()}, nil },
			"setPlaybackRate":   a.setPlaybackRate,
			"getCurrentTime":    a.getCurrentTime,
			"setPaused":         a.setPaused,
			"seekAnimations":    a.seekAnimations,
			"releaseAnimations": a.releaseAnimations,
			"setTiming":         a.setTiming,
			"resolveAnimation":  a.resolve,
		},
		Page: func(*content.Page) {
			clear(a.ids)
			clear(a.css)
			a.forget()
			a.pages = nil
			a.setPace(a.rate)
			if a.on {
				a.watch(false)
			}
		},
		Close: a.disable,
	}
}

func (a *animation) forget() {
	a.was, a.of, a.gone, a.soon = map[string]*motionSeen{}, map[string]motionID{}, map[string]bool{}, map[string]bool{}
}

// all are the page and the pages in its frames.
func (a *animation) all() (l []*content.Page) {
	var add func(p *content.Page)
	add = func(p *content.Page) {
		if p == nil || p.Doc == nil {
			return
		}
		l = append(l, p)
		p.Frames(func(_ *dom.Node, sub *content.Page) { add(sub) })
	}
	add(a.s.page)
	return l
}

func (a *animation) enable() {
	if a.on {
		return
	}
	a.on = true
	a.stop = a.s.target.Watch().Listen(func(step any) {
		if t, ok := step.(*content.FrameStep); ok && (t.Event == "frameNavigated" || t.Event == "frameStoppedLoading") {
			a.s.target.Do(func(p *content.Page) {
				if a.on && p == a.s.page && !a.s.over { // the page in the frame is a new one
					a.pages = slices.DeleteFunc(a.pages, func(p *content.Page) bool { return p.Doc == nil })
					a.watch(false)
				}
			})
		}
	})
	a.watch(true)
}

func (a *animation) disable() {
	a.setPace(1)
	if a.on = false; a.stop != nil {
		a.stop()
		a.stop = nil
	}
	for _, p := range a.pages {
		p.SpyMotions(nil)
	}
	a.pages = nil
	a.forget()
}

// watch begins to hear of the animations, and tells of those that go on already. When the
// client enables the domain, those of the page itself count as started even if they are still
// pending. In a page that came later they start with their start time, as in Chromium, which
// hears of them from their first moment.
func (a *animation) watch(enables bool) {
	for i, p := range a.all() {
		if slices.Contains(a.pages, p) {
			continue
		}
		a.pages = append(a.pages, p)
		there := p.SpyMotions(func(m *content.MotionInfo, made bool) { a.see(p, m, made) })
		if enables && i > 0 {
			continue
		}
		for _, m := range there {
			id := a.id(p, m.ID)
			if !enables {
				if a.was[id] == nil {
					a.see(p, m, true)
					a.see(p, m, false)
				}
				continue
			}
			if m.State != "running" && m.State != "finished" {
				p.Runtime.After(20*time.Millisecond, func() { // with the next frame
					if a.on && a.was[id] == nil {
						a.see(p, m, false)
					}
				})
				continue
			}
			if a.gone[id] || a.of[id].page != nil {
				continue
			}
			seen := a.was[id]
			if seen == nil {
				seen = &motionSeen{}
				a.was[id] = seen
			}
			seen.differs(m)
			a.of[id] = motionID{p, m.ID}
			a.s.Event("Animation.animationCreated", fields{"id": id})
			a.s.Event("Animation.animationStarted", fields{"animation": a.say(id, m)})
		}
	}
}

func (a *animation) id(p *content.Page, id int) string {
	k := motionID{p, id}
	if a.ids[k] == "" {
		a.last++
		a.ids[k] = strconv.Itoa(a.last)
	}
	return a.ids[k]
}

// see is told of an animation, that it was made or that something of it is new.
func (a *animation) see(p *content.Page, m *content.MotionInfo, made bool) {
	id := a.id(p, m.ID)
	if made {
		if m.Pending { // else its first change says that it is
			a.was[id] = &motionSeen{state: "pending", current: m}
		}
		a.s.Event("Animation.animationCreated", fields{"id": id})
		return
	}
	if a.gone[id] {
		return
	}
	state, old := m.State, "idle"
	if m.Pending {
		state = "pending"
	}
	seen := a.was[id]
	if seen == nil {
		seen = &motionSeen{}
		a.was[id] = seen
	} else {
		old = seen.state
	}
	seen.state = state
	if state == "pending" {
		return
	}
	runs := state == "running" || state == "finished"
	if old != state {
		if !runs {
			a.s.Event("Animation.animationCanceled", fields{"id": id})
		} else if a.of[id].page == nil {
			seen.differs(m)
			a.of[id] = motionID{p, m.ID}
			a.s.Event("Animation.animationStarted", fields{"animation": a.say(id, m)})
		}
	}
	if !runs {
		seen.current = m
		return
	}
	if seen.differs(m) && !a.soon[id] {
		a.soon[id] = true
		soon := a.soon
		p.Runtime.After(50*time.Millisecond, func() {
			if !soon[id] {
				return
			}
			delete(soon, id)
			if now := seen.current; a.of[id].page != nil && (now.State == "running" || now.State == "finished") {
				a.s.Event("Animation.animationUpdated", fields{"animation": a.say(id, now)})
			}
		})
	}
}

// differs takes over what m is now, and reports whether the client has to hear of it.
func (w *motionSeen) differs(m *content.MotionInfo) (news bool) {
	set := func(old *string, now string) {
		news = news || *old != now
		*old = now
	}
	state := m.State
	if m.Pending {
		state = "pending"
	}
	set(&w.state, state)
	if at := begun(m); w.start != at {
		w.start, news = at, true
	}
	if m.Effect {
		set(&w.effect, fmt.Sprint(m.Duration, m.Delay, m.EndDelay, m.Times, m.Easing))
		frames := fmt.Sprint(m.Offsets, m.Easings)
		news = news || w.frames != frames && w.count != 0
		w.frames, w.count = frames, len(m.Offsets)
	}
	if m.Lined {
		set(&w.line, fmt.Sprint(m.Offset, m.OffsetEnd))
	}
	w.current = m
	return news
}

func begun(m *content.MotionInfo) float64 {
	if math.IsNaN(m.Start) {
		return 0
	}
	return math.Round(m.Start*1000) / 1000
}

// later is how many milliseconds after the clock of the page that of p, a page in a frame,
// began. The client gets all times by the page's.
func (a *animation) later(p *content.Page) float64 {
	top := a.s.page
	if p == nil || p == top || p.Runtime == nil || top.Runtime == nil {
		return 0
	}
	now := time.Now()
	here, ok := top.Runtime.At(now)
	there, too := p.Runtime.At(now)
	if !ok || !too {
		return 0
	}
	return here - there
}

func (a *animation) say(id string, m *content.MotionInfo) fields {
	kind := []string{"WebAnimation", "CSSAnimation", "CSSTransition"}[m.Kind]
	out := fields{
		"id": id, "name": m.Name, "pausedState": m.State == "paused", "playState": m.State, "playbackRate": m.Rate,
		"startTime": begun(m), "currentTime": orNull(m.Current), "type": kind,
	}
	if p := a.of[id].page; !m.Lined && !math.IsNaN(m.Start) {
		out["startTime"] = math.Round((m.Start+a.later(p))*1000) / 1000
	}
	if m.Kind != 0 {
		if a.css[id] == "" {
			a.css[id] = cssID(kind, m)
		}
		out["cssId"] = a.css[id]
	}
	if m.Effect {
		e := fields{
			"delay": m.Delay, "endDelay": m.EndDelay, "iterationStart": m.From, "duration": m.Duration,
			"direction": m.Direction, "fill": m.Fill, "easing": m.Easing,
		}
		if !math.IsInf(m.Times, 0) {
			e["iterations"] = m.Times
		}
		if m.Target != nil {
			e["backendNodeId"] = a.s.Nodes().Backend(m.Target)
		}
		if m.Kind != 2 {
			frames := []fields{}
			for i, at := range m.Offsets {
				frames = append(frames, fields{"offset": v8value.NumberToString(at*100) + "%", "easing": m.Easings[i]})
			}
			e["keyframesRule"] = fields{"keyframes": frames}
		}
		out["source"] = e
	}
	if m.Lined && m.Scroller != nil {
		l := fields{"sourceNodeId": a.s.Nodes().Backend(m.Scroller), "axis": "vertical"}
		if m.Across {
			l["axis"] = "horizontal"
		}
		if !math.IsNaN(m.Offset) {
			l["startOffset"], l["endOffset"] = m.Offset, m.OffsetEnd
		}
		if m.Subject != nil {
			l["subjectNodeId"] = a.s.Nodes().Backend(m.Subject)
		}
		out["viewOrScrollTimeline"] = l
	}
	return out
}

func orNull(v float64) any {
	if math.IsNaN(v) {
		return nil
	}
	return v
}

// cssID is the same for animations of the same styles, by which the panel puts them
// together. Chromium makes it of the rules that they come from, this of what those
// say.
func cssID(kind string, m *content.MotionInfo) string {
	h := sha256.Sum256(fmt.Appendln(nil, kind, m.CSS, m.Duration, m.Delay, m.Times, m.Direction, m.Fill, m.Easing, m.Easings))
	return base64.StdEncoding.EncodeToString(h[:10])
}

func (a *animation) pace() float64 {
	if a.s.page == nil {
		return a.rate
	}
	return a.s.page.MotionRate()
}

func (a *animation) setPace(rate float64) {
	for _, p := range a.all() {
		p.SetMotionRate(rate)
	}
	a.rate = rate
}

func (a *animation) setPlaybackRate(c *Call) (any, error) {
	var v struct{ PlaybackRate float64 }
	if err := c.Bind(&v); err != nil {
		return nil, err
	}
	if far := math.Abs(v.PlaybackRate); far != 0 && (far < 1e-6 || far > 1e6) {
		return nil, invalid("playbackRate must be 0 or have a magnitude between 1e-6 and 1e6")
	}
	a.setPace(v.PlaybackRate)
	return nil, nil
}

// steer does something with the animations ids, one after the other.
func (a *animation) steer(ids []string, do func(i int, of motionID)) error {
	for i, id := range ids {
		of := a.of[id]
		if of.page == nil {
			return &Error{Code: serverError, Message: "Could not find animation with given id"}
		}
		do(i, of)
	}
	return nil
}

func (a *animation) getCurrentTime(c *Call) (any, error) {
	var v struct{ ID string }
	if err := c.Bind(&v); err != nil {
		return nil, err
	}
	var now any
	err := a.steer([]string{v.ID}, func(_ int, of motionID) {
		if at, ok := of.page.SteerMotion(of.id, "time"); ok {
			now = at
		}
	})
	if err != nil {
		return nil, err
	}
	return fields{"currentTime": now}, nil
}

func (a *animation) setPaused(c *Call) (any, error) {
	var v struct {
		Animations []string
		Paused     bool
	}
	if err := c.Bind(&v); err != nil {
		return nil, err
	}
	do := "play"
	if v.Paused {
		do = "pause"
	}
	return nil, a.steer(v.Animations, func(_ int, of motionID) { of.page.SteerMotion(of.id, do) })
}

func (a *animation) seekAnimations(c *Call) (any, error) {
	var v struct {
		Animations   []string
		CurrentTime  *float64
		CurrentTimes []float64
	}
	if err := c.Bind(&v); err != nil {
		return nil, err
	}
	if (v.CurrentTime != nil) == (v.CurrentTimes != nil) {
		return nil, &Error{Code: invalidRequest, Message: "Only one of current_time or current_times may be set."}
	}
	if v.CurrentTimes == nil {
		v.CurrentTimes = slices.Repeat([]float64{*v.CurrentTime}, len(v.Animations))
	} else if len(v.CurrentTimes) != len(v.Animations) {
		return nil, &Error{Code: invalidRequest, Message: "current_times should be the same size as animation_ids."}
	}
	return nil, a.steer(v.Animations, func(i int, of motionID) { of.page.SteerMotion(of.id, "seek", v.CurrentTimes[i]) })
}

func (a *animation) releaseAnimations(c *Call) (any, error) {
	var v struct{ Animations []string }
	if err := c.Bind(&v); err != nil {
		return nil, err
	}
	for _, id := range v.Animations {
		delete(a.of, id)
		delete(a.was, id)
		delete(a.soon, id)
		a.gone[id] = true
	}
	return nil, nil
}

// resolve gives the client the Animation itself, for its console.
func (a *animation) resolve(c *Call) (any, error) {
	var in struct {
		ID string `json:"animationId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if err := need(c, "animationId"); err != nil {
		return nil, err
	}
	var o *RemoteObject
	var failed error
	if err := a.steer([]string{in.ID}, func(_ int, of motionID) {
		w, err := a.s.run.world()
		if err != nil || w.page != of.page { // that of a frame has no world here
			failed = &Error{Code: serverError, Message: "Element not associated with a document."}
			return
		}
		w.release("animation")
		w.page.Runtime.Do(false, 0, func(ctx context.Context) {
			var v v8value.Value
			if v, failed = w.page.Runtime.MotionValue(ctx, of.id); failed == nil {
				o, failed = w.remote(v, "animation", idOnly)
			}
		})
	}); err != nil {
		return nil, err
	}
	if failed != nil {
		return nil, failed
	}
	return fields{"remoteObject": o}, nil
}

func (a *animation) setTiming(c *Call) (any, error) {
	var v struct {
		AnimationID     string
		Duration, Delay float64
	}
	if err := c.Bind(&v); err != nil {
		return nil, err
	}
	return nil, a.steer([]string{v.AnimationID}, func(_ int, of motionID) { of.page.SteerMotion(of.id, "timing", v.Duration, v.Delay) })
}
