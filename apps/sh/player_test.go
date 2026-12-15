package sh

import (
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

func TestMediaKind(t *testing.T) {
	for name, want := range map[string]string{
		"a.wav": "audio", "b.MP3": "audio", "c.gif": "gif", "d.PNG": "image",
		"e.mp4": "video", "f.txt": "",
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
	if trayAction(wm.PillWiFi, "Leave") != "wifi-leave" || trayAction(wm.PillBattery, "Leave") != "" {
		t.Fatal("leave")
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
	dec := monthCalendar(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if !strings.HasPrefix(dec[2], "    [ 1]") {
		t.Fatalf("1 Dec row %q", dec[2])
	}
}
