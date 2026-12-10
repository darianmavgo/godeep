package banquetframe

import (
	"embed"
	"encoding/hex"
	"strings"
	"sync"
)

// The frame for native windows. godeep renders a Model as markup with
// the templates in qml/ (more formats to come: xaml, swiftui), the native
// window shows it and sends back what the person did as ui.input (id,
// event, value); View.Input turns that into the same Events Frame.Update
// returns, so an app handles a click in Qt and a click in Gio alike.
//
// A view's template uses the parts (qml/frame.qml):
//
//	{{template "frame.bar" .Frame}}      the Banquet bar
//	{{template "frame.nav" .Frame}}      the navigator
//	{{template "frame.status" .Frame}}   the status line
//	{{template "frame.keys" .Frame}}     the frame's shortcuts
//
// with its own content between them, and .Frame from View.Data.

// Templates holds the frame's parts, one file per markup.
//
//go:embed qml/frame.qml
var Templates embed.FS

// View is a frame's state on godeep's side for one native view: what the
// navigator filter holds and whether the navigator shows. It is shared by
// the windows showing the view (one godeep), so it locks.
type View struct {
	mu      sync.Mutex
	filter  string
	initial string // the filter as the field is rendered (see Data)
	epoch   int    // bumped to put the bar's and filter's text back
	hideNav bool
}

// Data is a Model as a view's template reads it.
type Data struct {
	Title, Address, Placeholder, NavHint, Meta string
	Status, StatusRight                        string
	Loading, ShowNav                           bool
	// BarID and FilterID change when the fields' text is to be put back
	// (Esc): the window makes them again, with Address and FilterText.
	// Typing never changes them, so what is typed is never overwritten.
	BarID, FilterID   string
	FilterText        string
	Nav               []NavRow
	Leading, Trailing []ButtonRow
	Empty             bool // the filter hides every row
	ShortcutsOf       []ButtonRow
}

// NavRow is one navigator row in a template.
type NavRow struct {
	Section, Label, Detail, Count string
	ID                            string // objectName: "n_" + the key in hex
	Active, Pickable              bool
}

// ButtonRow is one bar button in a template.
type ButtonRow struct {
	ID, Label, Shortcut string // ID: "b_" + the key in hex
	On, Disabled        bool
}

// Data renders m for a template.
func (v *View) Data(m Model) Data {
	v.mu.Lock()
	defer v.mu.Unlock()
	d := Data{
		Title: m.Title, Address: m.Address, Placeholder: m.Placeholder, NavHint: m.NavHint,
		Meta: m.Meta, Status: m.Status, StatusRight: m.StatusRight, Loading: m.Loading,
		ShowNav: !m.HideNav && !v.hideNav,
		BarID:   "bar_" + itoa(v.epoch), FilterID: "filter_" + itoa(v.epoch),
		FilterText: v.initial,
	}
	if d.NavHint == "" {
		d.NavHint = "Filter"
	}
	shown := Filter(m.Nav, v.filter)
	d.Empty = len(shown) == 0 && len(m.Nav) > 0
	for _, it := range shown {
		d.Nav = append(d.Nav, NavRow{
			Section: upper(it.Section), Label: it.Label, Detail: it.Detail, Count: it.Count,
			ID: "n_" + hex.EncodeToString([]byte(it.Key)), Active: it.Active,
			Pickable: it.Section == "" && it.Key != "",
		})
	}
	row := func(b Button) ButtonRow {
		return ButtonRow{ID: "b_" + hex.EncodeToString([]byte(b.Key)), Label: b.Label,
			Shortcut: b.Shortcut, On: b.On, Disabled: b.Disabled}
	}
	for _, b := range m.Leading {
		d.Leading = append(d.Leading, row(b))
	}
	for _, b := range m.Trailing {
		d.Trailing = append(d.Trailing, row(b))
	}
	for _, b := range append(append([]ButtonRow(nil), d.Leading...), d.Trailing...) {
		if b.Shortcut != "" && !b.Disabled {
			d.ShortcutsOf = append(d.ShortcutsOf, b)
		}
	}
	return d
}

// Input turns what a native window sent into an Event for the app. ok is
// false for inputs the frame handled itself (the filter, the navigator
// toggle) and for ids that aren't the frame's: those may be the app's
// own content (the app checks them first or after, as it likes). m is the
// Model as last shown, for Alt+Up/Down.
func (v *View) Input(m Model, id, event, value string) (Event, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case strings.HasPrefix(id, "bar_"):
		switch event {
		case "submit":
			return Event{Kind: Submit, Text: value}, true
		case "change":
			return Event{Kind: Change, Text: value}, true
		case "escape":
			v.epoch++ // the bar is made again, showing the address
			v.initial = v.filter
			return Event{Kind: Escape}, true
		}
	case strings.HasPrefix(id, "filter_"):
		switch event {
		case "change":
			v.filter = value
		case "escape":
			v.filter, v.initial = "", ""
			v.epoch++
		}
		return Event{}, false
	case id == "nav_toggle" && event == "click":
		v.hideNav = !v.hideNav
		return Event{}, false
	case id == "nav" && (event == "next" || event == "prev"):
		d := 1
		if event == "prev" {
			d = -1
		}
		shown := Filter(m.Nav, v.filter)
		if i := Neighbor(shown, d); i >= 0 {
			return Event{Kind: Pick, Key: shown[i].Key}, true
		}
	case strings.HasPrefix(id, "n_") && event == "click":
		if k, err := hex.DecodeString(id[2:]); err == nil {
			return Event{Kind: Pick, Key: string(k)}, true
		}
	case strings.HasPrefix(id, "b_") && event == "click":
		if k, err := hex.DecodeString(id[2:]); err == nil {
			for _, b := range append(append([]Button(nil), m.Leading...), m.Trailing...) {
				if b.Key == string(k) && !b.Disabled {
					return Event{Kind: Press, Key: b.Key}, true
				}
			}
		}
	}
	return Event{}, false
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
