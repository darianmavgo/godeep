package devtools

import "testing"

// Form fields made by the page hear that they have left their form when all of a part of
// it is replaced.
func TestFieldsThatLeave(t *testing.T) {
	like(t, "leftfields", map[string]string{"/": `<!DOCTYPE html><form id=f><fieldset id=s disabled><p id=p><x-field id=a></x-field></p></fieldset><div id=d><x-field id=b></x-field></div><div id=e><x-field id=c></x-field></div></form><script>
const said = []
addEventListener("error", (e) => said.push(e.message))
customElements.define("x-field", class extends HTMLElement {
	static formAssociated = true
	formAssociatedCallback(f) { said.push(this.id + " form " + (f && f.id)) }
	formDisabledCallback(off) { said.push(this.id + " off " + off) }
	disconnectedCallback() { said.push(this.id + " left") }
})
said.push("|"); p.innerHTML = ""
said.push("|"); d.textContent = "x"
said.push("|"); const c = document.getElementById("c"); e.replaceChildren()
said.push("|"); f.append(c); f.innerHTML = ""
</script>`},
		"run setTimeout(() => {}, 50)", `Runtime.evaluate {"expression":"said.join(', ')"}`)
}
