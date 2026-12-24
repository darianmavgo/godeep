package content

import (
	"strings"
	"testing"
)

// As Chromium 162 with the same page.
func TestPasswordNotes(t *testing.T) {
	p, err := Load(t.Context(), `data:text/html,<input type=password id=loose>
<form><input name=a><input type=password name=b></form>
<form><input type=password autocomplete=new-password></form>
<form><label for=x>E-mail</label><input id=x><input name=y><input type=password autocomplete=current-password></form>
<form><input type=password><input type=password><input type=password value=set></form>
<form><input type=password><input><input type=password><input></form><form><input></form><script>1</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var got []string
	for _, c := range p.Console {
		got = append(got, c.Level+" "+strings.ReplaceAll(c.Text, " (More info: https://goo.gl/9p2vKq)", ""))
	}
	want := `debug [DOM] Password field is not contained in a form: %o
debug [DOM] Input elements should have autocomplete attributes (suggested: "current-password"): %o
debug [DOM] Password forms should have (optionally hidden) username fields for accessibility: %o
debug [DOM] Input elements should have autocomplete attributes (suggested: "username"): %o
debug [DOM] Input elements should have autocomplete attributes (suggested: "current-password"): %o
debug [DOM] Input elements should have autocomplete attributes (suggested: "new-password"): %o
debug [DOM] Input elements should have autocomplete attributes (suggested: "new-password"):
debug [DOM] Multiple forms should be contained in their own form elements; break up complex forms into ones that represent a single action: %o`
	if s := strings.Join(got, "\n"); s != want {
		t.Errorf("got\n%s\nwant\n%s", s, want)
	}
}
