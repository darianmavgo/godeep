package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/macaudio"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/proc"
	"godeep/pkg/yuv"
)

func init() {
	builtins["player"] = builtin{
		"player [FILE...] | play | pause | next | prev | stop | back | forward | vol [N|+|-] | mute | quiet | output [NAME] | status: music (wav, mp3, m4a), video (mp4, mov) and the transport the function keys use",
		playerCmd,
	}
}

// deck is the transport: the playlist, play and pause, and the volume.
// It does not touch a device. The live player does.
type deck struct {
	files   []string
	index   int
	playing bool
	paused  bool
	volume  int // 0..100
	muted   bool
	quiet   bool // Do Not Disturb. It does not change the music.
	ode     bool // playing Ode to Joy, files is empty
	note    string
	output  string // "Speakers" or a USB headset name; "" is the speakers
}

func newDeck() deck { return deck{volume: 40} }

// Do applies one transport command. Unknown commands are ignored.
func (d *deck) Do(op string) {
	switch op {
	case "load":
		return
	case "play":
		d.paused = false
		d.playing = d.ode || len(d.files) > 0
	case "pause":
		if d.playing {
			d.paused = true
		}
	case "toggle":
		if !d.playing {
			d.Do("play")
		} else if d.paused {
			d.paused = false
		} else {
			d.paused = true
		}
	case "stop":
		d.playing = false
		d.paused = false
	case "next":
		if d.ode || len(d.files) == 0 {
			d.playing = false
			d.paused = false
			return
		}
		if d.index+1 < len(d.files) {
			d.index++
			d.paused = false
			d.playing = true
		} else {
			d.playing = false
			d.paused = false
		}
	case "prev":
		if d.ode || len(d.files) == 0 {
			return
		}
		if d.index > 0 {
			d.index--
		}
		d.paused = false
		d.playing = true
	case "volup":
		d.volume = min(100, d.volume+6)
	case "voldown":
		d.volume = max(0, d.volume-6)
	case "mute":
		d.muted = !d.muted
	case "quiet":
		d.quiet = !d.quiet
	}
}

// Load replaces the playlist and starts at the first item.
func (d *deck) Load(files []string) {
	d.files = append([]string(nil), files...)
	d.index = 0
	d.ode = false
	d.note = ""
	d.paused = false
	d.playing = len(d.files) > 0
}

// UseOde plays the built-in tune when nothing else is loaded.
func (d *deck) UseOde() {
	d.files = nil
	d.index = 0
	d.ode = true
	d.note = ""
	d.paused = false
	d.playing = true
}

func (d deck) title() string {
	if d.ode {
		return "Ode to Joy"
	}
	if len(d.files) == 0 {
		return ""
	}
	return path.Base(d.files[d.index])
}

func (d deck) current() string {
	if d.ode || len(d.files) == 0 {
		return ""
	}
	return d.files[d.index]
}

// playSnap is what the tray and the player command show.
type playSnap struct {
	Title          string
	Playing, Pause bool
	Volume         int
	Muted, Quiet   bool
	Index, Count   int
	Note           string
	HasTrack       bool
	Output         string
	Outputs        []string
}

func (d deck) snap() playSnap {
	return playSnap{
		Title: d.title(), Playing: d.playing && !d.paused, Pause: d.paused,
		Volume: d.volume, Muted: d.muted, Quiet: d.quiet,
		Index: d.index, Count: len(d.files), Note: d.note,
		HasTrack: d.ode || len(d.files) > 0, Output: d.output,
	}
}

// mediaKind classifies a path the player was given.
func mediaKind(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".wav", ".mp3", ".m4a":
		return "audio"
	case ".gif":
		return "gif"
	case ".png", ".jpg", ".jpeg":
		return "image"
	case ".mp4", ".webm", ".mov", ".mkv":
		return "video"
	default:
		return ""
	}
}

// session is the one player the function keys and the player command share.
var session = &livePlayer{deck: newDeck()}

