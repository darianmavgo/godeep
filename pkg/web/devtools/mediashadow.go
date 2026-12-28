package devtools

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// The controls of videos and sounds, as Blink's MediaControlsImpl makes them.

// rooted gives n a shadow tree of its own, with those children.
func rooted(n *dom.Node, kids ...*dom.Node) *dom.Node {
	n.ShadowRoot = &dom.Node{Type: dom.TypeFragment, Attr: map[string]string{"mode": uaMode}, ShadowHost: n, Children: kids}
	for _, k := range kids {
		k.Parent = n.ShadowRoot
	}
	return n
}

const goneStyle = "display: none;"

// shows is the style of something that is there or not.
func shows(yes bool) string {
	if yes {
		return ""
	}
	return goneStyle
}

// with adds a class or an attribute without a value to l if yes.
func with(l nv, yes bool, more ...string) nv {
	if yes {
		return append(l, more...)
	}
	return l
}

func hover() *dom.Node {
	return part("div", nv{"pseudo", "-internal-media-controls-button-hover-background"})
}

// slider is a line that is filled up to before, and in another colour up to after: parts of
// its length track. empty says so if it is not filled at all.
func slider(attrs nv, track, before, after float64, empty bool) *dom.Node {
	fill := func(which string, share float64) *dom.Node {
		a := nv{"pseudo", "-internal-track-segment-highlight-" + which}
		if w := math.Floor(share * track); w > 0 || share == 0 && which == "after" && empty {
			a = append(a, "style", "width: "+strconv.Itoa(int(w))+"px;")
		}
		return part("div", a)
	}
	return rooted(part("input", append(nv{"type", "range", "step", "any"}, attrs...)),
		part("div", nil, part("div", nv{"pseudo", "-internal-media-controls-segmented-track", "id", "track"}, part("div", nv{"id", "thumb"}),
			part("div", nv{"pseudo", "-internal-track-segment-background"}, fill("before", before), fill("after", after)))))
}

// player is what is kept of a media element's controls while the client knows them.
type player struct {
	state int     // the last that they showed
	said  float64 // the time that was last read out
	track float64 // how long the line of the time was
}

const (
	noSource = iota
	notLoaded
	loadingPaused
	loadingPlaying
	stopped
	playing
	buffering
)

var playerStates = [...]string{"state-no-source", "state-no-metadata", "state-loading-metadata-paused", "state-loading-metadata-playing", "state-stopped", "state-playing", "state-buffering"}

func playerState(s content.Player) int {
	switch {
	case !s.Source:
		return noSource
	case !s.Ready && s.Playing:
		return loadingPlaying
	case !s.Ready:
		return loadingPaused
	case s.Starved:
		return buffering
	case s.Playing:
		return playing
	}
	return stopped
}

