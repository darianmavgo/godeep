package gomiumgio

import (
	"testing"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestAccountCard(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), HomeURL)
	win := r.win
	c := &win.account
	toggle := func(open bool) {
		t.Helper()
		r.click(1264-23-float32(toolPitch), float32(stripH)+23)
		r.run()
		if (c.tab != nil) != open {
			t.Fatalf("the card is there: %v", c.tab != nil)
		}
	}
	toggle(true)
	toggle(false)
	toggle(true)
	if r.press(key.NameEscape, 0); c.tab != nil {
		t.Error("Escape leaves it")
	}
	toggle(true)
	r.click(300, 700)
	if r.run(); c.tab != nil {
		t.Error("a click beside it leaves it")
	}
	toggle(true)
	b := c.at["passwords"]
	r.click(float32(b.Min.X+60), float32(b.Min.Y+b.Dy()/2)+float32(stripH))
	r.run()
	if got := win.tab().currentURL(); got != PasswordsURL || c.tab != nil {
		t.Errorf("on %s, the card is there: %v", got, c.tab != nil)
	}
}

func TestGoogleAccountEmailAndURL(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	if got := googleAccountEmail(t.Context(), st); got != "" {
		t.Fatalf("empty store email = %q, want empty", got)
	}
	if got := googleSignInURL(""); got != signInURL {
		t.Fatalf("empty url = %q, want %q", got, signInURL)
	}
	if err := st.Put(t.Context(), gomiumPrefsNS, googleAccountKey, googleAccountPref{Email: "user@gmail.com"}); err != nil {
		t.Fatal(err)
	}
	if got := googleAccountEmail(t.Context(), st); got != "user@gmail.com" {
		t.Fatalf("email = %q, want user@gmail.com", got)
	}
	if got, want := googleSignInURL("user@gmail.com"), "https://accounts.google.com/AccountChooser?Email=user%40gmail.com"; got != want {
		t.Fatalf("googleSignInURL = %q, want %q", got, want)
	}
}
