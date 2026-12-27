package devtools

import (
	"fmt"
	"testing"
)

const uaTree = `DOM.getDocument {"depth": -1, "pierce": true}`

// What the browser's own controls are made of, for "Show user agent shadow DOM".
func TestUserAgentShadow(t *testing.T) {
	like(t, "uashadow", map[string]string{"/": `<!DOCTYPE html><body><input id=a value=hi><input id=b placeholder=type><input id=c type=checkbox><input id=d type=range><input id=e type=number value=3><input id=f type=date><input id=g type=color><input id=h type=file><input id=i type=submit><input id=j type=button value=Go><input id=k type=search value=x><input id=l type=password value=x><textarea id=m>some
text</textarea><select id=n><option>One<option>Two</select><details id=o><summary>S</summary>in</details><progress id=p value=0.5></progress><meter id=q value=0.5></meter><img id=r alt=words src=/none.png><button id=s>x</button><fieldset id=u><legend>L</legend></fieldset><input id=v type=hidden>`}, uaTree)
	like(t, "uashadow2", map[string]string{"/": `<!DOCTYPE html><body><input id=a><input id=b placeholder=type value=v><input id=c type=radio><input id=d type=range value=20 disabled><input id=e type=number><input id=f type=date value=2024-02-03 min=2020-01-01><input id=g type=color value=#ff0000><input id=h type=file multiple><input id=i type=reset><input id=j type=button><input id=k type=search><input id=l type=email value=x><textarea id=m placeholder=hm></textarea><textarea id=n>a
</textarea><select id=o multiple><option selected>One<optgroup label=G><option label=L>Two</optgroup></select><details id=p open>in</details><progress id=q></progress><meter id=r value=0.1 low=0.3 high=0.6 optimum=1></meter><meter id=s value=0.4 low=0.3 high=0.6 optimum=1></meter><img id=t src=/none.png>`}, uaTree)
	like(t, "uashadow3", map[string]string{"/": `<!DOCTYPE html><body><input id=a type=time value=13:05><input id=b type=datetime-local><input id=c type=month><input id=d type=week><input id=f type=tel list=l><datalist id=l><option value=1></datalist><input id=g type=image alt=pic src=/none.png><input id=h type=number disabled><select id=i></select><select id=j size=3><option>One</select><marquee id=k>m</marquee><object id=l data=/none.png>o</object><progress id=m value=3 max=4></progress><input id=n type=button value=""><input id=o type=text value="  a  b"><input id=p type=password placeholder=p>`}, uaTree)
	like(t, "uashadow4", map[string]string{"/": `<!DOCTYPE html><body><input id=a><input id=b type=checkbox><progress id=c></progress><details id=d>in</details><select id=e><option>One<option>Two</select>`}, uaTree,
		`run a.value = "new"`, `run a.value = ""`, `run a.value = "x"`, `run d.open = true`, `run e.selectedIndex = 1`,
		"FIND div", `FIND div {"includeUserAgentShadowDOM":true}`,
		`DOM.setNodeValue {"nodeId": 9, "value": "x"}`,
		`DOM.setAttributeValue {"nodeId": 8, "name": "a", "value": "x"}`, `DOM.setAttributeValue {"nodeId": 7, "name": "a", "value": "x"}`,
		"DOM.disable", `run a.value = ""; a.placeholder = "p"; b.type = "range"; c.value = 0.25; d.open = false; d.prepend(document.createElement("summary")); e.multiple = true; document.body.append(document.createElement("textarea"))`, "DOM.enable", uaTree)
}

// Such a part can be measured, taken as an object and asked for its styles like any node,
// and nothing of it can be changed.
func TestUserAgentShadowParts(t *testing.T) {
	p := newProbe(t, `<!DOCTYPE html><input id=a value=hi><details>x</details>`)
	p.call("DOM.enable", "")
	p.call("CSS.enable", "")
	p.call("DOM.getDocument", `{"depth":-1,"pierce":true}`)
	id := dig(p.call("DOM.performSearch", `{"query":"hi","includeUserAgentShadowDOM":true}`), "searchId")
	l := p.call("DOM.getSearchResults", `{"searchId":"`+id.(string)+`","fromIndex":0,"toIndex":2}`)["nodeIds"].([]any)
	at := int(l[1].(float64))
	n := p.s.Nodes().Node(at)
	if n == nil || n.Text != "hi" || inUA(n) == nil || inUA(n).Get("id") != "a" {
		t.Fatalf("found %+v", n)
	}
	in := p.s.Nodes().Known(n.Parent)
	for _, m := range []string{"DOM.resolveNode", "DOM.describeNode", "DOM.getBoxModel", "CSS.getMatchedStylesForNode", "CSS.getComputedStyleForNode", "CSS.getInlineStylesForNode"} {
		t.Log(m, len(p.call(m, fmt.Sprintf(`{"nodeId":%d}`, in))))
	}
	if got := p.call("DOM.setAttributeValue", fmt.Sprintf(`{"nodeId":%d,"name":"a","value":"b"}`, in)); got["message"] != "Cannot edit elements from user-agent shadow trees" {
		t.Error(got)
	}
}
