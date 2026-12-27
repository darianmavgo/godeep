package devtools

import (
	"regexp"
	"strings"
	"testing"
)

func TestBoxes(t *testing.T) {
	like(t, "boxes", map[string]string{"/": `<!DOCTYPE html><style>
body { margin: 0; font: 16px/20px Arial }
#a { margin: 1px 2px 3px 4px; border: 5px solid; border-left-width: 7px; padding: 6px 8px 10px 12px; width: 100px; height: 50px }
#b { width: 80px; height: 40px; transform: rotate(90deg); margin: 10px }
#c { width: 60px; height: 30px; transform: translate(10px, 5px) scale(2); transform-origin: 0 0; padding: 3px }
#s { width: 100px; height: 60px; overflow: scroll; border: 2px solid }
#s div { height: 300px; width: 20px }
#i { border: 1px solid; padding: 2px 3px; margin: 5px 6px }
#none { display: none } #cont { display: contents }
#sized::before { content: ""; display: block; width: 30px; height: 7px; margin: 2px }
#box { box-sizing: border-box; width: 90.5px; height: 20.25px; padding: 5px }
iframe { border: 3px solid; padding: 4px; width: 200px; height: 100px; display: block }
#far { margin-top: 900px; height: 20px }
</style><div id=a></div><div id=b></div><div id=c></div><div id=s><div id=in></div></div>
<p id=p style="margin:0">one <span id=i>two</span></p><p style="margin:0"><b id=cont>three</b></p><div id=none></div><div id=sized></div><div id=box></div>
<img id=img width=40 height=30 style="padding:1px"><iframe srcdoc="<style>body{margin:0}</style><div id=q style='margin:10px;width:30px;height:20px'></div>"></iframe><div id=far tabindex=0></div>`},
		`DOM.getDocument {"depth": -1, "pierce": true}`,
		`DOM.querySelector {"nodeId": 1, "selector": "#a"}`,
		`DOM.getBoxModel {"nodeId": 1}`,
		`DOM.getContentQuads {"nodeId": 1}`,
		`BOX #a`, `BOX #b`, `BOX #c`, `BOX #s`, `BOX #in`, `BOX #i`, `BOX #none`, `BOX #cont`, `BOX #sized`, `BOX #sized::before`, `BOX #box`, `BOX #img`, `BOX iframe`, `BOX html`, `BOX body`, `BOX head`, `BOX #far`,
		`DOM.getNodeForLocation {"x": 20, "y": 20}`,
		`DOM.getNodeForLocation {"x": 5, "y": 100}`,
		`run scrollTo(0, 50)`,
		`BOX #a`,
		`DOM.getNodeForLocation {"x": 20, "y": 20}`,
		`DOM.scrollIntoViewIfNeeded NODE #far`,
		`BOX #far`,
		`DOM.focus NODE #far`,
		`DOM.focus NODE #a`,
		`DOM.scrollIntoViewIfNeeded NODE #none`,
		`DOM.getBoxModel {"nodeId": 9999}`,
		`DOM.getBoxModel {}`,
	)
}

