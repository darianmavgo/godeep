package sh

import (
	"context"
	"strings"
	"testing"
	"time"

	"godeep/kernel/input"
	"godeep/kernel/wm"
)

func TestDeckTransport(t *testing.T) {
	d := newDeck()
	if d.volume != 40 || d.playing {
		t.Fatalf("start %+v", d)
	}
	d.Load([]string{"a.wav", "b.mp3", "c.mp4"})
	if !d.playing || d.title() != "a.wav" || d.current() != "a.wav" {
		t.Fatalf("load %+v", d)
	}
	d.Do("pause")
	if !d.paused || !d.playing {
		t.Fatal("pause")
	}
	d.Do("toggle")
	if d.paused || !d.playing {
		t.Fatal("resume")
	}
	d.Do("next")
	if d.index != 1 || d.title() != "b.mp3" || !d.playing {
		t.Fatalf("next %+v", d)
	}
	d.Do("next")
	if d.title() != "c.mp4" {
		t.Fatalf("next 2 %s", d.title())
	}
	d.Do("next")
	if d.playing {
		t.Fatal("next past the end kept playing")
	}
	d.Do("prev")
	if d.index != 1 || !d.playing || d.title() != "b.mp3" {
		t.Fatalf("prev %+v", d)
	}
	d.Do("volup")
	d.Do("volup")
	if d.volume != 52 {
		t.Fatalf("volume %d", d.volume)
	}
	d.volume = 98
	d.Do("volup")
	if d.volume != 100 {
		t.Fatalf("cap %d", d.volume)
	}
	d.Do("voldown")
	if d.volume != 94 {
		t.Fatalf("down %d", d.volume)
	}
	d.Do("mute")
	if !d.muted {
		t.Fatal("mute")
	}
	d.Do("quiet")
	if !d.quiet {
		t.Fatal("quiet")
	}
	d.Do("stop")
	if d.playing || d.paused {
		t.Fatal("stop")
	}
	empty := newDeck()
	empty.Do("play")
	if empty.playing {
		t.Fatal("play with nothing")
	}
	empty.UseOde()
	if !empty.playing || empty.title() != "Ode to Joy" || empty.current() != "" {
		t.Fatalf("ode %+v", empty)
	}
}

func TestWaitIdle(t *testing.T) {
	pl := &livePlayer{deck: newDeck(), changed: make(chan struct{}, 1)}
	if err := pl.waitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	pl.mu.Lock()
	pl.deck.playing = true
	pl.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- pl.waitIdle(ctx) }()
	time.Sleep(20 * time.Millisecond)
	pl.mu.Lock()
	pl.deck.playing = false
	pl.deck.note = "boom"
	pl.mu.Unlock()
	pl.notify()
	select {
	case err := <-done:
		if err == nil || err.Error() != "boom" {
			t.Fatalf("err %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waitIdle did not notice the player stop")
	}
	cancel()
	stuck := &livePlayer{deck: newDeck(), changed: make(chan struct{}, 1)}
	stuck.deck.playing = true
	go func() { done <- stuck.waitIdle(ctx) }()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("cancel %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waitIdle ignored cancel")
	}
}

