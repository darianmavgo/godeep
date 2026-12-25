package content

import "testing"

// TestAriaElements is about the properties that hold elements for attributes
// that name them by id, as Element::GetElementAttribute has it in Chromium 162.
func TestAriaElements(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><div id=l aria-labelledby=" a  b x a" aria-activedescendant=b></div><p id=a></p><p id=b></p><div id=h></div><button id=k popovertarget=a>`)
	evals(t, p, [][2]string{
		{`l.ariaLabelledByElements.map((e) => e.id).join() + " " + Object.isFrozen(l.ariaLabelledByElements) + (l.ariaLabelledByElements === l.ariaLabelledByElements) + l.ariaActiveDescendantElement.id + l.ariaControlsElements + l.ariaDetailsElements`, "a,b,a truetruebnullnull"},
		{`l.ariaControlsElements = [b, a, b]; l.ariaActiveDescendantElement = a; l.ariaControlsElements.map((e) => e.id).join() + "[" + l.getAttribute("aria-controls") + "]" + l.ariaActiveDescendantElement.id + "[" + l.getAttribute("aria-activedescendant") + "]"`, "b,a[]a[]"},
		{`const a = l.ariaActiveDescendantElement; a.id = "c"; const o = [l.ariaActiveDescendantElement.id]; const s = h.attachShadow({ mode: "open" }); s.append(a); o.push(l.ariaActiveDescendantElement, l.ariaControlsElements.length); s.innerHTML = "<i></i>"; s.firstChild.ariaActiveDescendantElement = b; o.push(s.firstChild.ariaActiveDescendantElement.id); document.body.append(a); a.id = "a"; o.push(l.ariaActiveDescendantElement.id); o.join()`, "c,,1,b,a"},
		{`l.setAttribute("aria-controls", ""); const none = l.ariaControlsElements.length; l.ariaControlsElements = null; l.ariaActiveDescendantElement = undefined; none + " " + l.outerHTML`, `0 <div id="l" aria-labelledby=" a  b x a"></div>`},
		{`[() => { l.ariaControlsElements = 1; }, () => { l.ariaControlsElements = [1]; }, () => { l.ariaActiveDescendantElement = "a"; }].map((f) => { try { f(); } catch (e) { return e.name + ": " + e.message; } }).join("; ")`, "TypeError: Failed to set the 'ariaControlsElements' property on 'Element': The provided value cannot be converted to a sequence.; TypeError: Failed to set the 'ariaControlsElements' property on 'Element': Failed to convert value to 'Element'.; TypeError: Failed to set the 'ariaActiveDescendantElement' property on 'Element': Failed to convert value to 'Element'."},
		{`const d = document.createElement("div"); d.innerHTML = "<i id=q></i><b aria-details=q></b>"; k.popoverTargetElement.id + d.lastChild.ariaDetailsElements[0].id`, "aq"},
	})
}
