package content

import (
	"context"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

func TestDocumentCharset(t *testing.T) {
	for _, c := range []struct{ kind, body, parent, want string }{
		{"text/html; charset=shift_jis", "<p>", "", "Shift_JIS"},
		{"text/html", "<meta charset=windows-1251><p>", "", "windows-1251"},
		{"text/html", `<meta http-equiv="Content-Type" content="text/html; charset=euc-kr">`, "", "EUC-KR"},
		{"text/html; charset=x-nothing", "<meta charset=big5>", "", "Big5"},
		{"text/html; charset=big5", "\uFEFF<p>", "", "UTF-8"},
		{"text/html", "<meta charset=utf-16>", "", "UTF-8"},
		{"text/html", "<p>caf\xe9", "", "windows-1252"},
		{"text/html", "<meta charset=utf-8><p>caf\xe9", "", "UTF-8"},
		{"text/html", "<title>caf\u00e9 charset</title><p>", "EUC-JP", "EUC-JP"},
		{"text/html", "<meta charset=windows-1252><p>", "EUC-JP", "windows-1252"},
		{"text/html", "<p>", "EUC-JP", "EUC-JP"},
		{"application/json", "{}", "EUC-JP", "UTF-8"},
		{"application/xhtml+xml", `<?xml version="1.0" encoding="iso-8859-2"?><html/>`, "", "ISO-8859-2"},
		{"application/xhtml+xml", `<html/>`, "", "UTF-8"},
	} {
		if got := documentCharset(c.kind, "https://a.example/", []byte(c.body), c.parent); got != c.want {
			t.Errorf("%s %q: %s, want %s", c.kind, c.body, got, c.want)
		}
	}
	if m, _ := DocumentMarkup("text/html; charset=shift_jis", "https://a.example/", []byte("<p>\x93\xfa\x96\x7b")); m != "<p>日本" {
		t.Errorf("Shift_JIS: %q", m)
	}
	if b := textOf("style", "text/css", []byte("@charset \"windows-1251\";a::after{content:'\xc4\xe0'}"), "", ""); string(b) != `@charset "windows-1251";a::after{content:'Да'}` {
		t.Errorf("@charset: %q", b)
	}
}

func TestEncodedAddresses(t *testing.T) {
	for _, c := range []struct{ charset, ref, want string }{
		{"Shift_JIS", "/日?q=日本#日", "/日?q=%93%FA%96{#日"},
		{"Shift_JIS", "?q=☃&a", "?q=%26%239731%3B&a"},
		{"windows-1251", "https://b.example/?Да", "https://b.example/?%C4%E0"},
		{"windows-1251", "data:,?Да", "data:,?Да"},
		{"", "?日", "?日"},
	} {
		if got := encodeQuery(c.charset, c.ref); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.charset, c.ref, got, c.want)
		}
	}
	p, err := LoadHTMLWithOptions(context.Background(), "https://a.example/x", `<a id=a href="?q=日">x</a><p id=o></p>
		<form id=f action="/s"><input name=z value="日"><input name=a value="1 2"><input name=b value=☃><input name=off value=1 disabled>
		<fieldset disabled><legend><input name=in value=1></legend><input name=no value=1></fieldset>
		<select name=s multiple><option selected value="">A</option><option>B<option selected> C  D </option></select><button name=go value=1></button></form>
		<script>document.getElementById("o").textContent = document.characterSet + " " + document.getElementById("a").search;</script>`, Options{Charset: "Shift_JIS"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got := p.Doc.ByID("o").TextContent(); got != "Shift_JIS ?q=%93%FA" {
		t.Errorf("scripts see %q", got)
	}
	f := p.Doc.ByID("f")
	var button *dom.Node
	f.Walk(func(n *dom.Node) {
		if n.Tag == "button" {
			button = n
		}
	})
	if got, _ := p.FormRequest(f, button); got != "https://a.example/s?z=%93%FA&a=1+2&b=%26%239731%3B&in=1&s=&s=C+D&go=1" {
		t.Errorf("form goes to %s", got)
	}
}
