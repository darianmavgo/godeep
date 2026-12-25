(()=>{const o=[];const t=(n,f)=>{try{const r=f();o.push(n+": "+(typeof r==="object"&&r?Object.prototype.toString.call(r):String(r)))}catch(e){o.push(n+": "+e.name+": "+e.message)}};
class F extends HTMLElement{static formAssociated=true;static observedAttributes=["disabled","form"];log=[];i=this.attachInternals();attributeChangedCallback(a,b,c){this.log.push(a+"="+c)}connectedCallback(){this.log.push("in")}disconnectedCallback(){this.log.push("out")}formAssociatedCallback(f){this.log.push("form "+(f&&f.id))}formDisabledCallback(d){this.log.push("off "+d)}formResetCallback(){this.log.push("reset")}}
class N extends HTMLElement{i=this.attachInternals()}
customElements.define("x-f",F);customElements.define("x-n",N);customElements.define("x-b",class extends HTMLDivElement{},{extends:"div"});
customElements.define("x-off",class extends HTMLElement{static disabledFeatures=["internals"]});
t("plain",()=>document.createElement("p").attachInternals());t("undefined",()=>document.createElement("x-u").attachInternals());
t("builtin",()=>document.createElement("div",{is:"x-b"}).attachInternals());t("off",()=>document.createElement("x-off").attachInternals());
const f=document.createElement("x-f"),n=document.createElement("x-n"),i=f.i;
t("twice",()=>f.attachInternals());
for(const k of ["form","willValidate","validity","validationMessage","labels","states","shadowRoot","role","ariaLabel","ariaOwnsElements"]){t("f."+k,()=>i[k]);t("n."+k,()=>n.i[k])}
for(const [k,...a] of [["setFormValue","a"],["setFormValue"],["setValidity"],["setValidity",{}],["setValidity",1],["setValidity",null],["setValidity",{badInput:true}],["setValidity",{badInput:true},"bad"],["setValidity",{badInput:1},"bad",document.body],["setValidity",{},"",null],["setValidity",{},"",f],["checkValidity"],["reportValidity"]]){t("f."+k+JSON.stringify(a.map(String)),()=>i[k](...a));t("n."+k,()=>n.i[k](...a))}
t("flags",()=>i.setValidity({badInput:true,valueMissing:true,tooLong:false},"a\r\nb"));t("text",()=>JSON.stringify(i.validationMessage));t("vm",()=>""+i.validity.valueMissing+i.validity.badInput+i.validity.valid+i.validity.tooLong);
t("same",()=>""+(i.validity===i.validity)+(i.states===i.states)+(i.labels===i.labels));
f.setAttribute("readonly","");t("readonly",()=>i.willValidate+i.validationMessage+i.checkValidity());f.removeAttribute("readonly");
t("role=",()=>{i.role="button";i.ariaLabel=5;i.ariaOwnsElements=[f];i.ariaActiveDescendantElement=f;return i.role+i.ariaLabel+i.ariaOwnsElements.length+Object.isFrozen(i.ariaOwnsElements)+(i.ariaActiveDescendantElement===f)+f.getAttribute("role")});
t("owns bad",()=>{i.ariaOwnsElements=[1]});t("owns bad2",()=>{i.ariaOwnsElements=1});t("active bad",()=>{i.ariaActiveDescendantElement=1});t("null",()=>{i.role=null;i.ariaLabel=undefined;return i.role+"|"+i.ariaLabel});
const s=i.states;t("add",()=>s.add("a"));t("has",()=>s.has("a")+""+s.size);t("add0",()=>s.add());t("del",()=>s.delete("b"));t("each",()=>{const l=[];s.forEach((a,b,c)=>l.push(a+b+(c===s)));return l.join()});t("entries",()=>JSON.stringify([...s.entries()])+Object.prototype.toString.call(s.values()));
t("illegal",()=>new CustomStateSet());t("illegal2",()=>new ElementInternals());t("keys",()=>Object.getOwnPropertyNames(CustomStateSet.prototype).join());t("names",()=>[s.values.name,s.keys===s.values,s[Symbol.iterator]===s.values].join());
t("protonames",()=>Object.getOwnPropertyNames(ElementInternals.prototype).sort().join());
document.body.innerHTML="<form id=q><fieldset id=s><label id=l>a<x-f name=n id=x></x-f></label></fieldset><input name=z value=1></form><form id=r></form>";
const x=document.getElementById("x"),q=document.getElementById("q"),S=document.getElementById("s"),L=[()=>S.disabled=true,()=>x.setAttribute("disabled",""),()=>S.disabled=false,()=>x.removeAttribute("disabled"),()=>x.setAttribute("form","r"),()=>x.setAttribute("form","no"),()=>x.removeAttribute("form"),()=>document.getElementById("r").append(x),()=>S.append(x),()=>{S.disabled=true;x.remove()},()=>S.append(x),()=>{S.disabled=false;q.reset()},()=>x.setAttribute("disabled","2"),()=>x.toggleAttribute("disabled")];
o.push(x.log.join());L.forEach((g,k)=>{x.log.length=0;g();o.push(k+" "+x.log.join())});
document.getElementById("l").append(x);t("label",()=>x.i.labels.length+" "+(document.getElementById("l").control===x));
const d=()=>JSON.stringify([...new FormData(q)].map(e=>[e[0],e[1] instanceof File?e[1].name:e[1]]));o.push(d());x.i.setFormValue("v");o.push(d());const fd=new FormData();fd.append("k1","1");fd.append("k2",new File(["a"],"n.txt"));x.i.setFormValue(fd);fd.append("k3","3");o.push(d());x.i.setFormValue(null);o.push(d());x.removeAttribute("name");x.i.setFormValue("w");o.push(d());x.i.setFormValue(new File([],"y"));x.setAttribute("name","u");o.push(d());
x.i.setValidity({customError:true},"no");o.push(q.checkValidity()+""+q.matches(":invalid")+x.matches(":invalid")+q.elements.length+(q.elements.u===x)+(q.u===x));
x.tabIndex=0;x.focus();o.push(document.activeElement===x);x.setAttribute("disabled","");x.blur();x.focus();o.push(document.activeElement===x);let c=0;x.onclick=()=>c++;x.click();o.push(c);
return o.join("\n").replace(/;/g,"")})()
