package devtools

import (
	"strings"
	"testing"
)

// A half of a pair of surrogates is one character for the client.
func TestHalfPairs(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><title>One</title><script>localStorage.setItem("half", "\ud800x\udc00\udc00 \\ufffd \ufffd")</script>`})
	b := newTab(t, at+"/")
	c := connect(t, b)
	got, _ := c.ask("DOMStorage.getDOMStorageItems", `{"storageId":{"storageKey":"`+at+`/","isLocalStorage":true}}`)
	if got = strings.ReplaceAll(got, "\ufffd", `\ufffd`); got != `{"entries":[["half","\ud800x\udc00\udc00 \\ufffd \ufffd"]]}` {
		t.Error(got)
	}
	if got, _ = c.ask("Runtime.evaluate", `{"expression":"'\\ud800z'"}`); got != `{"result":{"type":"string","value":"\ud800z"}}` {
		t.Error(got)
	}
	if got, _ = c.ask("DOMStorage.setDOMStorageItem", `{"storageId":{"storageKey":"`+at+`/","isLocalStorage":true},"key":"k","value":"\ud800\ud83d\ude00"}`); got != "{}" {
		t.Error(got)
	}
	if got = c.run("localStorage.k.charCodeAt(0) + \" \" + localStorage.k.length"); got != "55296 3" {
		t.Error(got)
	}
}
