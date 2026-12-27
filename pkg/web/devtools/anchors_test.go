package devtools

import "testing"

func TestAnchors(t *testing.T) {
	page := `<!DOCTYPE html><style>#a{anchor-name:--a}#b,#b2{anchor-name:--b, --both}#c{anchor-name:--both}
#abs{position:absolute;position-anchor:--a;top:anchor(bottom)}#area{position:fixed;position-anchor:--b;position-area:top}#none{position:absolute;top:0}
#late{position:absolute;anchor-name:--late}#in{position:relative}#inner{position:absolute;position-anchor:--a;left:anchor(right)}
#scope{anchor-scope:--s}.s{anchor-name:--s}#hid{display:none;anchor-name:--hid}#pop,#pop2{margin:0;left:anchor(left);position-area:bottom}</style><body>
<div id=a>a</div><div id=b>b</div><p>x <span id=b2>b2</span></p><div id=c>c</div><div id=hid></div>
<div id=abs>x</div><div id=area>y</div><div id=none>z</div><div id=late>l</div><div id=in><i id=ia class=s>i</i><div id=inner>n</div></div>
<div id=scope><b class=s id=s1>s</b><div id=ins style="position:absolute;position-anchor:--s;top:anchor(top)">q</div></div><b class=s id=s2>s2</b>
<button id=o popovertarget=pop>o</button><button id=o2 popovertarget=pop>o2</button><button id=cmd commandfor=pop command=show-popover>o3</button><div id=pop popover>pop</div><div id=pop2 popover>pop2</div><u id=inl>inline</u>`
	like(t, "anchors", map[string]string{"/": page},
		`DOM.getDocument {"depth": -1}`,
		`DOM.getAnchorElement NODE #abs`,
		`DOM.getAnchorElement NODE #abs {"anchorSpecifier": "--b"}`,
		`DOM.getAnchorElement NODE #abs {"anchorSpecifier": "--both"}`,
		`DOM.getAnchorElement NODE #abs {"anchorSpecifier": "--late"}`,
		`DOM.getAnchorElement NODE #abs {"anchorSpecifier": "--hid"}`,
		`DOM.getAnchorElement NODE #abs {"anchorSpecifier": "--nothing"}`,
		`DOM.getAnchorElement NODE #abs {"anchorSpecifier": "--s"}`,
		`DOM.getAnchorElement NODE #area`,
		`DOM.getAnchorElement NODE #none`,
		`DOM.getAnchorElement NODE #inner`,
		`DOM.getAnchorElement NODE #ins`,
		`DOM.getAnchorElement NODE #a`,
		`DOM.getAnchorElement NODE #a {"anchorSpecifier": "--b"}`,
		`DOM.getAnchorElement NODE #hid`,
		`DOM.getAnchorElement NODE #inl`,
		`DOM.getAnchorElement NODE #pop`,
		`DOM.getImplicitAnchorCandidates NODE #pop`,
		`DOM.getImplicitAnchorCandidates NODE #pop2`,
		`DOM.getImplicitAnchorCandidates NODE #a`,
		`DOM.forceShowPopover NODE #pop {"enable": true}`,
		`DOM.getAnchorElement NODE #pop`,
		`run pop2.showPopover({source: a}); 0`,
		`DOM.getAnchorElement NODE #pop2`,
	)
}
