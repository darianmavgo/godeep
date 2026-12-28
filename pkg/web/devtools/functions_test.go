package devtools

import "testing"

// A value that calls a function of the page is as good as one with a variable.
func TestStylesWithFunctions(t *testing.T) {
	stylesLike(t, "functions", map[string]string{"/": `<!DOCTYPE html><html><head><style>@function --f(--x){result:var(--x)} #a{color:--f(blue);margin:0 --f(1px);color:foo(1);color:rgb(1 2 3);nothing:--f(1);width:--f(1px) !important} #b{color:var(--q);width:calc(--f( 1px ) + 2px);--z:--f(1);color:--g(--f(1),var(--z));padding:--f()}</style></head><body><span id=a></span><span id=b style="color:--f(red)"></span></body></html>`},
		`CSS.enable {}`, `CSS.getInlineStylesForNode {"nodeId":7}`, `CSS.getInlineStylesForNode {"nodeId":8}`, `CSS.getMatchedStylesForNode {"nodeId":7}`, `CSS.getMatchedStylesForNode {"nodeId":8}`)
}
