package content

import (
	"slices"
	"testing"
)

// TestPlainTabMoves: a new tab whose page has no script goes to a part of that page, and who
// watches the tabs hears of the address once.
func TestPlainTabMoves(t *testing.T) {
	ws := NewWindows(nil)
	w := ws.New()
	w.Goes("about:blank#part")
	var said []string
	defer ws.Watch(&TabWatcher{Came: func(TabInfo) {}, Went: func(string) {}, Changed: func(i TabInfo) { said = append(said, i.URL) }})()
	p, err := LoadHTMLWithOptions(t.Context(), "about:blank", "", Options{ViewportWidth: 80, ViewportHeight: 60, Window: w})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if len(said) != 0 {
		t.Errorf("told of %q on its way", said)
	}
	if _, ok := p.GoToFragment("about:blank#part"); !ok || p.Runtime != nil {
		t.Fatalf("it went elsewhere: %v, or has scripts", ok)
	}
	if !slices.Equal(said, []string{"about:blank#part"}) {
		t.Errorf("told of %q", said)
	}
}