// insideMedia is what the video or audio element n, which is in p, is made of.
func (t *Nodes) insideMedia(n *dom.Node, p *content.Page) []*dom.Node {
	s, shown := p.PlayerOf(n), layout.HasControls(n)
	was := t.players[n]
	if was == nil {
		was = &player{}
		t.players[n] = was
	}
	if shown {
		was.state = playerState(s)
	}
	if !s.Playing {
		was.said = s.At
	}
	state, video := was.state, n.Tag == "video"
	acting := shown && video && s.Audio && !s.Video // a video that is only heard looks like an audio
	finite := s.Ready && !math.IsInf(s.Length, 0)
	bar := !video || acting
	hides := func(what string) bool {
		return slices.ContainsFunc(strings.Fields(n.Get("controlslist")), func(w string) bool { return strings.EqualFold(w, what) })
	}

	// What there is room for: MediaControlsImpl::UpdateOverflowMenuWanted.
	button, w := 48.0, s.W
	now, whole := layout.MediaTime(s.At), layout.MediaTime(s.Length)
	if !finite {
		whole = layout.MediaTime(0)
	}
	if bar {
		button, w = 32, w-20
	} else {
		w -= 26
	}
	type row struct {
		name                     string
		wanted, disabled, sticky bool
		w                        float64
	}
	rows := []row{
		{"play", true, state == noSource, true, button},
		{"mute", true, !s.Audio, true, button},
		{"fullscreen", !bar || s.Video, !bar && (!s.Video || hides("nofullscreen")), true, button},
		{"now", true, false, true, timeRoom(now)},
		{"whole", finite || bar && state == noSource, false, true, timeRoom(whole) + 9},
		{"picture", s.Video && !n.HasAttr("disablepictureinpicture"), false, false, 0},
		{"download", finite && !hides("nodownload") && !strings.HasPrefix(n.Get("src"), "blob:"), false, false, 0},
		{"captions", video && firstOf(n, "track") != nil, false, false, 0},
		{"speed", !hides("noplaybackrate") && !math.IsInf(s.Length, 0), false, false, 0},
	}
	fits, menu := map[string]bool{}, map[string]bool{}
	last, room, more := "", true, false
	for _, r := range rows {
		if !r.wanted {
			continue
		}
		if room = room && r.sticky && w >= r.w; room {
			fits[r.name], last = true, r.name
			w -= r.w
		} else if r.name != "now" && r.name != "whole" && !r.disabled {
			menu[r.name], more = true, true
		}
	}
	if more = more || !bar && state == noSource; more && last != "" && w < button {
		fits[last] = false
		if last != "now" && last != "whole" {
			menu[last] = true
		}
	}

	lineFits := bar || s.H >= 48+24 // both rows of a video
	track := s.W - 32
	if bar { // it has what is left beside the others
		if track -= 20; more {
			track -= 32
		}
		for name, wide := range map[string]float64{"play": 32, "mute": 32, "fullscreen": 32} {
			if fits[name] {
				track -= wide
			}
		}
		if s.Text != nil && fits["now"] {
			text := now
			if fits["whole"] {
				text += " / " + whole
			}
			track -= 5 + s.Text(text)
		}
	}
	if shown && s.W > 0 {
		was.track = max(0, math.Round(track))
	}
	track = was.track // it stays when the controls go

	muted := s.Muted || s.Volume == 0
	volume := s.Volume
	if muted {
		volume = 0
	}
	playAttrs := func() nv {
		return with(nv{"type", "button", "pseudo", "-webkit-media-controls-play-button", "aria-label", either(s.Playing, "pause", "play")}, true, "class", either(s.Playing, "", "pause"))
	}
	hovers := func() []*dom.Node {
		if acting && shown { // they get another when the video turns out to have no pictures
			return []*dom.Node{hover(), hover()}
		}
		return []*dom.Node{hover()}
	}
	clock := func(which, text string, on bool) *dom.Node {
		return part("div", nv{"aria-hidden", "true", "pseudo", "-webkit-media-controls-" + which + "-display", "style", shows(on)}, words(text))
	}
	play := rooted(part("input", append(with(playAttrs(), state == noSource, "disabled", ""), "style", shows(fits["play"]))), hovers()...)
	volumeTrack := 12.0
	open := n.Media != nil && n.Media.Slider
	if open {
		volumeTrack = 52
	}
	closed := either(open, "", "closed")
	sound := part("div", nv{"pseudo", "-webkit-media-controls-volume-control-container", "class", closed, "style", shows(fits["mute"])},
		part("div", nv{"pseudo", "-webkit-media-controls-volume-control-hover-background"}),
		slider(nv{"max", "1", "aria-valuemax", "100", "aria-valuemin", "0", "aria-label", "volume", "pseudo", "-webkit-media-controls-volume-slider",
			"aria-valuenow", strconv.Itoa(int(100 * volume)), "class", closed, "style", shows(s.Audio)}, either(s.Audio && track > 0, volumeTrack, 0), 0, volume, s.Audio && muted),
		rooted(part("input", append(with(with(nv{"type", "button", "pseudo", "-webkit-media-controls-mute-button", "aria-label", either(muted, "unmute", "mute")},
			!s.Audio, "disabled", ""), muted, "class", "muted"), "style", shows(fits["mute"])))))
	full := rooted(part("input", append(with(nv{"type", "button", "pseudo", "-webkit-media-controls-fullscreen-button", "aria-label", "enter full screen"},
		rows[2].disabled, "disabled", ""), "style", shows(fits["fullscreen"]))), hovers()...)
	others := rooted(part("input", append(with(nv{"type", "button", "aria-label", "show more media controls", "title", "more options", "aria-haspopup", "menu",
		"pseudo", "-internal-media-controls-overflow-button"}, !bar && state == noSource, "disabled", ""), "style", shows(more))), hovers()...)
	until, before, after := "NaN", 0.0, 0.0
	switch {
	case s.Ready && !finite:
		until = "0"
	case finite:
		until = strconv.FormatFloat(s.Length, 'f', -1, 64)
		if s.Length > 0 {
			if before = s.At / s.Length; before != 0 && track > 0 && !s.Ended {
				before += 6/track - 2*6/track*before
			}
			if s.Loaded > 0 {
				after = max(before, s.Loaded/s.Length)
			}
		}
	}
	line := slider(with(with(nv{"pseudo", "-webkit-media-controls-timeline", "max", until, "min", "0", "aria-label", either(video, "video", "audio") + " time scrubber",
		"aria-valuetext", "elapsed time: " + layout.MediaTime(was.said), "aria-description", "total time: " + whole}, state == noSource || state == notLoaded, "disabled", ""), !lineFits, "style", goneStyle), track, before, after, false)

	panel := nv{"pseudo", "-webkit-media-controls-panel"}
	top := nv{"pseudo", "-webkit-media-controls"}
	var classes []string
	classes = with(classes, state <= loadingPaused, "phase-pre-ready")
	classes = with(classes, state > loadingPlaying, "phase-ready")
	classes = append(classes, playerStates[state])
	classes = with(classes, shown && !bar && !s.Ready && n.Get("poster") == "", "use-default-poster")
	classes = with(classes, !bar && s.W < 1441, "sizing-small")
	classes = with(classes, !bar && s.W >= 1441, "sizing-large")
	classes = with(classes, acting, "audio-only")
	top = with(append(top, "class", strings.Join(classes, " ")), !shown, "style", goneStyle)
	panel = with(panel, !shown, "style", goneStyle)

	var in, all []*dom.Node
	nowAt, wholeAt := clock("current-time", now, fits["now"]), clock("time-remaining", "/ "+whole, fits["whole"])
	if bar {
		in = []*dom.Node{play, nowAt, wholeAt, line, sound, full, others}
	} else {
		in = []*dom.Node{rooted(part("div", nv{"pseudo", "-internal-media-controls-scrubbing-message", "style", goneStyle})),
			part("div", nv{"pseudo", "-internal-media-controls-button-panel"}, play, nowAt, wholeAt, part("div", nv{"pseudo", "-internal-media-controls-button-spacer"}), sound, full, others),
			line}
	}
	if video {
		all = append(all, rooted(part("div", nv{"pseudo", "-internal-media-controls-loading-panel", "role", "group", "aria-label", "buffering", "aria-live", "polite", "style", goneStyle})))
	}
	all = append(all, part("div", nv{"pseudo", "-webkit-media-controls-overlay-enclosure"},
		rooted(part("input", nv{"pseudo", "-internal-media-controls-overlay-cast-button", "type", "button", "aria-label", "play on remote device", "style", goneStyle}))),
		part("div", nv{"pseudo", "-webkit-media-controls-enclosure"}, part("div", panel, in...)))
	for _, which := range []string{"text-track", "playback-speed", "video-track-selection", "audio-track-selection"} {
		all = append(all, part("div", nv{"tabindex", "0", "popover", "auto", "role", "menu", "aria-label", "Options", "pseudo", "-internal-media-controls-" + which + "-list", "style", goneStyle}))
	}
	return []*dom.Node{part("div", top, append(all, playerMenu(menu, s, muted, video))...)}
}