func TestMediaKind(t *testing.T) {
	for name, want := range map[string]string{
		"a.wav": "audio", "b.MP3": "audio", "c.gif": "gif", "d.PNG": "image",
		"e.mp4": "video", "f.txt": "", "g.webm": "video", "h.MKV": "video",
		"i.mov": "video", "j.m4a": "audio",
	} {
		if got := mediaKind(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestMacFnDispatch(t *testing.T) {
	kind, arg, ok := macFnKind(input.FnPlayPause)
	if !ok || kind != "media-toggle" || arg != 0 {
		t.Fatalf("play %s %d %v", kind, arg, ok)
	}
	kind, arg, ok = macFnKind(input.FnNext)
	if !ok || kind != "media" || arg != 1 {
		t.Fatalf("next %s %d %v", kind, arg, ok)
	}
	if _, _, ok := macFnKind(input.FnBrightnessDown); ok {
		t.Fatal("brightness is handled with the display, not the desktop action")
	}
	if _, _, ok := macFnKind(input.FnVolumeUp); !ok {
		t.Fatal("volume")
	}
}

func TestMacFnMenu(t *testing.T) {
	for _, action := range []string{
		input.FnDoNotDisturb, input.FnPrev, input.FnPlayPause, input.FnNext,
		input.FnMute, input.FnVolumeDown, input.FnVolumeUp,
	} {
		kind, _, ok := macFnKind(action)
		if !ok || macFnMenu(kind) != "" {
			t.Fatalf("%s opens %q", action, macFnMenu(kind))
		}
	}
	for _, action := range []string{input.FnMission, input.FnSpotlight, input.FnDictation} {
		kind, _, ok := macFnKind(action)
		if !ok || macFnMenu(kind) == "" {
			t.Fatalf("%s has no panel", action)
		}
	}
}

func TestTrayMenus(t *testing.T) {
	s := playSnap{Title: "song.mp3", Playing: true, Volume: 40, HasTrack: true, Count: 2, Index: 0}
	st := wm.BarStatus{Detail: map[string][]string{}}
	now := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
	addSessionPills(&st, s, now)
	var ids []string
	for _, p := range st.Pills {
		ids = append(ids, p.ID)
	}
	if strings.Join(ids, ",") != "volume,media" {
		t.Fatalf("pills %v", ids)
	}
	if trayAction(wm.PillVolume, "Louder") != "vol-up" || trayAction(wm.PillVolume, "Volume\t40%") != "" {
		t.Fatal("volume actions")
	}
	s.Outputs = []string{"Speakers", "Jabra Evolve2 65"}
	s.Output = "Speakers"
	var sawSpeaker, sawJabra bool
	for _, line := range volumeLines(s) {
		if line == "Output\t▸ Speakers" {
			sawSpeaker = true
		}
		if line == "Output\tJabra Evolve2 65" {
			sawJabra = true
		}
	}
	if !sawSpeaker || !sawJabra {
		t.Fatalf("volume menu %v", volumeLines(s))
	}
	if trayAction(wm.PillVolume, "Output\tJabra Evolve2 65") != "output:Jabra Evolve2 65" ||
		trayAction(wm.PillVolume, "Output\t▸ Speakers") != "output:Speakers" {
		t.Fatal("output actions")
	}
	if trayAction(wm.PillMedia, "Pause") != "media-toggle" {
		t.Fatal("pause")
	}
	cal := st.Detail[wm.PillClock]
	if len(cal) < 3 || !strings.Contains(cal[0], "2026") || cal[1] != "Mo  Tu  We  Th  Fr  Sa  Su" {
		t.Fatalf("calendar %v", cal)
	}
	found := false
	for _, line := range cal {
		if strings.Contains(line, "[15]") {
			found = true
		}
	}
	if !found {
		t.Fatalf("today not marked: %v", cal)
	}
	// 1 December 2026 is a Tuesday. Monday is a blank cell, then today.
	dec := monthCalendar(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), false)
	if !strings.HasPrefix(dec[2], "    [ 1]") {
		t.Fatalf("1 Dec row %q", dec[2])
	}
	dec = monthCalendar(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), true)
	if !strings.HasPrefix(dec[1], "Su") || !strings.HasPrefix(dec[2], "        [ 1]") {
		t.Fatalf("Sunday first %q", dec[1:3])
	}
}

func TestDeckVolKeysUnmute(t *testing.T) {
	d := newDeck()
	d.Do("mute")
	if !d.muted {
		t.Fatal("expected muted after mute")
	}
	d.Do("volup")
	if d.muted {
		t.Fatal("volup should unmute when volume > 0")
	}
	if label := volumeLabel(d.snap()); label == "Muted" {
		t.Fatalf("volumeLabel after volup = %q, want non-Muted", label)
	}
	d.Do("mute")
	d.Do("voldown")
	if d.muted && d.volume > 0 {
		t.Fatalf("voldown should unmute when volume > 0 (vol=%d)", d.volume)
	}
}
