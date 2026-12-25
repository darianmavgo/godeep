package gomiumgio

import (
	"crypto/x509"
	"errors"
	"testing"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// What is before an address is what Chromium has there.
func TestChipOf(t *testing.T) {
	wrong, down := error(x509.UnknownAuthorityError{}), errors.New("no such host")
	for _, c := range []struct {
		address string
		err     error
		want    chip
	}{
		{"", nil, chip{icon: "search"}},
		{HomeURL, nil, chip{icon: "search"}},
		{"chrome://settings", nil, chip{icon: "product", says: "Gomium"}},
		{"https://example.com/a", nil, chip{icon: "pageinfo"}},
		{"https://example.com/a", down, chip{icon: "omniinfo"}},
		{"https://example.com/a", wrong, chip{"dangerous", "Not secure", true}},
		{"http://example.com/a", nil, chip{icon: "warning", says: "Not secure"}},
		{"http://example.com/a", down, chip{icon: "omniinfo"}},
		{"http://localhost:8080/", nil, chip{icon: "omniinfo"}},
		{"http://app.localhost./", nil, chip{icon: "omniinfo"}},
		{"http://127.0.0.1/", nil, chip{icon: "omniinfo"}},
		{"http://[::1]/", nil, chip{icon: "omniinfo"}},
		{"http://192.168.0.1/", nil, chip{icon: "warning", says: "Not secure"}},
		{"http://localhost.example/", nil, chip{icon: "warning", says: "Not secure"}},
		{"data:text/html,a", nil, chip{icon: "warning", says: "Not secure"}},
		{"blob:http://example.com/1", nil, chip{icon: "warning", says: "Not secure"}},
		{"blob:https://example.com/1", nil, chip{icon: "omniinfo"}},
		{"about:blank", nil, chip{icon: "omniinfo"}},
		{"file:///C:/a.html", nil, chip{icon: "omniinfo", says: "File"}},
		{"view-source:https://example.com/", nil, chip{icon: "omniinfo"}},
		{"view-source:http://example.com/", nil, chip{icon: "warning", says: "Not secure"}},
	} {
		if got := chipOf(c.address, c.err); got != c.want {
			t.Errorf("%s (%v): %+v, want %+v", c.address, c.err, got, c.want)
		}
	}
}

// The chip gives way to the magnifier while an address is typed, and a click on
// it says how the page came.
func TestSiteChip(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "chrome://history")
	w := r.win.tab()
	at := func() (float32, float32) {
		return float32(w.omni.rect.Min.X + 20), float32(int(stripH) + w.omni.rect.Min.Y + w.omni.rect.Dy()/2)
	}
	wide := w.omni.left
	r.click(at())
	r.run()
	if !w.info.open || w.info.chip.says != "Gomium" {
		t.Errorf("the list is open: %v, for %+v", w.info.open, w.info.chip)
	}
	r.press(key.NameEscape, 0)
	if w.info.open {
		t.Error("Escape leaves it open")
	}
	w.bar.SetText("abc")
	w.typed = true
	r.run()
	if w.omni.left >= wide {
		t.Errorf("the chip ends at %d while typing, at %d before", w.omni.left, wide)
	}
	r.click(at())
	r.run()
	if w.info.open {
		t.Error("the magnifier opens the list")
	}
	w.typed = false
	w.navigate(HomeURL, true)
	r.run()
	r.click(at())
	r.run()
	if w.info.open {
		t.Error("so does that of the new tab page")
	}
}

// What is typed and gone to is the address of the page from then on, though it
// reads the same.
func TestChipOfTypedAddress(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), SettingsURL)
	defer r.win.Closed()
	w := r.win.tab()
	r.click(500, float32(stripH+barH/2))
	r.run()
	r.router.Queue(key.EditEvent{Range: key.Range{End: 1000}, Text: privacyURL}, // both before the next frame
		key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	r.run()
	if w.typed || w.currentURL() != privacyURL {
		t.Errorf("still being typed: %t, at %s", w.typed, w.currentURL())
	}
}