// playerMenu is what the button with the three dots opens. has are the lines in it.
func playerMenu(has map[string]bool, s content.Player, muted, video bool) *dom.Node {
	type item struct {
		name, label, text string
		attrs             nv
	}
	button := func(pseudo, label string, more ...string) nv {
		return append(nv{"type", "button", "pseudo", pseudo, "aria-label", label}, more...)
	}
	play, mute := either(s.Playing, "Pause", "Play"), either(muted, "Unmute", "Mute")
	items := []item{
		{"play", "Play", play, button("-webkit-media-controls-play-button", strings.ToLower(play), "class", either(s.Playing, "", "pause"))},
		{"fullscreen", "enter full screen", "Fullscreen", button("-webkit-media-controls-fullscreen-button", "enter full screen")},
		{"download", "download media", "Download", button("-internal-media-controls-download-button", "download media")},
		{"mute", "Mute", mute, with(button("-webkit-media-controls-mute-button", strings.ToLower(mute)), muted, "class", "muted")},
		{"cast", "play on remote device", "Cast", button("-internal-media-controls-cast-button", "play on remote device")},
		{"captions", "show closed captions menu", "Captions", button("-webkit-media-controls-toggle-closed-captions-button", "show closed captions menu", "class", "closed-captions")},
		{"speed", "show playback speed menu", "Playback speed", button("-internal-media-controls-playback-speed-button", "show playback speed menu")},
		{"videos", "show video track selection menu", "Video Tracks", button("-internal-media-controls-video-track-selection-button", "show video track selection menu")},
		{"sounds", "show audio track selection menu", "Audio Tracks", button("-internal-media-controls-audio-track-selection-button", "show audio track selection menu")},
	}
	if video {
		items = append(items, item{"picture", "enter picture-in-picture", "Picture in picture", button("-internal-media-controls-picture-in-picture-button", "enter picture-in-picture", "role", "button")})
	}
	lines, shown := make([]*dom.Node, len(items)), 0
	for i := len(items) - 1; i >= 0; i-- {
		m := items[i]
		a := nv{"pseudo", "-internal-media-controls-overflow-menu-list-item", "role", "menuitem", "tabindex", "0", "aria-label", m.label}
		if has[m.name] {
			a = append(a, "class", "animated-"+strconv.Itoa(shown))
			shown++
		}
		lines[i] = part("label", append(a, "style", shows(has[m.name])),
			rooted(part("input", append(m.attrs, "tabindex", "-1", "aria-hidden", "true", "style", shows(has[m.name])))),
			part("div", nv{"aria-hidden", "true"}, part("span", nil, words(m.text))))
	}
	return part("div", nv{"tabindex", "0", "popover", "auto", "pseudo", "-internal-media-controls-overflow-menu-list", "role", "menu", "class", "closed", "style", goneStyle}, lines...)
}

// timeRoom is how wide Chromium takes a time to be when it picks what fits.
func timeRoom(s string) float64 {
	colons := strings.Count(s, ":")
	return float64(8*(len(s)-colons) + 3*colons)
}

func either[T any](which bool, yes, no T) T {
	if which {
		return yes
	}
	return no
}
