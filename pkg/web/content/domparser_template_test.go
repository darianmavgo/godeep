package content

import "testing"

// A document has a second one for what is in its templates, which nothing may
// go through as if it were in the document.
func TestDocumentWithTemplate(t *testing.T) {
	p := loadHTML(t, `<!doctype html><meta http-equiv=Content-Security-Policy content="style-src 'unsafe-inline'"><div id=out></div>`)
	const markup = `"<template><b>1</b><script>x<\/script></template><script>y<\/script><i style='color:red'>2</i>"`
	for _, c := range [][2]string{
		{`const d = new DOMParser().parseFromString(` + markup + `, "text/html"); return d.querySelectorAll("script").length + d.querySelector("template").innerHTML`, `1<b>1</b><script>x</script>`},
		{`const d = new DOMParser().parseFromString(` + markup + `, "text/html").cloneNode(true); return d.querySelector("i").outerHTML + d.querySelector("template").content.childNodes.length`, `<i style="color:red">2</i>2`},
		{`document.body.innerHTML = ` + markup + `; return document.cloneNode(true).querySelector("template").innerHTML`, `<b>1</b><script>x</script>`},
		{`const d = document.implementation.createHTMLDocument(""); d.body.innerHTML = ` + markup + `; return new XMLSerializer().serializeToString(d).includes("template") + "" + document.importNode(d.body, true).childNodes.length + document.adoptNode(d.body).childNodes.length`, `true33`},
		{`return Document.parseHTMLUnsafe(` + markup + `).querySelectorAll("template").length + ""`, `1`},
	} {
		if got := eval(t, p, `(() => {`+c[0]+`})()`); got != c[1] {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
	}
}
