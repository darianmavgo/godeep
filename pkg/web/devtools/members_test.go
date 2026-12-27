package devtools

import (
	"encoding/json"
	"testing"
)

// TestMembers reads members of common elements that the Properties tab lists.
func TestMembers(t *testing.T) {
	const html = `<!doctype html><title>M</title><link rel=icon href=data:,><style>body{margin:8px;height:3000px}</style>
<img id=a width=10 height=10 style="margin:3.6px"><div style="position:relative;border:2px solid;left:5px"><img id=b width=9 height=9></div>
<div id=scroll style="overflow:auto;height:50px;width:90px"><div style="height:90px"></div><img id=c width=9 height=9><div style="height:90px"></div></div>
<div style="transform:translate(40px,9px)"><img id=d width=9 height=9></div><img id=e hidden><img id=f width=9 height=9 style="position:fixed;left:70px;top:30px">
<table border=1><tr><td><img id=g width=9 height=9></table><select id=s disabled><option>1<option>2</select><select id=s2><option>x</select>
<template shadowrootslotassignment=Manual for=x id=t></template><map id=m><area href=/x referrerpolicy=origin></map><form id=o rel="noopener x"></form>
<svg><a id=v rel=x download=y><text>t</text></a><style id=w media=print>a{}</style></svg>`
	at := func(expression string) string {
		q, _ := json.Marshal(map[string]any{"expression": expression, "returnByValue": true})
		return "Runtime.evaluate " + string(q)
	}
	const places = `["a","b","c","d","e","f","g"].map(i => { const n = document.getElementById(i); return i + n.x + "," + n.y; }).join(" ")`
	why := func(s string) string {
		return at(`(() => { try { return String(` + s + `); } catch (e) { return e.name + ": " + e.message; } })()`)
	}
	like(t, "members", map[string]string{"/": html},
		at(places), at("scrollTo(0, 60); document.getElementById('scroll').scrollTop = 30; "+places),
		at("[new Image().x, [...s].map(o => o.text).join(), t.shadowRootSlotAssignment, t.htmlFor, m.areas.length, m.areas[0].referrerPolicy, String(m.areas[0]).endsWith('/x'), o.relList.length, o.relList.contains('x'), v.rel, v.download, w.media, w.type].join('|')"),
		why("s.showPicker()"), why("s2.showPicker()"), why("document.createElement('select').showPicker()"),
		at(`(() => { const l = document.createElement("link"); l.blocking = "render x"; l.imageSrcset = "a 1x"; l.imageSizes = "9px"; return l.outerHTML + l.blocking.supports("render") + l.blocking.length; })()`),
		at(`(() => { const f = document.createDocumentFragment(), p = document.createElement("p"); f.append(document.createElement("b")); f.append(p); f.moveBefore(p, f.firstChild); return [...f.children].map(n => n.tagName).join(); })()`),
		why("document.createDocumentFragment().moveBefore(document.createElement('p'), null)"), why("document.body.moveBefore(document.createElement('p'), null)"),
		at(`(() => { const r = document.createElement("div").attachShadow({mode: "open"}); let n = 0; r.onslotchange = () => n++; r.dispatchEvent(new Event("slotchange")); return [n, r.customElementRegistry === customElements, r.pointerLockElement].join(); })()`),
		at(`[document.featurePolicy, m.ownerDocument.fragmentDirective, performance.memory, navigator.webkitTemporaryStorage, styleMedia].map(o => Object.prototype.toString.call(o)).join() + styleMedia.type + styleMedia.matchMedium("screen")`),
		at(`(() => { const d = Object.getOwnPropertyDescriptor(Element, "prototype"); return [d.writable, Object.getOwnPropertyDescriptor(Image, "prototype").writable, Object.getOwnPropertyDescriptor(window, "alert").enumerable, Object.getOwnPropertyDescriptor(window, "Element").enumerable].join(); })()`),
	)
}
