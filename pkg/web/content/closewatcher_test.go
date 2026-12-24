package content

import "testing"

// Which of the things that wait for the Escape key it closes, and what the page
// may do against that (Chromium's CloseWatcher::WatcherStack).
func TestCloseWatcher(t *testing.T) {
	const script = `<body><dialog id=d>d</dialog><dialog id=n closedby=none>n</dialog><div id=p popover>p</div><script>
		const make = (name, stay) => {
			const w = new CloseWatcher();
			w.oncancel = e => { said += name + (e.cancelable ? "?" : "!") + " "; if (stay) e.preventDefault(); };
			w.onclose = () => said += name + " ";
			return w;
		};
		let said = "";
		d.oncancel = e => said += "d" + (e.cancelable ? "?" : "!") + " ";
		p.addEventListener("toggle", e => said += "p" + e.newState + " ");
	</script>`
	for _, c := range []struct {
		name string
		do   []string // scripts; "use" is a click of the user, "esc" the key
		want string
	}{
		{"one", []string{`make("a")`, "esc", "esc"}, "a! a "},
		{"a group", []string{`make("a"); make("b")`, "esc"}, "b! b a! a "},
		{"the user between", []string{`make("a")`, "use", `make("b")`, "esc"}, "b! b "},
		{"clicks don't add up", []string{"use", "use", "use", `make("a"); make("b"); make("c")`, "esc"}, "c! c b! b "},
		{"it may stay once", []string{"use", `make("a", true)`, "esc", "esc"}, "a? a! a "},
		{"requestClose", []string{`w = make("a", true); w.requestClose(); w.requestClose(); w.close(); w.close(); w.requestClose()`}, "a? a? a "},
		{"destroy", []string{`w = make("a"); w.destroy(); w.close()`, "esc"}, ""},
		{"a signal", []string{`c = new AbortController(); w = new CloseWatcher({ signal: c.signal }); w.onclose = () => said += "w "; c.abort(); w.close(); w = new CloseWatcher({ signal: c.signal }); w.onclose = () => said += "v "; w.close()`, "esc"}, ""},
		{"a dialog over one", []string{`make("a")`, "use", `d.showModal()`, "esc", "esc"}, "d! a! a "},
		{"a dialog that stays open", []string{`make("a"); n.showModal()`, "esc", `said += n.open`}, "a! a true"},
		{"a popover", []string{`make("a")`, "use", `p.showPopover()`, "esc", `said += p.matches(":popover-open") + " "`, "esc"}, "false a! a "},
		{"a dialog taken out", []string{`d.showModal(); d.remove(); make("a")`, "esc"}, "a! a "},
		{"what it is", []string{`said = [typeof CloseWatcher, CloseWatcher.length, String(new CloseWatcher), Object.keys(CloseWatcher.prototype).join()].join(" ")`}, "function 0 [object CloseWatcher] requestClose,close,destroy,oncancel,onclose"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := LoadHTML(t.Context(), "https://example.test/", script, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, s := range c.do {
				switch s {
				case "use":
					p.touched()
				case "esc":
					p.keyEscape(nil)
				default:
					if err := p.Eval("{"+s+"}", "test"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := p.Eval("document.title = said", "test"); err != nil {
				t.Fatal(err)
			}
			if got, _ := p.Doc.Title(); got != c.want && got+" " != c.want {
				t.Errorf("%q, want %q", got, c.want)
			}
		})
	}
}
