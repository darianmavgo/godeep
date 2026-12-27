package devtools

import "testing"

// TestComputedShorthands: what an element's shorthands of corners, rules, triggers and
// markers are when they are computed, as the Properties tab of the Elements panel shows them.
func TestComputedShorthands(t *testing.T) {
	names := `corner corner-top corner-right corner-bottom corner-left corner-block-start corner-block-end corner-inline-start corner-inline-end
corner-top-left corner-top-right corner-bottom-left corner-bottom-right corner-start-start corner-start-end corner-end-start corner-end-end
corner-shape corner-top-shape corner-right-shape corner-bottom-shape corner-left-shape corner-block-start-shape corner-block-end-shape corner-inline-start-shape corner-inline-end-shape
corner-top-left-shape corner-end-end-shape
rule rule-width rule-style rule-color rule-break rule-visibility-items rule-inset rule-inset-cap rule-inset-junction rule-inset-start rule-inset-end
column-rule column-rule-inset column-rule-inset-cap column-rule-inset-junction column-rule-inset-start column-rule-inset-end
row-rule row-rule-width row-rule-style row-rule-color row-rule-inset row-rule-inset-cap row-rule-inset-junction row-rule-inset-start row-rule-inset-end
timeline-trigger timeline-trigger-activation-range timeline-trigger-active-range timeline-trigger-name timeline-trigger-source marker`
	steps := []string{}
	for _, id := range []string{"plain", "round", "ruled", "apart", "inset", "timed", "marked", "marks", "times", "sided"} {
		steps = append(steps, "run document.title = `"+names+"`.split(/\\s+/).map((n) => n + ': ' + getComputedStyle(document.getElementById('"+id+"')).getPropertyValue(n)).join('; ')", `DOM.getOuterHTML {"nodeId":"$title"}`)
	}
	stylesLike(t, "shorthands", map[string]string{"/": `<!doctype html><title>t</title><style>
#round { border-radius: 10px 20px / 5px; corner-shape: bevel squircle }
#ruled { column-rule: 2px solid red; row-rule: 2px solid red }
#apart { column-rule: 2px solid red; row-rule: 3px dotted blue; rule-break: none }
#inset { rule-inset: 2px 3px / 4px; row-rule-inset-start: 1px }
#timed { timeline-trigger: --a view() entry 10% exit 90% / contain }
#times { timeline-trigger: --a, --b scroll() cover / auto, --c entry 10% / exit 20% normal }
#sided { border-radius: 1px 2px 3px 4px; corner-top-shape: scoop; row-rule-inset-junction: 5px overlap-join; timeline-trigger-active-range: entry 10% entry 100% }
#marked { marker: url(#m) }
#marks { marker-start: url(#m); marker-end: none }
</style><div id=plain></div><div id=round></div><div id=ruled></div><div id=apart></div><div id=inset></div><div id=timed></div><div id=marked></div><div id=marks></div><div id=times></div><div id=sided></div>`}, steps...)
}

// TestComputedDelays: interest-delay and the older name of mask-composite when computed.
func TestComputedDelays(t *testing.T) {
	steps := []string{}
	for _, id := range []string{"plain", "one", "two", "late", "old", "olds", "new"} {
		steps = append(steps, "run document.title = ['interest-delay', 'interest-delay-start', 'interest-delay-end', '-webkit-mask-composite', 'mask-composite'].map((n) => n + ': ' + getComputedStyle(document.getElementById('"+id+"')).getPropertyValue(n)).join('; ')", `DOM.getOuterHTML {"nodeId":"$title"}`)
	}
	steps = append(steps, "run document.title = `add subtract intersect exclude source-over source-in source-out source-atop destination-over destination-in destination-out destination-atop xor clear copy`.split(` `).map((w) => { const s = document.getElementById(`plain`).style, one = []; s.cssText = (/^(add|subtract|intersect|exclude)$/.test(w) ? `` : `-webkit-`) + `mask-composite: ` + w; one.push(s.cssText, getComputedStyle(document.getElementById(`plain`)).maskComposite); return w + `: ` + one.join(`, `) }).join(` | `)", `DOM.getOuterHTML {"nodeId":"$title"}`)
	stylesLike(t, "delays", map[string]string{"/": `<!doctype html><title>t</title><style>
#one { interest-delay: 200ms }
#two { interest-delay: 1s normal }
#late { interest-delay-end: 2s }
#old { -webkit-mask-composite: xor }
#olds { -webkit-mask-composite: source-in, source-over }
#new { mask-composite: subtract }
</style><div id=plain></div><div id=one></div><div id=two></div><div id=late></div><div id=old></div><div id=olds></div><div id=new></div>`}, steps...)
}
