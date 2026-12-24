package content

import "testing"

// What a walk of URLSearchParams and FormData sees of changes made on the way,
// as in Chromium. core-js puts its own URL in place of one that differs.
func TestWalkOfChangingLists(t *testing.T) {
	p := loadHTML(t, `<!doctype html>`)
	const u = `const q = new URLSearchParams("a=1&b=2&c=3"); let s = "";`
	const f = `const q = new FormData(); q.append("a", 1); q.append("b", 2); q.append("c", 3); let s = "";`
	for _, l := range []string{u, f} {
		evals(t, p, [][2]string{
			{`(() => { ` + l + ` q.forEach((v, k) => { q.delete("b"); s += k + v; }); return s; })()`, "a1c3"},
			{`(() => { ` + l + ` for (const [k, v] of q) { if (k === "a") q.append("d", 4); s += k + v; } return s; })()`, "a1b2c3d4"},
			{`(() => { ` + l + ` for (const k of q.keys()) { q.delete("a"); s += k; } return s; })()`, "ac"},
			{`(() => { ` + l + ` for (const v of q.values()) { q.delete("c"); s += v; } return s; })()`, "12"},
			{`(() => { ` + l + ` q.forEach(function (v, k, o) { s += [o === q, this.x].join(""); }, { x: 7 }); return s; })()`, "true7true7true7"},
		})
	}
}
