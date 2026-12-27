const log=[];
class F extends HTMLElement{static formAssociated=true;constructor(){super();this.attachInternals()}
formAssociatedCallback(f){log.push(this.id+" form "+(f&&f.id))} formDisabledCallback(d){log.push(this.id+" off "+d)}}
customElements.define("x-f",F);
const el=(h)=>{const t=document.createElement("template");t.innerHTML=h;return document.importNode(t.content,true)};
const step=(n,f)=>{f();log.push("-- "+n)};
const b=document.body,$=(i)=>document.getElementById(i);
step("fragment with fields",()=>b.append(el("<form id=q><x-f id=a></x-f></form><x-f id=b form=late></x-f><x-f id=c></x-f>")));
step("named form in a fragment",()=>b.append(el("<p>1</p><form id=late></form>")));
step("named form goes",()=>$("late").remove());
step("named form in an element",()=>{const d=document.createElement("div");d.innerHTML="<form id=late></form>";b.append(d)});
step("disabled fieldset",()=>b.append(el("<fieldset id=s disabled><legend id=l1><x-f id=d></x-f></legend><x-f id=e></x-f></fieldset>")));
step("legend before it, in a fragment",()=>$("s").prepend(el("<legend id=l0><x-f id=f></x-f></legend>")));
step("replace by a fragment",()=>$("s").replaceChild(el("<b></b><x-f id=g></x-f>"),$("l0")));
step("legend as an element",()=>{const l=document.createElement("legend");l.id="l3";$("s").prepend(l)});
step("form attribute while away",()=>{const a=$("c");a.remove();a.setAttribute("form","late");b.append(a)});
step("form attribute as a node",()=>{const n=document.createAttribute("form");n.value="q";$("e").setAttributeNode(n)});
step("id of the form",()=>{$("q").id="q2"});
step("id back by a fragment",()=>b.append(el("<i></i><form id=q></form>")));
step("moved with others",()=>{const f=document.createDocumentFragment();f.append($("d"),$("g"));$("s").append(f)});
step("nested fragment, not in the page",()=>{const f=el("<fieldset disabled></fieldset>");f.firstChild.append(el("<div><x-f id=h></x-f></div>"));f.firstChild.append(el("<div><x-f id=i></x-f></div>"));b.append(f)});
log.join("\n");
