package devtools

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// The panels find a node in a control again after a reload by its path, and the grids in
// a control by their style.
func TestInsideControlByPath(t *testing.T) {
	like(t, "insidecontrol", map[string]string{"/": `<!DOCTYPE html><html><head></head><body><span id=h></span><input type=text><details><summary>s</summary>c</details><meter value=1></meter><input type=date><script>h.attachShadow({mode:"open"}).innerHTML = "<input type='text'>"</script></body></html>`},
		`DOM.enable {}`, `DOM.getDocument {"depth": 1}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,1,INPUT,u,#document-fragment"}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,1,INPUT,a,#document-fragment"}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,1,INPUT,u,#document-fragment,0,DIV"}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,0,SPAN,u,#document-fragment"}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,0,SPAN,a,#document-fragment,0,INPUT,u,#document-fragment,0,DIV"}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,2,DETAILS,u,#document-fragment,0,SLOT"}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,4,INPUT,u,#document-fragment,0,DIV"}`,
		`DOM.getNodesForSubtreeByStyle {"nodeId": 1, "computedStyles": [{"name": "display", "value": "grid"}]}`,
		`DOM.getNodesForSubtreeByStyle {"nodeId": 1, "pierce": true, "computedStyles": [{"name": "display", "value": "grid"}, {"name": "display", "value": "inline-grid"}]}`)
}

// A page's rules for something in a control are found through the control.
func TestInsideControlRules(t *testing.T) {
	c := newTalker(t, newTab(t, site(t, map[string]string{"/": `<!DOCTYPE html><style>details::details-content{color:red} p, input::-webkit-datetime-edit{color:blue} input{&::-webkit-datetime-edit{color:lime}} input::-webkit-other{color:tan} input::unknown{color:teal}</style><details><summary>s</summary>c</details><input type=date>`})+"/"))
	c.must("DOM.enable", `{}`)
	c.must("CSS.enable", `{}`)
	c.ask("DOM.getDocument", `{"depth": 1}`)
	id := regexp.MustCompile(`"nodeId":(\d+)\}`)
	text := regexp.MustCompile(`"cssText":"(color:[^"]*)"`)
	for path, want := range map[string]string{"0,DETAILS,u,#document-fragment,1,SLOT": "color:red", "1,INPUT,u,#document-fragment,0,DIV,0,DIV": "color:blue color:lime"} {
		m := id.FindStringSubmatch(c.ask("DOM.pushNodeByPathToFrontend", fmt.Sprintf(`{"path": "1,HTML,1,BODY,%s"}`, path)))
		if m == nil {
			t.Errorf("%s isn't found", path)
			continue
		}
		var got []string
		for _, m := range text.FindAllStringSubmatch(c.ask("CSS.getMatchedStylesForNode", `{"nodeId": `+m[1]+`}`), -1) {
			got = append(got, m[1])
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s: %q, want %q", path, s, want)
		}
	}
}
