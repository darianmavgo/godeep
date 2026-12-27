package devtools

import (
	"strconv"
	"testing"
)

// Call stacks go through the functions of all frames of one origin that have called
// each other.
func TestFrameStacks(t *testing.T) {
	pages := map[string]string{"/": `<!doctype html><title>One</title><iframe src=/in></iframe><script>
function shows() { console.trace("outer"); }
function fails() { null.x; }
function one() { frames[0].inner(); }
function two() { frames[0].back(shows); }
function three() { frames[0].back(fails); }
function four() { frames[0].bad(); }
const said = (f) => { try { console.log(f()) } catch (e) { console.log(e.stack) } };
const cases = [
  function c0() { return frames[0].bad() },
  function c1() { return frames[0].back(fails) },
  function c2() { return frames[0].stack() },
  function c3() { return new (frames[0].Thing)().stack },
  function c4() { return frames[0].thing.stack },
  function c5() { return frames[0].thing.method() },
  function c6() { return frames[0].thing[String("other")]() },
  function c7() { return frames[0].back(() => frames[0].bad()) },
  function c8() { return frames[0].Array.from([1], () => fails()) },
  function c9() { return [1].map(frames[0].bad) },
  function c10() { const o = {}; frames[0].back(function skipped() { Error.captureStackTrace(o, skipped); }); return o.stack; },
  function c11() { const o = {}; frames[0].back(function f() { frames[0].take(o); }); return o.stack; },
  function c12() { Error.stackTraceLimit = 2; try { return frames[0].back(() => { throw Error("two") }) } finally { Error.stackTraceLimit = 10 } },
  function c13() { return (function down(n) { return n ? frames[0].back(() => down(n - 1)) : fails() })(6) },
  function c14() { return eval("frames[0].stack()") },
  function c15() { Error.prepareStackTrace = (e, l) => l.map(s => [s.getFunctionName(), s.getLineNumber(), s.isToplevel(), s.getTypeName(), s.isConstructor()].join()).join("; "); try { frames[0].back(function () { throw Error("x") }) } catch (e) { return e.stack } finally { delete Error.prepareStackTrace } },
];
async function later() { try { await frames[0].wait() } catch (e) { console.log(e.stack) } }
function click() { const b = frames[0].document.createElement("b"); b.onclick = shows; frames[0].press(b); }
</script>`, "/in": `<script>
function inner() { console.trace("inner"); }
function back(cb) { cb(1); }
function bad() { undefined.y; }
function stack() { return new Error("here").stack; }
function take(o) { Error.captureStackTrace(o, take); }
function press(b) { b.click(); }
class Thing { constructor() { this.stack = Error("made").stack; } }
thing = { get stack() { return stack(); }, method() { return stack(); }, other: function () { return stack(); } };
async function wait() { await 1; undefined.z; }
</script>`}
	steps := []string{`run 0`, `Runtime.enable`, `run setTimeout(one)`, `run setTimeout(two)`, `run setTimeout(three)`, `run setTimeout(four)`,
		`run setTimeout(later)`, `run setTimeout(click)`}
	for i := range 16 {
		steps = append(steps, "run setTimeout(said, 0, cases["+strconv.Itoa(i)+"])")
	}
	like(t, "framestacks", pages, steps...)
}
