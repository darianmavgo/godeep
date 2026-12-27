package devtools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What an input method does to fields and to text that can be edited, as Chromium
// 162 has it (testdata/compose.txt, written with DEVTOOLS_CHROMIUM).
func TestCompose(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>x</title><body>
<input id=i value="abcd"><textarea id=a>one two</textarea><div id=e contenteditable>text</div><input id=m maxlength=3><input id=r readonly value=fixed><p id=p tabindex=0>p</p>
<script>var log = [];
for (const n of ["keydown", "keypress", "keyup", "beforeinput", "input", "textInput", "compositionstart", "compositionupdate", "compositionend", "selectionchange", "change", "blur"])
  document.addEventListener(n, (e) => log.push(n + " " + (e.target.id ?? "") + (e.data !== undefined ? " " + JSON.stringify(e.data) : "") + (e.inputType ? " " + e.inputType : "") + (e.isComposing ? " composing" : "") + (e.key ? " " + e.key + " " + e.keyCode : "") + (e.cancelable ? " can" : "")), true);
const said = () => { const n = document.activeElement, s = getSelection(); const l = log.splice(0).join("\n"); if (n === document.body) return l + "\n:none"; return l + "\n:" + n.id + " " + JSON.stringify(n.value ?? n.textContent) + " " + (n.value === undefined ? s.anchorOffset + "-" + s.focusOffset : n.selectionStart + "-" + n.selectionEnd); };
</script>`))
	}))
	defer srv.Close()
	set := func(rest string) [2]string { return [2]string{"Input.imeSetComposition", rest} }
	js := func(s string) [2]string { return [2]string{"", s} }
	insert := func(s string) [2]string { return [2]string{"Input.insertText", `{"text":"` + s + `"}`} }
	steps := [][2]string{
		set(`{"text":"に","selectionStart":1,"selectionEnd":1}`),
		js(`i.focus(); i.setSelectionRange(2, 2)`),
		set(`{"text":"に","selectionStart":1,"selectionEnd":1}`), set(`{"text":"にほ","selectionStart":2,"selectionEnd":2}`), set(`{"text":"にほん","selectionStart":0,"selectionEnd":2}`), insert("日本"),
		set(`{"text":"x","selectionStart":1,"selectionEnd":1}`), set(`{"text":"","selectionStart":0,"selectionEnd":0}`),
		js(`i.select()`), set(`{"text":"y","selectionStart":1,"selectionEnd":1}`), js(`i.blur()`),
		js(`i.value = "abcdef"; i.focus()`), set(`{"text":"Z","selectionStart":1,"selectionEnd":1,"replacementStart":1,"replacementEnd":3}`), insert("Z"),
		js(`a.focus(); a.setSelectionRange(3, 3)`), set(`{"text":"ka","selectionStart":2,"selectionEnd":2}`), insert("か"), insert("!"),
		js(`e.focus(); getSelection().collapse(e.firstChild, 2)`), set(`{"text":"né","selectionStart":2,"selectionEnd":2}`), set(`{"text":"née","selectionStart":1,"selectionEnd":1}`), insert("née"),
		js(`m.focus()`), set(`{"text":"abcde","selectionStart":5,"selectionEnd":5}`), insert("abcde"),
		js(`r.focus()`), set(`{"text":"a","selectionStart":1,"selectionEnd":1}`), insert("a"),
		js(`p.focus()`), set(`{"text":"a","selectionStart":1,"selectionEnd":1}`),
		js(`i.value = ""; i.focus(); i.oncompositionupdate = (e) => { if (e.data === "q") i.value = "by script"; }`), set(`{"text":"q","selectionStart":1,"selectionEnd":1}`), insert("w"),
		js(`i.oncompositionupdate = null; i.onbeforeinput = (e) => e.preventDefault()`), set(`{"text":"k","selectionStart":1,"selectionEnd":1}`), insert("k"),
		set(`{"text":"a","selectionStart":5,"selectionEnd":5}`), set(`{"text":"a","selectionStart":-1,"selectionEnd":-1}`), set(`{"text":"a","selectionStart":1,"selectionEnd":1,"replacementStart":1}`), set(`{"text":"a"}`),
	}
	say := func(c asker) string {
		var b strings.Builder
		for _, s := range steps {
			b.WriteString("=== " + s[0] + " " + s[1] + "\n")
			if s[0] == "" {
				c.run(s[1])
			} else {
				for _, m := range c.do(s[0], s[1]) {
					if _, why, ok := strings.Cut(m, `"message":"`); ok {
						b.WriteString("error: " + why[:strings.Index(why, `"`)] + "\n")
					}
				}
				c.run("0")
			}
			for _, m := range c.do("Runtime.evaluate", `{"expression":"said()"}`) {
				if _, v, ok := strings.Cut(m, `"value":"`); ok {
					var said string
					if err := json.Unmarshal([]byte(`"`+strings.TrimSuffix(v, `"}}}`)+`"`), &said); err != nil {
						t.Fatal(err, v)
					}
					b.WriteString(said + "\n")
				}
			}
		}
		return b.String()
	}
	file := filepath.Join("testdata", "compose.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		c := newChromium(t, chromium, srv.URL+"/")
		time.Sleep(time.Second)
		if err := os.WriteFile(file, []byte(say(c)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "=== ")
	got := strings.Split(say(newOwn(t, srv.URL+"/")), "=== ")
	if len(got) != len(want) {
		t.Fatalf("%s is of other steps", file)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("step %d\n--- got\n%s--- want\n%s", i, got[i], want[i])
		}
	}
}