// livePlayer owns the deck and, once bound to a process, the goroutine
// that talks to the speaker card.
type livePlayer struct {
	mu       sync.Mutex
	deck     deck
	env      Env
	bound    bool
	wake     chan struct{}
	changed  chan struct{} // playback started, paused, or finished
	cancel   context.CancelFunc
	reason   string // why cancel was called: pause, next, prev, stop, ""
	gen      int
	gainBits atomic.Uint32
	run      func(func(context.Context)) bool // of the process bound
	film     *movie                           // the video loaded
	// window opens a window of the desktop, while there is one.
	window func(ctx context.Context, title string, w, h int) (gpu.Surface, error)
}

// setWindows tells the player how to open windows (nil: the desktop is
// gone).
func (pl *livePlayer) setWindows(open func(ctx context.Context, title string, w, h int) (gpu.Surface, error)) {
	pl.mu.Lock()
	pl.window = open
	pl.mu.Unlock()
}

// seek moves a film by d.
func (pl *livePlayer) seek(d time.Duration) playSnap {
	pl.mu.Lock()
	if pl.film != nil {
		pl.film.move.Add(int64(d))
		if pl.cancel != nil && pl.reason == "" {
			pl.reason = "seek"
			pl.cancel()
		}
	}
	s := pl.deck.snap()
	pl.mu.Unlock()
	return s
}

func (pl *livePlayer) syncGain() {
	g := pl.deck.volume
	if pl.deck.muted {
		g = 0
	}
	pl.gainBits.Store(uint32(g))
}

func (pl *livePlayer) gain() float64 { return float64(pl.gainBits.Load()) / 100 }

func (pl *livePlayer) snap() playSnap {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	return pl.deck.snap()
}

// bind starts the playback goroutine on p, once. Later calls only refresh
// the environment the goroutine reads.
func (pl *livePlayer) bind(p *proc.Proc, env Env) {
	pl.mu.Lock()
	pl.env = env
	pl.syncGain()
	if pl.bound || p == nil {
		pl.mu.Unlock()
		return
	}
	pl.bound = true
	pl.run = p.Go
	pl.wake = make(chan struct{}, 1)
	pl.changed = make(chan struct{}, 1)
	pl.mu.Unlock()
	if !p.Go(func(ctx context.Context) { pl.loop(ctx) }) {
		pl.mu.Lock()
		pl.bound = false
		pl.mu.Unlock()
	}
}

func (pl *livePlayer) poke() {
	pl.mu.Lock()
	w := pl.wake
	pl.mu.Unlock()
	if w != nil {
		select {
		case w <- struct{}{}:
		default:
		}
	}
	pl.notify()
}

