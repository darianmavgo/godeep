package content

import (
	"context"
	"strings"
	"testing"
)

// form.elements finds the fields by number, id and name.
func TestFormElements(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.com/", `<!doctype html><form><input name=q value=1><input id=who name=w><input type=image name=pic>
		<input type=radio name=r value=a><input type=radio name=r value=b checked><input name=length><button name=go>x</button></form><script>
		const e = document.forms[0].elements, [q, who, pic, ra, rb, len, go] = document.querySelectorAll("form *");
		const was = {
			kind: e instanceof HTMLFormControlsCollection && e instanceof HTMLCollection,
			count: e.length === 6 && e[1] === who && e.item(5) === go && [...e].length === 6,
			name: e.namedItem("q") === q && e.q === q && e["q"] === q,
			id: e.namedItem("who") === who && e.namedItem("w") === who && e.who === who,
			none: e.namedItem("nobody") === null && e.nobody === undefined && e.namedItem("") === null,
			image: e.namedItem("pic") === null,
			radio: e.r instanceof RadioNodeList && e.namedItem("r").length === 2 && e.r.value === "b",
			own: e.namedItem("length") === len && e.length === 6,
			keys: Object.keys(e).join() === "0,1,2,3,4,5",
		};
		e.r.value = "a"; was.set = ra.checked && !rb.checked;
		e.namedItem("q").value = "2"; was.write = q.value === "2";
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.EvalConsole(`Object.keys(was).length + ":" + Object.keys(was).filter((k) => !was[k])`); err != nil || strings.Trim(got, `"`) != "11:" {
		t.Errorf("wrong: %s %v %v", got, err, p.JSErrors)
	}
}
