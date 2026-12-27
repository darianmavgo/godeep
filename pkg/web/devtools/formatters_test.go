package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The formatters of a page show its objects, those in what they made too.
func TestFormatters(t *testing.T) {
	p := newProbe(t, "<p>")
	p.call("Runtime.enable", "")
	p.eval(`class Money { constructor(n) { this.n = n } }
		devtoolsFormatters = [{
			header: (x, config) => x instanceof Money ? ["span", {style: "color: green"}, x.n, " euro", config ? config.more : ""] : null,
			hasBody: x => x.n > 5,
			body: x => ["ol", {}, ["li", {}, ["object", {object: new Money(1), config: {more: "!"}}]], ["li", {}, ["object", {object: "text"}]]],
		}]; 1`, "")
	p.call("Runtime.setCustomObjectFormatterEnabled", `{"enabled":true}`)
	header := func(v any) string { s, _ := at(v, "customPreview.header").(string); return s }

	v := at(p.eval("new Money(7)", `,"generatePreview":true,"objectGroup":"g"`), "result")
	if got := header(v); got != `["span",{"style":"color: green"},7," euro",""]` {
		t.Error(got)
	}
	body := p.call("Runtime.callFunctionOn", fmt.Sprintf(`{"objectId":%q,"functionDeclaration":"function(f) { return f.call(this) }","arguments":[{"objectId":%q}],"returnByValue":true}`,
		at(v, "objectId"), at(v, "customPreview.bodyGetterId")))
	b, _ := json.Marshal(at(body, "result.value"))
	if s := string(b); strings.Count(s, `"object"`) < 3 || !strings.Contains(s, `[\"span\",{\"style\":\"color: green\"},1,\" euro\",\"!\"]`) || !strings.Contains(s, `"text"`) {
		t.Error(s)
	}

	p.eval("console.log(new Money(3), {})", "")
	said := p.events("Runtime.consoleAPICalled")
	args, _ := at(said[len(said)-1], "args").([]any)
	if len(args) != 2 || !strings.Contains(header(args[0]), "3,") || at(args[0], "customPreview.bodyGetterId") != nil || header(args[1]) != "" {
		t.Error(args)
	}
	if v := at(p.eval("new Money(7)", ""), "result"); header(v) != "" {
		t.Error("formatted without a preview")
	}

	// One that fails is told of.
	for _, x := range [][2]string{
		{"() => { throw new Error('no') }", "Uncaught Error: no"},
		{"() => [1]", "Uncaught tag name must be a string"},
		{"() => { const a = ['b', {}]; a.push(a); return a }", "Uncaught Too deep hierarchy of inlined custom previews"},
	} {
		n := len(p.events("Runtime.consoleAPICalled"))
		v := p.eval("devtoolsFormatters = [{header: "+x[0]+", hasBody: () => false}]; ({})", `,"generatePreview":true`)
		said := p.events("Runtime.consoleAPICalled")[n:]
		if len(said) != 1 || at(said[0], "type") != "error" || at(said[0], "args.0.value") != "Custom Formatter Failed: "+x[1] {
			t.Error(x, said)
		}
		if at(v, "result.className") != "Object" || header(at(v, "result")) != "" {
			t.Error(v)
		}
	}
	p.call("Runtime.setCustomObjectFormatterEnabled", `{"enabled":false}`)
	n := len(p.events("Runtime.consoleAPICalled"))
	p.eval("({})", `,"generatePreview":true`)
	if len(p.events("Runtime.consoleAPICalled")) != n {
		t.Error("a formatter ran after they were turned off")
	}
}
