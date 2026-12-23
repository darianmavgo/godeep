package content

import (
	"strings"
	"testing"
)

// When custom elements are made, and what they hear of. The results are the
// HTML standard's.
func TestCustomElementLife(t *testing.T) {
	const define = `const L=[];let reads=0;
class X extends HTMLElement{
 static get observedAttributes(){reads++;return["a"]}
 constructor(){super();L.push("new "+this.id)}
 connectedCallback(){L.push("in "+this.id)}
 disconnectedCallback(){L.push("out "+this.id)}
 attributeChangedCallback(n,o,v){L.push(n+" "+o+">"+v)}}
`
	for _, c := range []struct{ name, script, want string }{
		{"a template's content is inert until it is imported", `
customElements.define("x-x",X);
const t=document.createElement("template");t.innerHTML="<x-x id=1></x-x>";
L.push(t.content.ownerDocument===document,t.content.firstChild instanceof X);
const c=document.importNode(t.content,true);L.push(c.firstChild instanceof X);document.body.append(c);`,
			"false,false,new 1,true,in 1"},
		{"shadow trees", `
customElements.define("x-x",X);
const h=document.createElement("div"),s=h.attachShadow({mode:"open"});
s.innerHTML="<p><x-x id=1></x-x></p>";const x=s.querySelector("x-x");
L.push(x.isConnected);document.body.append(h);L.push(x.isConnected,x.getRootNode()===s,x.getRootNode({composed:true})===document);
h.remove();L.push(x.isConnected);`,
			"false,new 1,in 1,true,true,true,out 1,false"},
		{"observedAttributes is read once", `
customElements.define("x-x",X);const x=document.createElement("x-x");
x.setAttribute("a",1);x.setAttribute("b",1);x.setAttribute("a",2);x.removeAttribute("a");L.push(reads);`,
			"new ,a null>1,a 1>2,a 2>null,1"},
		{"elements that are there first", `
document.body.innerHTML="<x-x id=1 a=5></x-x>";customElements.define("x-x",X);
document.body.innerHTML="";`,
			"new 1,a null>5,in 1,out 1"},
	} {
		p := scripted(t, "<!doctype html><body><script>"+define+c.script+"</script>")
		if got, err := p.EvalConsole(`L.join()`); err != nil || strings.Trim(got, `"`) != c.want {
			t.Errorf("%s:\ngot  %v (%v)\nwant %s", c.name, got, err, c.want)
		}
	}
}

// An event attribute runs once per event, before the listeners, also when it
// is set while the event is on its way down.
func TestEventAttributeOrder(t *testing.T) {
	p := scripted(t, `<!doctype html><body><div id=a onclick="L.push('a attr')"><p id=b></p></div><script>
const L=[],a=document.getElementById("a"),b=document.getElementById("b");
a.addEventListener("click",()=>{L.push("a down");b.setAttribute("onclick","L.push('b attr')")},true);
a.addEventListener("click",()=>L.push("a up"));
b.click();
</script>`)
	const want = "a down,b attr,a attr,a up"
	if got, err := p.EvalConsole(`L.join()`); err != nil || strings.Trim(got, `"`) != want {
		t.Errorf("got %v (%v), want %s", got, err, want)
	}
}
