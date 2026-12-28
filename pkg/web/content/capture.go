package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/webrtc"
	"github.com/darianmavgo/puremedia/yuv"
)

// The camera and the microphone, which pages have from
// navigator.mediaDevices.getUserMedia. A device is opened only once the person
// has allowed it to the site, and closes with the last track, with the page, or
// when the answer is taken back.

const (
	Camera     = "camera"
	Microphone = "microphone"
)

// MediaTrackDesc describes a camera or microphone, or a track from one.
type MediaTrackDesc struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // videoinput, audioinput; of a track video, audio
	Label      string `json:"label"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	FrameRate  int    `json:"frameRate,omitempty"`
	SampleRate int    `json:"sampleRate,omitempty"`
}

// MediaProvider is the machine's cameras and microphones. Its streams last until
// f returns false, ctx ends or the device fails.
type MediaProvider interface {
	EnumerateDevices() []MediaTrackDesc
	StreamCamera(ctx context.Context, device string, f func(*yuv.Image) bool) error
	StreamMicrophone(ctx context.Context, device string, f func(samples []float32, channels, rate int) bool) error
}

// capture is one device that the page uses, as a track.
type capture struct {
	stop    context.CancelFunc
	off     atomic.Bool // its track isn't enabled: black, or silence
	frames  atomic.Int64
	posting atomic.Bool // a frame is on its way to the page

	mu   sync.Mutex
	last image.Image
	in   []*dom.Node // the elements that show it
	taps []*tap      // the recorders (webrecord.go)
}

type captures struct {
	mu   sync.Mutex
	byID map[string]*capture
}

func (c *captures) get(id string) *capture {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byID[id]
}

func (c *captures) any() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.byID) > 0
}

// stop closes every device: the page goes.
func (c *captures) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, one := range c.byID {
		one.stop()
	}
}

// failure is what a DOMException says.
type failure struct{ name, message string }

// getUserMedia asks for the devices and answers the script's promise id.
func (p *Page) getUserMedia(id int, video, audio bool) {
	done := func(tracks []MediaTrackDesc, f failure) {
		b, _ := json.Marshal(tracks)
		p.post(func() { _, _ = p.Runtime.Call("__gumDone", id, string(b), f.name, f.message) })
	}
	p.spawn(func(context.Context) {
		done(p.openDevices(p.ctxOrBG(), video, audio))
	})
}

func (p *Page) openDevices(ctx context.Context, video, audio bool) ([]MediaTrackDesc, failure) {
	var want []MediaTrackDesc
	var kinds []string
	var all []MediaTrackDesc
	if p.media != nil {
		all = p.media.EnumerateDevices()
	}
	for _, k := range []struct {
		on           bool
		device, kind string
	}{{audio, "audioinput", Microphone}, {video, "videoinput", Camera}} { // in the order of Chromium's question
		if !k.on {
			continue
		}
		i := slices.IndexFunc(all, func(d MediaTrackDesc) bool { return d.Kind == k.device })
		if i < 0 {
			return nil, failure{"NotFoundError", "Requested device not found"}
		}
		want, kinds = append(want, all[i]), append(kinds, k.kind)
	}
	if !p.asks.ask(ctx, kinds...) {
		return nil, failure{"NotAllowedError", "Permission denied"}
	}
	var out []MediaTrackDesc
	for i, d := range want {
		t, err := p.openDevice(ctx, d, kinds[i])
		if err != nil {
			for _, t := range out {
				p.stopTrack(t.ID)
			}
			what := "video"
			if kinds[i] == Microphone {
				what = "audio"
			}
			return nil, failure{"NotReadableError", "Could not start " + what + " source"}
		}
		out = append(out, t)
	}
	return out, failure{}
}

// openDevice starts d and waits for the first that it gives.
func (p *Page) openDevice(ctx context.Context, d MediaTrackDesc, kind string) (MediaTrackDesc, error) {
	ctx, stop := context.WithCancel(ctx)
	c, id := &capture{stop: stop}, newClientID()
	t := MediaTrackDesc{ID: id, Label: d.Label}
	began, ended := make(chan struct{}), make(chan error, 1)
	p.captures.mu.Lock()
	if p.captures.byID == nil {
		p.captures.byID = map[string]*capture{}
	}
	p.captures.byID[id] = c
	p.captures.mu.Unlock()
	unused := func() {}
	if p.asks.Using != nil {
		unused = p.asks.Using(p.asks.site, kind, stop)
	}
	p.spawn(func(context.Context) {
		var err error
		first := true
		begin := func() {
			if first {
				first = false
				close(began)
			}
		}
		if kind == Camera {
			t.Kind, t.FrameRate = "video", 30
			err = p.media.StreamCamera(ctx, d.ID, func(im *yuv.Image) bool {
				if first {
					t.Width, t.Height = im.Width, im.Height
				}
				c.show(p, im)
				begin()
				return ctx.Err() == nil
			})
		} else {
			t.Kind = "audio"
			err = p.media.StreamMicrophone(ctx, d.ID, func(samples []float32, channels, rate int) bool {
				if first {
					t.SampleRate = rate
				}
				if c.off.Load() {
					samples = make([]float32, len(samples))
				}
				if c.tapped() {
					c.giveSound(slices.Clone(samples), channels, rate)
				}
				if rtc := p.rtcSend.Load(); rtc != nil {
					rtc.SendAudio(id, webrtc.MixToMono(samples, channels), rate)
				}
				begin()
				return ctx.Err() == nil
			})
		}
		stop()
		unused()
		p.captures.mu.Lock()
		delete(p.captures.byID, id)
		p.captures.mu.Unlock()
		ended <- err
		p.post(func() { _, _ = p.Runtime.Call("__trackEnded", id) })
	})
	select {
	case <-began:
		return t, nil
	case err := <-ended:
		if err == nil {
			err = context.Canceled
		}
		return t, err
	}
}

// show has the elements of the track show im.
func (c *capture) show(p *Page, im *yuv.Image) {
	c.mu.Lock()
	recorded := len(c.taps) > 0
	c.mu.Unlock()
	if c.posting.Load() && !recorded {
		c.frames.Add(1)
		return // the page is behind
	}
	if pic, err := webrtc.YUVToNRGBA(im); err == nil {
		c.showPicture(p, pic)
	}
}

// showPicture has the elements and the recorders of the track get pic, which
// isn't changed any more, or black if the track is off.
func (c *capture) showPicture(p *Page, pic *image.NRGBA) {
	if c.frames.Add(1) == 1 {
		defer p.post(func() { c.ready(p) })
	}
	if c.off.Load() {
		pic = image.NewNRGBA(image.Rect(0, 0, pic.Rect.Dx(), pic.Rect.Dy()))
		for i := 3; i < len(pic.Pix); i += 4 {
			pic.Pix[i] = 0xff
		}
	}
	c.mu.Lock()
	c.last = pic
	in := slices.Clone(c.in)
	c.mu.Unlock()
	c.give(piece{pic: pic, at: time.Now()})
	if len(in) == 0 || c.posting.Load() {
		return
	}
	c.posting.Store(true)
	p.post(func() {
		c.posting.Store(false)
		for _, n := range in {
			p.showPicture(n, pic)
		}
	})
}

// shownIn is whether n shows a track.
func (c *captures) shownIn(n *dom.Node) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.byID {
		t.mu.Lock()
		in := slices.Contains(t.in, n)
		t.mu.Unlock()
		if in {
			return true
		}
	}
	return false
}

// ready tells the elements of the track that its first picture is there.
func (c *capture) ready(p *Page) {
	c.mu.Lock()
	in := slices.Clone(c.in)
	c.mu.Unlock()
	for _, n := range in {
		_, _ = p.Runtime.Call("__usePlayer", p.JSDOM.ID(n), "frame")
	}
}

func (p *Page) showPicture(n *dom.Node, pic image.Image) {
	p.setPicture(n, pic)
	p.boxDirty = true
}

// attachTrack has n show the track, and no other one any more; "" is none.
func (p *Page) attachTrack(n *dom.Node, id string) {
	p.captures.mu.Lock()
	all := make([]*capture, 0, len(p.captures.byID))
	for _, c := range p.captures.byID {
		all = append(all, c)
	}
	c := p.captures.byID[id]
	p.captures.mu.Unlock()
	was := false
	for _, o := range all {
		o.mu.Lock()
		if i := slices.Index(o.in, n); i >= 0 {
			o.in, was = slices.Delete(o.in, i, i+1), true
		}
		o.mu.Unlock()
	}
	if c == nil {
		if was {
			p.dropPicture(n)
			p.boxDirty = true
		}
		return
	}
	c.mu.Lock()
	c.in = append(c.in, n)
	last := c.last
	c.mu.Unlock()
	if last != nil {
		p.showPicture(n, last)
	}
}

func (p *Page) stopTrack(id string) {
	if c := p.captures.get(id); c != nil {
		c.stop()
	}
}

// devices is what enumerateDevices says: until the site was allowed to use one of
// a kind, only that there is one.
func (p *Page) devices() []MediaTrackDesc {
	out := []MediaTrackDesc{}
	if p.media == nil {
		return out
	}
	for _, d := range p.media.EnumerateDevices() {
		kind := Camera
		if d.Kind == "audioinput" {
			kind = Microphone
		}
		if p.asks.answer(kind) == "granted" {
			h := sha256.Sum256([]byte(p.storageKey() + "\x00" + d.ID))
			out = append(out, MediaTrackDesc{ID: hex.EncodeToString(h[:]), Kind: d.Kind, Label: d.Label})
		} else if !slices.ContainsFunc(out, func(o MediaTrackDesc) bool { return o.Kind == d.Kind }) {
			out = append(out, MediaTrackDesc{Kind: d.Kind})
		}
	}
	return out
}

// trackKind is the kind of a track as a connection needs to know it: only what
// is captured here is encoded, as PCMU.
func (p *Page) trackKind(kind, id any) string {
	k := fmt.Sprint(kind)
	if k == "audio" && p.captures.get(fmt.Sprint(id)) != nil {
		return "audio/pcmu"
	}
	return k
}
