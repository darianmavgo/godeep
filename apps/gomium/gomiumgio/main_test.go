package gomiumgio

import (
	"os"
	"testing"
	"time"
)

// On a busy machine a script that ends at once can take longer than a frame
// waits. Tests that aren't about that wait for it.
func TestMain(m *testing.M) {
	tickWait = 20 * time.Second
	warmsUp = false
	os.Exit(m.Run())
}

func waitLikeTheWindow(t *testing.T) {
	was := tickWait
	tickWait = 10 * time.Millisecond
	t.Cleanup(func() { tickWait = was })
}

// hoverWeb moves the mouse over the page and waits for the page's scripts.
func hoverWeb(w *Tab, docX, docY float64) {
	w.updateWebHover(docX, docY, true)
	w.takeBack(-1)
}