func TestEdits(t *testing.T) {
	like(t, "edits", map[string]string{"/": `<!DOCTYPE html><title>t</title><body><div id=a class="x y" title=t>one<b>two</b></div><p id=p>text<i>i</i></p><ul id=u><li>1</li><li>2</li><li>3</li></ul><svg id=v viewBox="0 0 1 1"></svg><div id=h></div><!--c--><script>h.attachShadow({mode:'open'}).innerHTML='<em>e</em>'</script>`},
		`DOM.setAttributeValue {"nodeId": 3, "name": "a", "value": "b"}`,
		`DOM.undo`,
		`DOM.markUndoableState`,
		`DOM.getDocument {"depth": -1, "pierce": true}`,
		`DOM.setAttributeValue NODE #a {"name": "lang", "value": "en"}`,
		`DOM.setAttributeValue NODE #a {"name": "1bad ", "value": "en"}`,
		`DOM.setAttributesAsText NODE #a {"text": "class=\"z\" data-q=1", "name": "class"}`,
		`DOM.setAttributesAsText NODE #a {"text": "data-r=2", "name": "data-q"}`,
		`DOM.setAttributesAsText NODE #a {"text": "", "name": "data-r"}`,
		`DOM.setAttributesAsText NODE #a {"text": "a b=c"}`,
		`DOM.setAttributesAsText NODE #v {"text": "viewBox=\"0 0 2 2\" preserveAspectRatio=none", "name": "viewBox"}`,
		`DOM.removeAttribute NODE #a {"name": "title"}`,
		`DOM.getAttributes NODE #a`,
		`DOM.markUndoableState`,
		`DOM.setNodeName NODE #a {"name": "section"}`,
		`DOM.setNodeName NODE #a {"name": "no good"}`,
		`DOM.setNodeValue NODE #a {"value": "v"}`,
		`DOM.getOuterHTML NODE body`,
		`DOM.undo`,
		`DOM.getOuterHTML NODE body`,
		`DOM.redo`,
		`DOM.undo`,
		`DOM.undo`,
		`DOM.getOuterHTML NODE body`,
		`DOM.markUndoableState`,
		`DOM.setOuterHTML NODE #p {"outerHTML": "<p id=p class=n>text<i>j</i><u>k</u></p>"}`,
		`DOM.setOuterHTML NODE #u {"outerHTML": "<ul id=u><li>0</li><li>1</li><li>3</li></ul><hr>"}`,
		`DOM.setOuterHTML NODE #u {"outerHTML": "<ol><ul id=u><li>0</li><li>1</li><li>3</li></ul></ol>"}`,
		`DOM.setOuterHTML NODE hr {"outerHTML": ""}`,
		`DOM.getOuterHTML NODE body`,
		`DOM.undo`,
		`DOM.getOuterHTML NODE body`,
		`DOM.copyTo NODE #p {"targetNodeId": "#a"}`,
		`DOM.moveTo NODE #p {"targetNodeId": "#a", "insertBeforeNodeId": "b"}`,
		`DOM.moveTo NODE #a {"targetNodeId": "b"}`,
		`DOM.moveTo NODE #a {"targetNodeId": "body", "insertBeforeNodeId": "b"}`,
		`DOM.removeNode NODE #u`,
		`DOM.removeNode {"nodeId": 1}`,
		`DOM.removeNode {"nodeId": 999}`,
		`DOM.getOuterHTML NODE body`,
		`DOM.setOuterHTML NODE html {"outerHTML": "<html lang=en><head><title>t</title></head><body class=k><div id=a>x</div></body></html>"}`,
		`run document.body.offsetWidth`,
		`DOM.getOuterHTML NODE html`,
		`DOM.undo`,
		`DOM.getOuterHTML NODE html`,
	)
}

func TestSearch(t *testing.T) {
	page := `<!DOCTYPE html><body><div class="find me" title="Some Find">find it</div><finder></finder><p id=p>x<!--FIND--></p><a href="/find">y</a><div id=h></div><iframe srcdoc="<p id=q>find</p>"></iframe><script>h.attachShadow({mode:'open'}).innerHTML='<p class=find>s</p>'</script>`
	like(t, "search", map[string]string{"/": page},
		`DOM.performSearch {"query": "p"}`,
		`DOM.getDocument {}`,
		`FIND find`, `FIND  p `, `FIND .find`, `FIND <p`, `FIND <p>`, `FIND nder>`, `FIND "find"`, `FIND "find me"`, `FIND //p`, `FIND //@title`, `FIND //p[@id]/..`, `FIND //text()`, `FIND nothing at all`, `FIND p, a`, `FIND div#h`, `FIND `, `FIND count(//p)`,
		`DOM.getSearchResults {"searchId": "none", "fromIndex": 0, "toIndex": 1}`,
	)
}

func TestSmaller(t *testing.T) {
	like(t, "smaller", map[string]string{"/": `<!DOCTYPE html><style>dialog,[popover]{overflow:visible}#c{container-type:inline-size;container-name:one}#s{container-type:size;height:50px;container-name:two one}#red{color:rgb(255, 0, 0)}</style><body><button id=b popovertarget=p>x</button><button id=cmd commandfor=d command=show-modal>y</button><div id=p popover>pop</div><dialog id=d>dia</dialog><div id=c><div id=in><div id=s><i id=red>r</i></div></div></div><p id=n>`},
		`DOM.getDocument {"depth": -1, "pierce": true}`,
		`DOM.getTopLayerElements`,
		`DOM.getElementByRelation NODE #b {"relation": "PopoverTarget"}`,
		`DOM.getElementByRelation NODE #cmd {"relation": "CommandFor"}`,
		`DOM.getElementByRelation NODE #c {"relation": "PopoverTarget"}`,
		`DOM.getElementByRelation {"nodeId": 1, "relation": "CommandFor"}`,
		`run d.showModal()`,
		`DOM.getTopLayerElements`,
		`run d.close()`,
		`DOM.getTopLayerElements`,
		`DOM.forceShowPopover NODE #p {"enable": true}`,
		`DOM.forceShowPopover NODE #c {"enable": true}`,
		`run p.hidePopover()`,
		`DOM.getTopLayerElements`,
		`DOM.forceShowPopover NODE #p {"enable": false}`,
		`run 0`,
		`DOM.getTopLayerElements`,
		`DOM.getContainerForNode NODE #red`,
		`DOM.getContainerForNode NODE #red {"containerName": "one", "logicalAxes": "Inline"}`,
		`DOM.getContainerForNode NODE #s {"physicalAxes": "Horizontal"}`,
		`DOM.getContainerForNode NODE #s {"physicalAxes": "Vertical"}`,
		`DOM.getContainerForNode NODE #c {"containerName": "none"}`,
		`DOM.getNodesForSubtreeByStyle {"nodeId": 1, "computedStyles": [{"name": "color", "value": "rgb(255, 0, 0)"}, {"name": "container-type", "value": "size"}]}`,
		`DOM.setInspectedNode NODE #red`,
		`DOM.setFileInputFiles NODE #n {"files": []}`,
	)
}