// notify wakes play, which waits until this player is idle. A full
// channel already has an unread notice, and the waiter reads the state
// again, so dropping one is safe.
func (pl *livePlayer) notify() {
	pl.mu.Lock()
	ch := pl.changed
	pl.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

// waitIdle blocks until playback has stopped (a pause does not count)
// or ctx ends. A note left by a failed open is returned.
func (pl *livePlayer) waitIdle(ctx context.Context) error {
	pl.mu.Lock()
	ch := pl.changed
	playing := pl.deck.playing
	note := pl.deck.note
	pl.mu.Unlock()
	for playing {
		if ch == nil {
			return errors.New("player did not start")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
		pl.mu.Lock()
		playing = pl.deck.playing
		note = pl.deck.note
		pl.mu.Unlock()
	}
	if note != "" {
		return errors.New(note)
	}
	return nil
}

// setOutput chooses where the next samples go and restarts a track that
// is already playing so it comes out of the new device.
func (pl *livePlayer) setOutput(name string) playSnap {
	pl.mu.Lock()
	pl.deck.output = name
	pl.reason = "output"
	cancel := pl.cancel
	s := pl.deck.snap()
	pl.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return s
}

// apply runs op on the deck and wakes the playback goroutine.
func (pl *livePlayer) apply(op string) playSnap {
	switch op {
	case "back":
		return pl.seek(-10 * time.Second)
	case "forward":
		return pl.seek(10 * time.Second)
	}
	pl.mu.Lock()
	abandon := false
	switch op {
	case "next", "prev", "stop":
		abandon = true
		pl.reason = op
		if pl.cancel != nil {
			pl.cancel()
		}
	case "pause":
		pl.reason = "pause"
		if pl.cancel != nil {
			pl.cancel()
		}
	case "toggle":
		if pl.deck.playing && !pl.deck.paused {
			pl.reason = "pause"
			if pl.cancel != nil {
				pl.cancel()
			}
		}
	}
	pl.deck.Do(op)
	if op == "play" && !pl.deck.playing && !pl.deck.ode && len(pl.deck.files) == 0 {
		pl.deck.UseOde()
	}
	if abandon {
		pl.gen++
	}
	pl.syncGain()
	s := pl.deck.snap()
	pl.mu.Unlock()
	pl.poke()
	return s
}

// useOde plays the built-in tune on the shared player.
func (pl *livePlayer) useOde() playSnap {
	pl.mu.Lock()
	pl.reason = "stop"
	if pl.cancel != nil {
		pl.cancel()
	}
	pl.deck.UseOde()
	pl.gen++
	pl.syncGain()
	s := pl.deck.snap()
	pl.mu.Unlock()
	pl.poke()
	return s
}

func (pl *livePlayer) load(files []string) playSnap {
	pl.mu.Lock()
	pl.reason = "stop"
	if pl.cancel != nil {
		pl.cancel()
	}
	pl.deck.Load(files)
	pl.gen++
	pl.syncGain()
	s := pl.deck.snap()
	pl.mu.Unlock()
	pl.poke()
	return s
}

func (pl *livePlayer) loop(ctx context.Context) {
	var cur *mediaClip
	defer func() {
		pl.setFilm(nil)
		if cur != nil {
			cur.Close()
		}
	}()
	for {
		pl.mu.Lock()
		want := pl.deck.playing && !pl.deck.paused
		stopped := !pl.deck.playing
		gen := pl.gen
		file := pl.deck.current()
		ode := pl.deck.ode
		env := pl.env
		wake := pl.wake
		pl.mu.Unlock()
		if !want {
			if stopped && cur != nil && cur.film != nil { // its window
				pl.setFilm(nil)
				cur.Close()
				cur = nil
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			continue
		}
		if cur == nil || cur.name != clipName(file, ode) {
			if cur != nil {
				cur.Close()
				cur = nil
			}
			pl.setFilm(nil)
			c, err := openClip(ctx, env, file, ode)
			if err == nil && c.film != nil {
				if err = pl.openFilm(ctx, env, c.film); err != nil {
					c.Close()
				}
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				pl.mu.Lock()
				if pl.gen == gen {
					pl.deck.note = err.Error()
					pl.deck.playing = false
				}
				pl.mu.Unlock()
				pl.notify()
				continue
			}
			cur = c
			pl.setFilm(c.film)
		}
		playCtx, cancel := context.WithCancel(ctx)
		pl.mu.Lock()
		if pl.gen != gen || !pl.deck.playing || pl.deck.paused {
			moved := pl.gen != gen
			pl.mu.Unlock()
			cancel()
			if moved && cur != nil {
				cur.Close()
				cur = nil
			}
			continue
		}
		pl.cancel = cancel
		pl.reason = ""
		pl.mu.Unlock()
		err := playClip(playCtx, env, pl, cur)
		cancel()
		pl.mu.Lock()
		reason := pl.reason
		moved := pl.gen != gen
		pl.cancel = nil
		pl.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if reason == "pause" || reason == "output" || reason == "seek" {
			continue
		}
		if reason == "next" || reason == "prev" || reason == "stop" || moved {
			if cur != nil {
				cur.Close()
				cur = nil
			}
			continue
		}
		if cur != nil {
			cur.Close()
			cur = nil
		}
		if err != nil {
			pl.mu.Lock()
			if pl.gen == gen {
				pl.deck.note = err.Error()
				pl.deck.playing = false
			}
			pl.mu.Unlock()
			pl.notify()
			continue
		}
		pl.mu.Lock()
		if pl.deck.ode || !pl.advanceLocked() {
			pl.deck.playing = false
			pl.deck.paused = false
		}
		pl.gen++
		pl.mu.Unlock()
		pl.notify()
	}
}

func (pl *livePlayer) advanceLocked() bool {
	if pl.deck.index+1 >= len(pl.deck.files) {
		return false
	}
	pl.deck.index++
	pl.deck.note = ""
	return true
}

func clipName(file string, ode bool) string {
	if ode {
		return "ode"
	}
	return file
}

type mediaClip struct {
	name string
	f    io.Closer
	next func() (float64, float64, bool)
	film *movie // a video; next is nil
}

func (pl *livePlayer) setFilm(m *movie) {
	pl.mu.Lock()
	pl.film = m
	pl.mu.Unlock()
}

// openFilm opens the film's window.
func (pl *livePlayer) openFilm(ctx context.Context, env Env, m *movie) error {
	pl.mu.Lock()
	m.run = pl.run
	open := pl.window
	pl.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	size := (&yuv.Image{Width: m.video.Width, Height: m.video.Height}).Size(m.video.Rotation)
	s, err := openSurface(ctx, env, open, path.Base(m.name), size)
	if err != nil {
		cancel()
		return err
	}
	return m.openView(ctx, cancel, s, func(op string) { pl.apply(op) })
}

func (c *mediaClip) Close() {
	if c != nil && c.f != nil {
		c.f.Close()
		c.f = nil
	}
}

// closer is a Close method's.
type closer func()

func (c closer) Close() error { c(); return nil }

func openClip(ctx context.Context, env Env, file string, ode bool) (*mediaClip, error) {
	if ode || file == "" {
		return &mediaClip{name: "ode", next: macaudio.OdeToJoy()}, nil
	}
	kind := mediaKind(file)
	switch kind {
	case "video":
		m, err := openMovie(ctx, env, file)
		if err != nil {
			return nil, err
		}
		return &mediaClip{name: file, f: closer(m.Close), film: m}, nil
	case "image", "gif":
		return nil, fmt.Errorf("%s: the player plays sound and video; view shows pictures", file)
	case "audio":
	default:
		return nil, fmt.Errorf("%s: not a wav, mp3, m4a, mp4 or mov", file)
	}
	if strings.EqualFold(path.Ext(file), ".m4a") {
		r, index, err := openIndex(ctx, env, file)
		if err != nil {
			return nil, err
		}
		t, note := soundTrack(index)
		if t == nil {
			r.Close()
			return nil, fmt.Errorf("%s: no sound to play (%s)", file, note)
		}
		next, err := soundFrom(r, t, 0, nil)
		if err != nil {
			r.Close()
			return nil, err
		}
		return &mediaClip{name: file, f: r, next: next}, nil
	}
	vol, rel, err := openPath(ctx, env, file)
	if err != nil {
		return nil, err
	}
	f, err := vol.Open(rel)
	if err != nil {
		return nil, err
	}
	st, err := macaudio.Open(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return &mediaClip{name: file, f: f, next: st.Next}, nil
}

func playClip(ctx context.Context, env Env, pl *livePlayer, c *mediaClip) error {
	if c.film == nil {
		return playSamples(ctx, env, pl, c.next)
	}
	pl.mu.Lock()
	c.film.pos.Store(max(0, min(c.film.pos.Load()+c.film.move.Swap(0), int64(c.film.index.Duration))))
	pl.mu.Unlock()
	var speakers func(context.Context, func() (float64, float64, bool)) error
	if hasSpeakers(env) {
		speakers = func(ctx context.Context, next func() (float64, float64, bool)) error {
			return playSamples(ctx, env, pl, next)
		}
	}
	return c.film.play(ctx, env, speakers)
}

// hasSpeakers reports whether a sound card is or may come up.
func hasSpeakers(env Env) bool {
	if env.Dev == nil {
		return false
	}
	for _, s := range env.Dev.List() {
		if _, ok := s.Service.(audioPlayer); ok {
			return true
		}
		if _, ok := s.Service.(headsetPlayer); ok {
			return true
		}
	}
	return false
}

func playSamples(ctx context.Context, env Env, pl *livePlayer, next func() (float64, float64, bool)) error {
	if env.Dev == nil {
		return errors.New("no speaker card")
	}
	pl.mu.Lock()
	out := pl.deck.output
	pl.mu.Unlock()
	samples := func() (float64, float64, bool) {
		l, r, ok := next()
		if !ok {
			return 0, 0, false
		}
		g := pl.gain()
		return l * g, r * g, true
	}
	if out != "" && out != "Speakers" {
		return playHeadset(ctx, env, out, samples)
	}
	gctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	svc, err := env.Dev.Get(gctx, macaudio.ServiceName)
	cancel()
	if err != nil {
		return fmt.Errorf("sound: %w", err)
	}
	p, ok := svc.(audioPlayer)
	if !ok {
		return fmt.Errorf("sound is a %T", svc)
	}
	return p.Play(ctx, samples)
}

// headsetPlayer is a USB host that can play to a headset by the name the
// audio menu shows (drivers/usb/xhci.Service).
type headsetPlayer interface {
	PlayHeadset(ctx context.Context, name string, next func() (float64, float64, bool)) error
}

func playHeadset(ctx context.Context, env Env, name string, next func() (float64, float64, bool)) error {
	for _, st := range env.Dev.List() {
		p, ok := st.Service.(headsetPlayer)
		if !ok {
			continue
		}
		err := p.PlayHeadset(ctx, name, next)
		if err == nil || ctx.Err() != nil {
			return err
		}
	}
	return fmt.Errorf("sound: %s is not connected", name)
}

func playerCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	session.bind(p, env)
	if len(args) == 0 {
		writePlayer(env, session.snap())
		return playerKeys(ctx, env)
	}
	switch args[0] {
	case "play", "pause", "toggle", "next", "prev", "stop", "back", "forward", "mute", "quiet", "status":
		if args[0] == "status" {
			writePlayer(env, withOutputs(env, session.snap()))
			return nil
		}
		writePlayer(env, session.apply(args[0]))
		if env.TTY != nil && env.Out == nil && args[0] != "stop" {
			return playerKeys(ctx, env)
		}
		return nil
	case "output":
		s := session.snap()
		if len(args) > 1 {
			s = session.setOutput(strings.Join(args[1:], " "))
		}
		writePlayer(env, withOutputs(env, s))
		return nil
	case "vol":
		return playerVol(env, args[1:])
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			return errors.New("usage: player [FILE...] | play | pause | next | prev | stop | vol [N|+|-] | mute | quiet | output [NAME] | status")
		}
	}
	writePlayer(env, session.load(args))
	if env.TTY != nil && env.Out == nil {
		return playerKeys(ctx, env)
	}
	return nil
}

func playerVol(env Env, args []string) error {
	if len(args) == 0 {
		writePlayer(env, session.snap())
		return nil
	}
	switch args[0] {
	case "+", "up":
		writePlayer(env, session.apply("volup"))
		return nil
	case "-", "down":
		writePlayer(env, session.apply("voldown"))
		return nil
	}
	v, err := strconv.Atoi(strings.TrimSuffix(args[0], "%"))
	if err != nil {
		return errors.New("usage: player vol [N|+|-]")
	}
	session.mu.Lock()
	session.deck.volume = max(0, min(100, v))
	session.syncGain()
	s := session.deck.snap()
	session.mu.Unlock()
	writePlayer(env, s)
	return nil
}

func withOutputs(env Env, s playSnap) playSnap {
	s.Outputs = audioOutputs(env)
	return s
}

func writePlayer(env Env, s playSnap) {
	state := "stopped"
	switch {
	case s.Playing:
		state = "playing"
	case s.Pause:
		state = "paused"
	}
	title := s.Title
	if title == "" {
		title = "nothing"
	}
	vol := fmt.Sprintf("%d%%", s.Volume)
	if s.Muted {
		vol = "muted"
	}
	fmt.Fprintf(env.out(), "%s  %s  volume %s", state, title, vol)
	if s.Count > 0 {
		fmt.Fprintf(env.out(), "  (%d/%d)", s.Index+1, s.Count)
	}
	if s.Quiet {
		fmt.Fprint(env.out(), "  quiet")
	}
	fmt.Fprintln(env.out())
	if len(s.Outputs) > 0 {
		sel := s.Output
		if sel == "" {
			sel = s.Outputs[0]
		}
		fmt.Fprintf(env.out(), "output %s\n", sel)
		fmt.Fprintf(env.out(), "outputs %s\n", strings.Join(s.Outputs, ", "))
	}
	if s.Note != "" {
		fmt.Fprintln(env.out(), s.Note)
	}
}

// playerKeys reads the transport keys until q, Esc or the context ends.
// The playback goroutine keeps running after this returns when another
// process bound it first (the desktop).
func playerKeys(ctx context.Context, env Env) error {
	if env.TTY == nil || env.Out != nil {
		return nil
	}
	raw, release, err := env.TTY.Raw()
	if err != nil {
		return nil
	}
	defer release()
	fmt.Fprintln(env.out(), "space play/pause   n/p next/prev   +/- volume   m mute   q quit")
	for {
		select {
		case <-ctx.Done():
			return nil
		case b, ok := <-raw:
			if !ok {
				return nil
			}
			switch b {
			case 'q', 'Q', 0x1b, 0x03:
				return nil
			case ' ':
				writePlayer(env, session.apply("toggle"))
			case 'n', 'N':
				writePlayer(env, session.apply("next"))
			case 'p', 'P':
				writePlayer(env, session.apply("prev"))
			case 's', 'S':
				writePlayer(env, session.apply("stop"))
			case '+', '=':
				writePlayer(env, session.apply("volup"))
			case '-', '_':
				writePlayer(env, session.apply("voldown"))
			case 'm', 'M':
				writePlayer(env, session.apply("mute"))
			}
		}
	}
}

// applySessionKey runs a function-row action on the shared player.
// Brightness is not one of these. The window list, system panel, and
// dictation note are not either: those open a menu.
func applySessionKey(kind string, arg int) {
	switch kind {
	case "quiet":
		session.apply("quiet")
	case "media-toggle":
		if !session.snap().HasTrack {
			session.apply("play")
		} else {
			session.apply("toggle")
		}
	case "media":
		if arg > 0 {
			session.apply("next")
		} else {
			session.apply("prev")
		}
	case "mute":
		session.apply("mute")
	case "volume":
		if arg < 0 {
			session.apply("voldown")
		} else {
			session.apply("volup")
		}
	}
}

// macFnMenu is the overlay a function-row action opens. Quiet, transport,
// mute, and volume return "" — the key changes the player and the bar
// shows it. A click on the bar still opens that pill's menu.
func macFnMenu(kind string) string {
	switch kind {
	case "mission", "menu", "search", "dictation":
		return kind
	default:
		return ""
	}
}

// macFnKind is the desktop action for a function-row action. Brightness
// stays in wmInput, which sees the key before the desktop does.
func macFnKind(action string) (kind string, arg int, ok bool) {
	switch action {
	case input.FnBrightnessDown, input.FnBrightnessUp:
		return "", 0, false
	case input.FnMission:
		return "mission", 0, true
	case input.FnSpotlight:
		return "search", 0, true
	case input.FnDictation:
		return "dictation", 0, true
	case input.FnDoNotDisturb:
		return "quiet", 0, true
	case input.FnPrev:
		return "media", 0, true
	case input.FnPlayPause:
		return "media-toggle", 0, true
	case input.FnNext:
		return "media", 1, true
	case input.FnMute:
		return "mute", 0, true
	case input.FnVolumeDown:
		return "volume", -1, true
	case input.FnVolumeUp:
		return "volume", 1, true
	}
	return "", 0, false
}
