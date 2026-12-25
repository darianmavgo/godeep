package js

import "testing"

// What pages see of Observable, HID, USB and Ink. The standard's own tests
// (web_tests/external/wpt/dom/observable) are run by hand against Chromium's copy.
func TestObservable(t *testing.T) {
	rt := newCryptoRuntime(t)
	for src, want := range map[string]string{
		`const l = []; const o = new Observable((s) => { l.push("start"); s.addTeardown(() => l.push("end")); s.next(1); s.next(2); s.complete(); s.next(3); });
		 o.map((v) => v * 10).subscribe({ next: (v) => l.push(v), complete: () => l.push("done") }); l.join()`: "start,10,20,end,done",
		`let s1; const o2 = new Observable((s) => { s1 = s; }), got = [], c1 = new AbortController(), c2 = new AbortController();
		 o2.subscribe((v) => got.push("a" + v), { signal: c1.signal }); o2.subscribe((v) => got.push("b" + v), { signal: c2.signal });
		 s1.next(1); c1.abort(); s1.next(2); got.push(s1.active); c2.abort("why"); got.push(s1.active, s1.signal.reason); got.join()`: "a1,b1,b2,true,false,why",
		`const clicks = [], el = new EventTarget(); el.when("click").take(1).subscribe((e) => clicks.push(e.type)); el.dispatchEvent(new Event("click")); el.dispatchEvent(new Event("click")); clicks.join()`:      "click",
		`const order = [], k = new AbortController(), any = AbortSignal.any([k.signal]); any.onabort = () => order.push("any"); k.signal.onabort = () => order.push("own " + any.aborted); k.abort(); order.join()`: "own true,any",
		`[HID, USB, Ink, Subscriber].map((C) => { try { new C(); return "made"; } catch (e) { return e.constructor === TypeError; } }).join()`:                                                                      "true,true,true,true",
		`[navigator.hid instanceof HID, navigator.usb instanceof USB, navigator.ink instanceof Ink, String(navigator.usb)].join()`:                                                                                  "true,true,true,[object USB]",
	} {
		got, err := rt.EvalAny("(() => { " + src[:lastStatement(src)] + "return " + src[lastStatement(src):] + " })()")
		if err != nil || got != want {
			t.Errorf("%s\n is %v (%v), want %s", src, got, err, want)
		}
	}
}

// lastStatement is where the last statement of src begins.
func lastStatement(src string) int {
	depth := 0
	at := 0
	for i, c := range src {
		switch c {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			depth--
		case ';':
			if depth == 0 && i < len(src)-1 {
				at = i + 1
			}
		}
	}
	return at
}

func TestSanitizer(t *testing.T) {
	rt := newCryptoRuntime(t)
	const page = `const e = document.createElement("div"), all = '<svg><a href="#a" xlink:href="java&#10;script:1">x</a></svg><p onclick=x>a<!-- c -->b<script>1</' + 'script></p><img src=x onerror=1><b class=q data-w=1>t</b><iframe src=x></iframe>';`
	for src, want := range map[string]string{
		page + `e.setHTML(all); e.innerHTML`:                    `<svg><a href="#a">x</a></svg><p>ab</p><b>t</b>`,
		page + `e.setHTML(all, { sanitizer: {} }); e.innerHTML`: `<svg><a href="#a">x</a></svg><p>ab</p><img src="x"><b class="q" data-w="1">t</b>`,
		page + `e.setHTML(all, { sanitizer: { elements: ["b"], replaceWithChildrenElements: ["p"], attributes: [], dataAttributes: true } }); e.innerHTML + e.firstChild.data`: `ab<b data-w="1">t</b>ab`,
		page + `const d = Document.parseHTML(all); d.body.innerHTML`: `<svg><a href="#a">x</a></svg><p>ab</p><b>t</b>`,
		page + `const s = new Sanitizer({ elements: ["b"] }), l = [s.allowElement("i"), s.allowElement("i"), s.removeElement("b"), s.setComments(true), s.replaceElementWithChildren("html")]; l.push(JSON.stringify(s.get().elements)); l.join()`: `true,false,true,false,false,[{"name":"i","namespace":"http://www.w3.org/1999/xhtml","removeAttributes":[]}]`,
		page + `const m = (() => { try { new Sanitizer({ elements: ["b"], removeElements: ["i"] }); } catch (x) { return x.name + x.message; } })(); m`:                                                                                            `TypeErrorFailed to construct 'Sanitizer': Invalid Sanitizer configuration.`,
	} {
		got, err := rt.EvalAny("(() => { " + src[:lastStatement(src)] + "return " + src[lastStatement(src):] + " })()")
		if err != nil || got != want {
			t.Errorf("%s\n is %v (%v), want %s", src[len(page):], got, err, want)
		}
	}
}

// Attributes keep the name with which they were made, and are found, changed and
// taken away by their namespace.
func TestNamespacedAttributes(t *testing.T) {
	rt := newCryptoRuntime(t)
	const xlink = `const X = "http://www.w3.org/1999/xlink", d = document.createElement("div"); d.innerHTML = '<svg><use href="#a" xlink:href="#b"></use></svg>'; const u = d.firstChild.firstChild;`
	for src, want := range map[string]string{
		xlink + `[u.getAttributeNS(X, "href"), u.getAttributeNS(null, "href"), u.attributes[1].namespaceURI, u.attributes[1].prefix].join()`: "#b,#a,http://www.w3.org/1999/xlink,xlink",
		xlink + `u.removeAttributeNS(X, "href"); d.innerHTML`:                                                                                `<svg><use href="#a"></use></svg>`,
		xlink + `u.setAttributeNS(X, "xlink:href", "#c"); d.innerHTML`:                                                                       `<svg><use href="#a" xlink:href="#c"></use></svg>`,
	} {
		got, err := rt.EvalAny("(() => { " + src[:lastStatement(src)] + "return " + src[lastStatement(src):] + " })()")
		if err != nil || got != want {
			t.Errorf("%s\n is %v (%v), want %s", src[len(xlink):], got, err, want)
		}
	}
}