func TestQuerying(t *testing.T) {
	page := `<!DOCTYPE html><style>#a{container:one/inline-size;width:300px}#b{container:two/size;height:80px}
@container (width > 100px){.w{color:red}}
@container (width > 900px){.no{color:red}}
@container one (width > 100px){.one{color:red} @media print{.print{color:red}} @media screen{.screen{color:red}}}
@container (height > 10px){.h{color:red}}
@container one (width > 1px){@container two (width > 1px){.both{color:red}}}
@container two (width > 900px), one (width > 1px){.list{color:red}}
@container (width > 1px){.part::before{content:"x"}}
.unit{width:10cqw}
</style><body><div id=a class=w><p class=w>w</p><p class=no>no</p><p class=print>p</p><p class=screen>s</p><p class=part>p</p><p class=unit>u</p><p class=list>l</p><p class=w style="display:none">hidden<b class=w>in it</b></p>
<div id=b><i class=w>w</i><i class=one>o</i><i class=h>h</i><i class=both>b</i><i class=list>l</i><i id=host class=w></i></div></div><p id=out class=w>out</p>
<script>host.attachShadow({mode:'open'}).innerHTML='<style>@container (width > 1px){b{color:red} :host{top:0} ::slotted(u){color:red}}</style><b>s</b><slot></slot>'; host.innerHTML='<u>slotted</u>'</script>`
	like(t, "querying", map[string]string{"/": page},
		`DOM.getDocument {"depth": -1, "pierce": true}`,
		`DOM.getQueryingDescendantsForContainer NODE #a`,
		`DOM.getQueryingDescendantsForContainer NODE #b`,
		`DOM.getQueryingDescendantsForContainer NODE #host`,
		`DOM.getQueryingDescendantsForContainer NODE #out`,
		`run a.setAttribute("style", "width:50px")`,
		`DOM.getQueryingDescendantsForContainer NODE #a`,
		`DOM.getQueryingDescendantsForContainer {"nodeId": 1}`,
		`DOM.getQueryingDescendantsForContainer {"nodeId": 999}`,
	)
}

func TestDetached(t *testing.T) {
	page := `<!DOCTYPE html><body><p id=p>in</p><div id=d class=x><b>one</b><i>two</i></div><script>
window.kept = d; d.remove(); window.made = document.createElement("section"); made.innerHTML = "<u>deep</u>"; window.deep = made.firstChild; made = null;
(() => { const gone = document.createElement("aside"); gone.textContent = "x"; })();
window.other = document.implementation.createHTMLDocument("t").body;</script>`
	like(t, "detached", map[string]string{"/": page},
		`DOM.enable`,
		`DOM.getDocument {"depth": 0}`,
		`DOM.getDetachedDomNodes`,
	)
}

// What scripts let go of is not in the next list, although the client was told of it.
func TestDetachedIsLetGo(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><body><script>window.a = document.createElement("div"); window.b = document.createElement("p")</script>`})+"/")
	o.settle(0)
	o.do("DOM.getDocument", `{}`)
	names := func() string {
		return strings.Join(regexp.MustCompile(`"nodeName":"[A-Z]+"`).FindAllString(strings.Join(o.do("DOM.getDetachedDomNodes", `{}`), ""), -1), " ")
	}
	if got := names(); got != `"nodeName":"DIV" "nodeName":"P"` {
		t.Errorf("first %s", got)
	}
	o.do("Runtime.evaluate", `{"expression":"a = null; 0"}`)
	for range 5 {
		if got := names(); got == `"nodeName":"P"` {
			return
		}
	}
	t.Errorf("then %s", names())
}
