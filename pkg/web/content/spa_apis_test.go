package content

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

func TestSPAAbortControllerAndFetchSignal(t *testing.T) {
	var fastHits atomic.Int32
	var slowHits, slowCanceled atomic.Int32
	slowArrived, testOver := make(chan struct{}), make(chan struct{})
	var preAbortedHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fast":
			fastHits.Add(1)
			select { // the page aborts /slow after this answer: it must be in flight by then
			case <-slowArrived:
			case <-r.Context().Done():
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/preaborted":
			preAbortedHits.Add(1)
			_, _ = w.Write([]byte("should-not-hit"))
		case "/slow", "/slow-timeout": // answered never, only cancelled
			slowHits.Add(1)
			if r.URL.Path == "/slow" {
				close(slowArrived)
			}
			select {
			case <-r.Context().Done():
				slowCanceled.Add(1)
			case <-testOver:
			}
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><body>
				<div id="out">pending</div>
				<script>
					const results = {};

					// 1. Basic AbortController + signal.aborted + signal.reason + addEventListener('abort') + onabort
					const c1 = new AbortController();
					let listenerCalled = 0;
					let onabortCalled = 0;
					c1.signal.addEventListener("abort", () => { listenerCalled++; });
					c1.signal.onabort = () => { onabortCalled++; };
					if (c1.signal.aborted !== false || c1.signal.reason !== undefined) {
						throw new Error("initial signal state invalid");
					}
					c1.abort("user-cancel");
					c1.abort("second-ignored");
					if (c1.signal.aborted !== true || c1.signal.reason !== "user-cancel") {
						throw new Error("aborted signal state invalid");
					}
					if (listenerCalled !== 1 || onabortCalled !== 1) {
						throw new Error("abort listeners called wrong count: " + listenerCalled + "/" + onabortCalled);
					}
					let threwReason = null;
					try { c1.signal.throwIfAborted(); } catch (e) { threwReason = e; }
					if (threwReason !== "user-cancel") throw new Error("throwIfAborted mismatch");
					results.basic = true;

					// 2. AbortSignal.abort() default DOMException AbortError & custom reason
					const sa1 = AbortSignal.abort();
					if (!sa1.aborted || !(sa1.reason instanceof DOMException) || sa1.reason.name !== "AbortError") {
						throw new Error("AbortSignal.abort() default reason invalid");
					}
					const sa2 = AbortSignal.abort("stop-now");
					if (!sa2.aborted || sa2.reason !== "stop-now") {
						throw new Error("AbortSignal.abort(reason) invalid");
					}
					results.staticAbort = true;

					// 3. AbortSignal.any()
					const anyA = new AbortController();
					const anyB = new AbortController();
					const combined = AbortSignal.any([anyA.signal, anyB.signal]);
					let anyFired = false;
					combined.addEventListener("abort", () => { anyFired = true; });
					anyB.abort("from-b");
					if (!combined.aborted || combined.reason !== "from-b" || !anyFired) {
						throw new Error("AbortSignal.any failed");
					}
					results.any = true;

					// 4. Pre-aborted signal passed to fetch() rejects immediately without hitting server
					const pPre = fetch("/preaborted", { signal: AbortSignal.abort("pre-stop") })
						.then(() => { throw new Error("pre-aborted fetch should reject"); })
						.catch((err) => {
							if (err !== "pre-stop") throw new Error("pre-aborted reason mismatch: " + err);
							results.fetchPreAborted = true;
						});

					// 5. Normal fetch with active signal succeeds
					const fastCtrl = new AbortController();
					const pFast = fetch("/fast", { signal: fastCtrl.signal })
						.then((r) => r.json())
						.then((j) => {
							if (!j || j.ok !== true) throw new Error("fast fetch json mismatch");
							fastCtrl.abort(); // aborting after completion must be harmless
							results.fetchFast = true;
						});

					// 6. In-flight fetch aborted mid-request rejects with AbortError and cancels server request
					const slowCtrl = new AbortController();
					const pSlow = fetch("/slow", { signal: slowCtrl.signal })
						.then(() => { throw new Error("slow fetch should have aborted"); })
						.catch((err) => {
							if (!(err instanceof DOMException) || err.name !== "AbortError") {
								throw new Error("expected AbortError, got: " + err);
							}
							results.fetchInFlightAborted = true;
						});
					pFast.then(() => slowCtrl.abort()); // the server answers /fast once /slow is there

					// 7. AbortSignal.timeout(ms) wired into fetch() rejects with TimeoutError
					const pTimeout = fetch("/slow-timeout", { signal: AbortSignal.timeout(25) })
						.then(() => { throw new Error("timeout fetch should have timed out"); })
						.catch((err) => {
							if (!(err instanceof DOMException) || err.name !== "TimeoutError") {
								throw new Error("expected TimeoutError, got: " + err);
							}
							results.fetchTimeout = true;
						});

					Promise.all([pPre, pFast, pSlow, pTimeout]).then(() => {
						document.getElementById("out").textContent = JSON.stringify(results);
					}).catch((e) => {
						document.getElementById("out").textContent = "ERR:" + e;
					});
				</script>
			</body></html>`))
		}
	}))
	defer srv.Close()
	defer close(testOver)

	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{
		ViewportWidth: 800,
		Fetcher:       fetch.New(),
		WallClock:     true,
		Settle:        20 * time.Second, // at most: it ends when the page is idle
	})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer p.Close()

	if len(p.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors: %v", p.JSErrors)
	}
	// Compared as a set: the order of the keys is the order the fetches ended in.
	out := p.Doc.ByID("out").TextContent()
	var got map[string]bool
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("page result %q: %v", out, err)
	}
	want := map[string]bool{"basic": true, "staticAbort": true, "any": true, "fetchPreAborted": true, "fetchFast": true, "fetchInFlightAborted": true, "fetchTimeout": true}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if preAbortedHits.Load() != 0 {
		t.Fatalf("expected 0 hits to /preaborted, got %d", preAbortedHits.Load())
	}
	if fastHits.Load() != 1 {
		t.Fatalf("expected 1 hit to /fast, got %d", fastHits.Load())
	}
	// Every /slow request that reached the server must be cancelled there. The
	// timed-out one may have been given up before it got that far.
	deadline := time.Now().Add(10 * time.Second)
	for slowCanceled.Load() < slowHits.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hits, canceled := slowHits.Load(), slowCanceled.Load(); canceled < hits {
		t.Fatalf("%d of %d aborted /slow requests were cancelled on the server", canceled, hits)
	}
}

func TestSPAMutationObserver(t *testing.T) {
	html := `<!doctype html><html><body>
		<div id="root"><span id="existing">old</span></div>
		<div id="out">pending</div>
		<script>
			const root = document.getElementById("root");
			const existing = document.getElementById("existing");
			const batches = [];

			const mo = new MutationObserver((records, obs) => {
				if (obs !== mo) throw new Error("observer mismatch");
				for (const r of records) {
					if (!(r instanceof MutationRecord)) throw new Error("expected MutationRecord instance");
					if (!(r.addedNodes instanceof NodeList)) throw new Error("addedNodes must be NodeList");
					if (!(r.removedNodes instanceof NodeList)) throw new Error("removedNodes must be NodeList");
				}
				batches.push(records.map((r) => ({
					type: r.type,
					targetId: r.target.id || r.target.nodeName,
					added: r.addedNodes.length,
					removed: r.removedNodes.length,
					attr: r.attributeName,
					oldValue: r.oldValue,
					hasPrev: !!r.previousSibling,
				})));
			});
			mo.observe(root, {
				childList: true,
				attributes: true,
				attributeOldValue: true,
				attributeFilter: ["data-state"],
				characterData: true,
				characterDataOldValue: true,
				subtree: true,
			});

			// 1. appendChild
			const addedEl = document.createElement("p");
			addedEl.id = "p1";
			root.appendChild(addedEl);

			// 2. setAttribute (filtered-in vs filtered-out)
			addedEl.setAttribute("data-ignored", "x");
			addedEl.setAttribute("data-state", "open");
			addedEl.setAttribute("data-state", "closed");

			// 3. characterData on subtree text node
			existing.firstChild.data = "updated";

			// 4. removeChild
			root.removeChild(addedEl);

			// 5. textContent mutation
			existing.textContent = "replaced-text";

			// 6. innerHTML mutation
			root.innerHTML = "<b>one</b><i>two</i>";

			queueMicrotask(() => {
				// 7. takeRecords() drains synchronously before microtask delivery
				root.setAttribute("data-state", "sync");
				const syncRecs = mo.takeRecords();
				if (syncRecs.length !== 1 || syncRecs[0].attributeName !== "data-state") {
					throw new Error("takeRecords failed: " + syncRecs.length);
				}

				// 8. disconnect() stops further callbacks
				mo.disconnect();
				root.appendChild(document.createElement("em"));

				queueMicrotask(() => {
					if (batches.length !== 1) {
						throw new Error("expected 1 microtask batch, got " + batches.length);
					}
					const recs = batches[0];
					// Expect: appendChild, setAttr(open), setAttr(closed), charData, removeChild, textContent, innerHTML
					if (recs.length !== 7) {
						throw new Error("expected 7 records, got " + recs.length + ": " + JSON.stringify(recs));
					}
					if (recs[0].type !== "childList" || recs[0].added !== 1 || !recs[0].hasPrev) throw new Error("rec0 mismatch");
					if (recs[1].type !== "attributes" || recs[1].attr !== "data-state" || recs[1].oldValue !== null) throw new Error("rec1 mismatch");
					if (recs[2].type !== "attributes" || recs[2].attr !== "data-state" || recs[2].oldValue !== "open") throw new Error("rec2 mismatch");
					if (recs[3].type !== "characterData" || recs[3].oldValue !== "old") throw new Error("rec3 mismatch");
					if (recs[4].type !== "childList" || recs[4].removed !== 1 || !recs[4].hasPrev) throw new Error("rec4 mismatch");
					if (recs[5].type !== "childList" || recs[5].removed !== 1 || recs[5].added !== 1) throw new Error("rec5 mismatch");
					if (recs[6].type !== "childList" || recs[6].added !== 2) throw new Error("rec6 mismatch");

					document.getElementById("out").textContent = "OK:" + recs.length;
				});
			});
		</script>
	</body></html>`

	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", html, Options{
		ViewportWidth: 800,
		Settle:        50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	defer p.Close()

	if len(p.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors: %v", p.JSErrors)
	}
	if got := p.Doc.ByID("out").TextContent(); got != "OK:7" {
		t.Fatalf("got %q, want %q", got, "OK:7")
	}
}

func TestSPAIntersectionAndResizeObservers(t *testing.T) {
	html := `<!doctype html><html><body style="margin:0;padding:0;">
		<div id="box" style="width:120px;height:50px;">box</div>
		<div id="spacer" style="width:10px;height:1500px;"></div>
		<div id="lazy" style="width:100px;height:40px;">lazy</div>
		<div id="out">pending</div>
		<script>
			const box = document.getElementById("box");
			const lazy = document.getElementById("lazy");
			const roSizes = [];
			const ioStates = [];
			const lazyStates = [];

			const ro = new ResizeObserver((entries) => {
				for (const e of entries) {
					if (!(e instanceof ResizeObserverEntry)) throw new Error("expected ResizeObserverEntry");
					roSizes.push(Math.round(e.contentRect.width) + "x" + Math.round(e.contentRect.height));
				}
			});
			ro.observe(box);

			const io = new IntersectionObserver((entries) => {
				for (const e of entries) {
					if (!(e instanceof IntersectionObserverEntry)) throw new Error("expected IntersectionObserverEntry");
					if (e.target === box) ioStates.push(e.isIntersecting + ":" + Math.round(e.intersectionRatio * 100));
					if (e.target === lazy) lazyStates.push(e.isIntersecting);
				}
			});
			io.observe(box);
			io.observe(lazy);

			setTimeout(() => {
				// Trigger layout size change and scroll offscreen element into view.
				box.style.width = "240px";
				box.style.height = "80px";
				window.scrollTo(0, 1400);

				setTimeout(() => {
					if (roSizes.length < 2 || roSizes[0] !== "120x50" || roSizes[roSizes.length - 1] !== "240x80") {
						throw new Error("ResizeObserver sizes mismatch: " + JSON.stringify(roSizes));
					}
					if (!ioStates.length || ioStates[0] !== "true:100") {
						throw new Error("IntersectionObserver box mismatch: " + JSON.stringify(ioStates));
					}
					if (lazyStates.length < 2 || lazyStates[0] !== false || lazyStates[lazyStates.length - 1] !== true) {
						throw new Error("IntersectionObserver lazy scroll transition mismatch: " + JSON.stringify(lazyStates));
					}
					document.getElementById("out").textContent = "OK:" + roSizes.join(",") + "|" + lazyStates.join(",");
				}, 40); // after a frame
			}, 40); // after a frame
		</script>
	</body></html>`

	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", html, Options{
		ViewportWidth:  800,
		ViewportHeight: 600,
		Settle:         100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	defer p.Close()

	if len(p.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors: %v", p.JSErrors)
	}
	if got := p.Doc.ByID("out").TextContent(); got != "OK:120x50,240x80|false,true" {
		t.Fatalf("got %q, want %q", got, "OK:120x50,240x80|false,true")
	}
}

func TestSPACustomEventMicrotaskStructuredCloneObjectURL(t *testing.T) {
	html := `<!doctype html><html><body>
		<div id="parent"><button id="child">go</button></div>
		<div id="out">pending</div>
		<script>
			const log = [];

			// 1. CustomEvent with detail + bubbling + initCustomEvent
			const parent = document.getElementById("parent");
			const child = document.getElementById("child");
			let seenDetail = null;
			parent.addEventListener("spa:ping", (ev) => {
				if (!(ev instanceof CustomEvent) || !(ev instanceof Event)) throw new Error("CustomEvent instanceof failed");
				seenDetail = ev.detail;
			});
			child.dispatchEvent(new CustomEvent("spa:ping", { detail: { count: 42 }, bubbles: true, cancelable: true, composed: true }));
			if (!seenDetail || seenDetail.count !== 42) throw new Error("CustomEvent detail/bubble failed");

			const legacyEv = new CustomEvent("old");
			legacyEv.initCustomEvent("spa:legacy", false, false, "hello");
			if (legacyEv.type !== "spa:legacy" || legacyEv.detail !== "hello") throw new Error("initCustomEvent failed");

			// 2. queueMicrotask ordering vs sync and setTimeout
			log.push("sync1");
			setTimeout(() => log.push("timeout"), 0);
			queueMicrotask(() => log.push("micro1"));
			queueMicrotask(() => log.push("micro2"));
			log.push("sync2");

			// 3. structuredClone (deep, circular, Date, RegExp, Map, Set, TypedArray, DataView, Blob, DOMException, DataCloneError)
			const orig = {
				num: 7,
				arr: [1, { nested: "ok" }],
				date: new Date(1700000000000),
				re: /abc/gi,
				map: new Map([["k", { v: 2 }]]),
				set: new Set(["a", "b"]),
				u8: new Uint8Array([10, 20, 30]),
				dv: new DataView(new Uint8Array([1, 2, 3, 4]).buffer, 1, 2),
				blob: new Blob(["hi-blob"], { type: "text/plain" }),
				domErr: new DOMException("nope", "AbortError"),
			};
			orig.self = orig;
			const cloned = structuredClone(orig);
			if (cloned === orig || cloned.self !== cloned) throw new Error("circular structuredClone failed");
			if (cloned.arr[1] === orig.arr[1] || cloned.arr[1].nested !== "ok") throw new Error("nested clone failed");
			if (!(cloned.date instanceof Date) || cloned.date.getTime() !== 1700000000000) throw new Error("Date clone failed");
			if (!(cloned.re instanceof RegExp) || cloned.re.source !== "abc" || cloned.re.flags !== "gi") throw new Error("RegExp clone failed");
			if (cloned.map.get("k").v !== 2 || cloned.map.get("k") === orig.map.get("k")) throw new Error("Map clone failed");
			if (!cloned.set.has("a") || cloned.set.size !== 2) throw new Error("Set clone failed");
			if (cloned.u8[1] !== 20 || cloned.u8.buffer === orig.u8.buffer) throw new Error("Uint8Array clone failed");
			if (!(cloned.dv instanceof DataView) || cloned.dv.byteLength !== 2 || cloned.dv.getUint8(0) !== 2) throw new Error("DataView clone failed");
			if (!(cloned.blob instanceof Blob) || cloned.blob.type !== "text/plain") throw new Error("Blob clone failed");
			if (!(cloned.domErr instanceof DOMException) || cloned.domErr.name !== "AbortError") throw new Error("DOMException clone failed");

			let cloneErrName = "";
			try { structuredClone(() => {}); } catch (e) { cloneErrName = e.name; }
			if (cloneErrName !== "DataCloneError") throw new Error("expected DataCloneError for function, got " + cloneErrName);

			// 4. URL.createObjectURL / fetch(blobURL) / URL.revokeObjectURL
			const blob = new Blob(["hello-object-url"], { type: "text/plain" });
			const objURL = URL.createObjectURL(blob);
			if (!objURL.startsWith("blob:https://spa.test/")) throw new Error("unexpected objectURL: " + objURL);

			fetch(objURL).then((resp) => {
				if (!resp.ok || resp.headers.get("content-type") !== "text/plain") {
					throw new Error("blob fetch response metadata invalid");
				}
				return resp.text();
			}).then((txt) => {
				if (txt !== "hello-object-url") throw new Error("blob fetch text mismatch: " + txt);
				URL.revokeObjectURL(objURL);
				return fetch(objURL).then(
					() => { throw new Error("revoked objectURL should fail to fetch"); },
					(err) => {
						if (!(err instanceof TypeError)) throw new Error("expected TypeError after revoke");
					}
				);
			}).then(() => {
				setTimeout(() => {
					const order = log.join(",");
					if (order !== "sync1,sync2,micro1,micro2,timeout") {
						throw new Error("microtask order mismatch: " + order);
					}
					document.getElementById("out").textContent = "OK";
				}, 5);
			}).catch((e) => {
				document.getElementById("out").textContent = "ERR:" + e;
			});
		</script>
	</body></html>`

	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", html, Options{
		ViewportWidth: 800,
		Settle:        100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	defer p.Close()

	if len(p.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors: %v", p.JSErrors)
	}
	if got := p.Doc.ByID("out").TextContent(); got != "OK" {
		t.Fatalf("got %q, want %q", got, "OK")
	}
}

func TestSPAClosestMatchesClassListToggleDataset(t *testing.T) {
	html := `<!doctype html><html><body>
		<section id="card" class="card featured" data-user-id="99" data-theme="dark">
			<div class="card-body">
				<button id="btn" class="btn primary" data-action-name="save-item">Save</button>
			</div>
		</section>
		<div id="out">pending</div>
		<script>
			const card = document.getElementById("card");
			const btn = document.getElementById("btn");

			// 1. Element.matches & Element.closest
			if (!btn.matches("button.btn.primary[data-action-name='save-item']")) throw new Error("matches positive failed");
			if (btn.matches(".card")) throw new Error("matches negative failed");
			if (btn.closest("button") !== btn) throw new Error("closest self failed");
			if (btn.closest(".card.featured") !== card) throw new Error("closest ancestor failed");
			if (btn.closest("article") !== null) throw new Error("closest miss should return null");
			let selErr = "";
			try { btn.matches("[in="); } catch (e) { selErr = e.name; }
			if (selErr !== "SyntaxError") throw new Error("invalid selector should throw SyntaxError, got " + selErr);

			// 2. classList.toggle(cls, force) including truthy/falsy coercion
			if (btn.classList.toggle("active") !== true || !btn.classList.contains("active")) throw new Error("toggle add failed");
			if (btn.classList.toggle("active") !== false || btn.classList.contains("active")) throw new Error("toggle remove failed");
			if (btn.classList.toggle("open", true) !== true || !btn.classList.contains("open")) throw new Error("toggle force true failed");
			if (btn.classList.toggle("open", 1) !== true || !btn.classList.contains("open")) throw new Error("toggle truthy 1 must keep class");
			if (btn.classList.toggle("open", "yes") !== true || !btn.classList.contains("open")) throw new Error("toggle truthy string must keep class");
			if (btn.classList.toggle("open", 0) !== false || btn.classList.contains("open")) throw new Error("toggle falsy 0 must remove class");
			if (btn.classList.toggle("open", "") !== false || btn.classList.contains("open")) throw new Error("toggle falsy empty string must stay absent");
			let tokErr = "";
			try { btn.classList.toggle(""); } catch (e) { tokErr = e.name; }
			if (tokErr !== "SyntaxError") throw new Error("empty token should throw SyntaxError");

			// 3. HTMLElement.dataset (camelCase <-> kebab-case reflection)
			if (!(card.dataset instanceof DOMStringMap)) throw new Error("dataset instanceof DOMStringMap failed");
			if (card.dataset.userId !== "99" || card.dataset.theme !== "dark") throw new Error("dataset read failed");
			if (card.dataset.missing !== undefined) throw new Error("dataset missing should be undefined");
			if (typeof String(card.dataset) !== "string") throw new Error("String(dataset) failed");

			card.dataset.firstName = "Ada";
			if (card.getAttribute("data-first-name") !== "Ada") throw new Error("dataset camelCase -> kebab-case write failed");
			if (!("firstName" in card.dataset)) throw new Error("dataset 'in' check failed");

			card.setAttribute("data-last-login-ts", "12345");
			if (card.dataset.lastLoginTs !== "12345") throw new Error("dataset kebab-case -> camelCase read failed");

			const keys = Object.keys(card.dataset).sort().join(",");
			if (keys !== "firstName,lastLoginTs,theme,userId") throw new Error("dataset keys mismatch: " + keys);

			delete card.dataset.theme;
			if (card.hasAttribute("data-theme") || card.dataset.theme !== undefined) throw new Error("dataset delete failed");

			let dsErr = "";
			try { card.dataset["bad-key"] = "1"; } catch (e) { dsErr = e.name; }
			if (dsErr !== "SyntaxError") throw new Error("dataset hyphenated key should throw SyntaxError, got " + dsErr);

			document.getElementById("out").textContent = "OK";
		</script>
	</body></html>`

	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", html, Options{
		ViewportWidth: 800,
		Settle:        50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	defer p.Close()

	if len(p.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors: %v", p.JSErrors)
	}
	if got := p.Doc.ByID("out").TextContent(); got != "OK" {
		t.Fatalf("got %q, want %q", got, "OK")
	}
}

// Observers are checked once per frame, not after every task that changes
// the DOM, and overdue timers leave the owner loop time to draw.
func TestObserversOncePerFrameAndTimerBudget(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", `<!doctype html><body>
		<div id="box" style="width:10px;height:10px"></div>
		<script>
			const box = document.getElementById("box");
			window.sizes = [];
			new ResizeObserver((es) => sizes.push(es[0].contentRect.width)).observe(box);
			for (let i = 1; i <= 5; i++) setTimeout(() => { box.style.width = 10 + i + "px"; }, 20);
		</script>`, Options{ViewportWidth: 800, ViewportHeight: 600, Settle: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	sizes, err := p.EvalV8(context.Background(), "sizes.join()")
	if err != nil || sizes != "10,15" {
		t.Fatalf("sizes seen = %v, %v; want 10,15", sizes, err)
	}
	if _, err := p.EvalV8(context.Background(), `window.fired = 0;
		for (let i = 0; i < 40; i++) setTimeout(() => { const t = Date.now(); while (Date.now() - t < 5); fired++; }, 0)`); err != nil {
		t.Fatal(err)
	}
	ticks := 1
	for ; ticks < 100; ticks++ {
		if _, _, more := p.Tick(); !more {
			break
		}
	}
	fired, _ := p.EvalV8(context.Background(), "String(fired)")
	if fired != "40" || ticks < 10 {
		t.Fatalf("fired %s timers of 5 ms in %d ticks, want 40 in at least 10", fired, ticks)
	}
}

// A script and the person typing work on the same field: each sees what the
// other did, and the form sends what the field shows.
func TestScriptAndTypingShareFieldState(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", `<!doctype html><body><form id="f" action="/s">
		<input id="q" name="q" value="start"><textarea id="ta" name="ta">old</textarea>
		<input type="checkbox" id="c" name="c">
		<input type="radio" id="r1" name="r" value="1" checked><input type="radio" id="r2" name="r" value="2">
		<select id="s" name="s"><option value="a" selected>A<option value="b">B</select></form>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(src, want string) {
		t.Helper()
		if got, err := p.EvalV8(context.Background(), src); err != nil || got != want {
			t.Fatalf("%s = %q, %v; want %q", src, got, err, want)
		}
	}
	q := p.Doc.ByID("q")
	typed := func(n *dom.Node, s string) {
		for _, r := range s {
			p.KeyInput(n, KeyInputEvent{Key: string(r), Text: string(r)})
		}
	}
	eval(`for (const id of ["q", "ta", "c", "r1", "r2", "s"]) globalThis[id] = document.getElementById(id); q.value`, "start")
	eval(`(q.value = "", [q.value, q.defaultValue].join())`, ",start")
	typed(q, "Go")
	eval("q.value", "Go")
	if got := nodeValue(q); got != "Go" {
		t.Fatalf("field shows %q, want Go", got)
	}
	eval(`(ta.value = "a\r\nb", ta.value + "|" + ta.defaultValue)`, "a\nb|old")
	typed(p.Doc.ByID("ta"), "c")
	eval("ta.value", "a\nbc")
	eval(`(c.checked = true, r2.checked = true, s.value = "b", [r1.checked, r1.defaultChecked, s.selectedIndex].join())`, "false,true,1")
	if got := p.collectFormValues(p.Doc.ByID("f"), nil).Encode("UTF-8"); got != "q=Go&ta=a%0D%0Abc&c=on&r=2&s=b" {
		t.Fatalf("form sends %s", got)
	}
}

// An observer reports a target when it crosses a threshold, and never one
// without a box; the ratio is a float, as in Chromium. Searches see changes made since the index was built.
func TestIntersectionThresholdsAndScopedSearch(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", `<!doctype html><body style="margin:0">
		<div id="a" style="height:100px"></div><div id="none" style="display:none"></div>
		<div id="low" style="position:absolute;top:620px;height:100px;width:10px"></div>
		<script>
			window.log = [];
			const $ = (s) => document.getElementById(s);
			const see = (es) => { for (const e of es) log.push(e.target.id + e.isIntersecting + e.intersectionRatio); };
			const io = new IntersectionObserver(see, { threshold: [0, 1] });
			io.observe($("a")); io.observe($("none"));
			new IntersectionObserver(see, { rootMargin: "0px 0px 10%" }).observe($("low"));
			setTimeout(() => { $("a").style.height = "120px"; }, 40);
			const box = document.createElement("div");
			document.body.appendChild(box);
			window.found = [];
			for (let i = 0; i < 20; i++) {
				box.innerHTML = "<p class=x><b id=n" + i + "></b></p>";
				found.push(box.querySelectorAll(".x").length + document.querySelectorAll(".x b").length + (box.querySelector("#n" + i) ? 1 : 0) + box.getElementsByTagName("b").length);
			}
		</script>`, Options{ViewportWidth: 800, ViewportHeight: 600, Settle: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for src, want := range map[string]string{`log.join()`: "atrue1,nonefalse0,lowtrue0.4000000059604645", `String(found.every((n) => n === 4))`: "true"} {
		if got, err := p.EvalV8(context.Background(), src); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", src, got, err, want)
		}
	}
}
