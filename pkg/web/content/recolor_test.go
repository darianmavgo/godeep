package content

import (
	"fmt"
	"slices"
	"testing"

	"github.com/darianmavgo/gomium/web/layout"
)

// Another text color is put into the layout as it is, and that is the same as
// what another layout makes of it.
func TestRecolor(t *testing.T) {
	inks := func(b *layout.Box) (out []string) {
		var walk func(*layout.Box)
		walk = func(b *layout.Box) {
			if b == nil {
				return
			}
			for _, ln := range b.Lines {
				for _, r := range ln.Runs {
					s := fmt.Sprint(r.Text, r.Color, r.Shadows)
					for _, d := range r.Decor() {
						s += fmt.Sprint(d.Color)
					}
					out = append(out, s)
					walk(r.Box)
				}
			}
			if b.Style != nil && b.Node != nil { // the others are only there to hold text
				out = append(out, fmt.Sprint(b.Style.Color, b.Style.Background))
			}
			for _, c := range b.Children {
				walk(c)
			}
		}
		walk(b)
		return out
	}
	for _, c := range []struct {
		name, html string
		kept       bool // it stays the layout that it was
	}{
		{"text", `one <b>two</b> <i style="color: red">three</i> <span style="display: inline-block">four</span>`, true},
		{"cut off", `<div style="width: 40px; overflow: hidden; white-space: nowrap; text-overflow: ellipsis">a long line of text</div>`, true},
		{"flex and grid", `<div style="display: flex">text <b>two</b></div><div style="display: grid">text <b>two</b></div>`, true},
		{"::before", `<style>#a::before { content: "x" } b::after { content: "y"; display: block }</style><b>two</b>`, true},
		{"shadow tree", `<style>b { color: red }</style><p id=h></p><script>h.attachShadow({mode: "open"}).innerHTML = "in <b>it</b>"</script>`, true},
		{"underlined in its own color", `<u style="text-decoration-color: red">two</u>`, true},
		{"underlined", `<u>two <b>three</b></u>`, false},
		{"list", `<ul><li>one<li>two</ul>`, false},
		{"table", `<div style="display: table">text</div><table><tr><td>cell</table>`, false},
		{"controls", `<style>#a * { color: inherit }</style><input value=x><select><option>y</select><textarea>z</textarea><button>b</button>`, false},
		{"ruby", `<ruby>a<rt>b</ruby>`, false},
		{"picture", `<svg width=10 height=10><path d="M0 0h9v9z" fill="currentColor"/></svg>`, true},
		{"no picture", `<img alt="text">`, false},
	} {
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><div id=a>`+c.html+`</div><script>0</script>`, Options{})
		if err != nil {
			t.Fatal(err)
		}
		first := p.LayoutBox(800, nil)
		before := inks(first)
		if err := p.Eval(`a.style.color = "rgb(1, 2, 3)"`, "color"); err != nil {
			t.Fatal(err)
		}
		p.ConsumeDOMChanged()
		got := p.LayoutBox(800, nil)
		if (got == first) != c.kept {
			t.Errorf("%s: the layout was kept: %v, want %v", c.name, got == first, c.kept)
		}
		is := inks(got)
		p.boxDirty = true
		again := p.LayoutBox(800, nil)
		if want := inks(again); again == got || !slices.Equal(is, want) || slices.Equal(is, before) {
			t.Errorf("%s:\n got %v\nwant %v\n was %v", c.name, is, want, before)
		}
		p.Close()
	}
}
