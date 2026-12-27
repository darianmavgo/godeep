package content

import (
	"strings"
	"testing"
)

// What the browser's own style sheet makes of elements, as measured in Chromium 162.
func TestBrowserSheet(t *testing.T) {
	p := pressPage(t, `<body style="width: 600px"><table rules=all id=rules><tr><td>x</table><iframe id=frame></iframe><hr id=hr><marquee id=m>x</marquee><a href=x id=a>x</a><xmp id=xmp>x</xmp><embed id=embed>
<div hidden=until-found id=until>x</div><input type=file id=file><input type=button id=button><input type=range id=range><input type=search id=search><input type=hidden id=hide><select multiple id=list><optgroup label=Group id=group><option id=one>x</optgroup></select>
<dir><ul id=ul><li>x</ul></dir><table align=right><tr align=right><th id=th>x</table><fieldset id=set>x</fieldset><bdo id=bdo>x</bdo>`)
	for expr, want := range map[string]string{
		"rules.borderTopStyle": "hidden", "frame.borderTopColor": "rgb(0, 0, 0)", "frame.overflowX": "clip", "frame.overflowClipMargin": "content-box",
		"hr.borderTopColor": "rgb(128, 128, 128)", "hr.overflowX": "hidden", "m.display": "inline-block", "a.color": "rgb(0, 0, 238)", "a.cursor": "pointer",
		"xmp.fontFamily": "monospace", "xmp.display": "block", "embed.overflowX": "clip", "until.contentVisibility": "hidden", "until.display": "block",
		"file.appearance": "none", "file.textOverflow": "ellipsis", "button.userSelect": "none", "range.color": "rgb(16, 16, 16)",
		"search.boxSizing": "border-box", "hide.borderTopWidth": "0px", "list.verticalAlign": "text-bottom", "group.fontWeight": "700", "group.height": "34px",
		"one.paddingLeft": "20px", "one.fontWeight": "400", "ul.marginTop": "0px", "ul.listStyleType": "circle", "set.minWidth": "min-content", "bdo.unicodeBidi": "isolate-override",
	} {
		id, prop, _ := strings.Cut(expr, ".")
		if got := eval(t, p, `getComputedStyle(document.getElementById("`+id+`")).`+prop); got != want {
			t.Errorf("%s: %s, not %s", expr, got, want)
		}
	}
}
