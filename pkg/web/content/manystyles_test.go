package content

import "testing"

// A script can change any number of style elements in one go: what tells it that they are
// used waits, and doesn't keep the page.
func TestManyStylesAtOnce(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "http://x.test/", `<!doctype html><body><script>
		var told = 0;
		for (let i = 0; i < 5000; i++) {
			const s = document.createElement("style");
			s.onload = () => { told++; };
			s.textContent = "a" + i + " { color: red }";
			document.body.append(s);
		}
	</script>`, Options{ViewportWidth: 300, ViewportHeight: 220})
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		p.Tick()
	}
	if got, _, err := p.Runtime.EvalText(`String(told)`, "test"); err != nil || got != "5000" {
		t.Errorf("%s of 5000 style elements have loaded: %v", got, err)
	}
}
