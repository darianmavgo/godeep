package wm

import (
	"context"
	"image"
	"testing"
)

// Place has the window with its border and title bar on the whole screen, and the room
// under the bar.
func TestPlace(t *testing.T) {
	m := macScene(t, 1)
	w := put(m, "Gomium", image.Rect(200, 200, 1100, 800), true)
	free := m.workRect(w.ws)
	want := Place{Screen: image.Rectangle{Max: m.size}, Free: free, Window: w.frame(), Contents: image.Pt(200, 200)}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := w.Place(ctx); err == nil {
		t.Error("no error although nobody answers")
	}
	if got := w.placeNow(); got != want || free.Min.Y == 0 || !image.Rect(200, 200, 1100, 800).In(got.Window) {
		t.Errorf("%+v, want %+v", got, want)
	}
}
