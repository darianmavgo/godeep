package devtools

import "testing"

// TestUndoStyles has what the client changed in styles taken back, and done again.
func TestUndoStyles(t *testing.T) {
	stylesLike(t, "undostyles", map[string]string{"/": `<!DOCTYPE html><title>t</title><body><style>#a { color: red; margin: 1px }
@media screen { p { top: 0 } }</style><div id=a style="left: 1px">x</div>`},
		`CSS.enable`,
		`DOM.markUndoableState`,
		`CSS.setStyleTexts {"edits":[{"styleSheetId":"S0:44","range":{"startLine":0,"startColumn":4,"endLine":0,"endColumn":29},"text":" /* color: red; */ margin: 1px "}]}`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		`DOM.undo`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		`DOM.redo`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		`DOM.undo`,
		// Many edits of one style in a row are one, as when a color is dragged.
		`DOM.markUndoableState`,
		`CSS.setStyleTexts {"edits":[{"styleSheetId":"S0:44","range":{"startLine":0,"startColumn":4,"endLine":0,"endColumn":29},"text":"color: blue"}]}`,
		`CSS.setStyleTexts {"edits":[{"styleSheetId":"S0:44","range":{"startLine":0,"startColumn":4,"endLine":0,"endColumn":15},"text":"color: lime; top: 0"}]}`,
		`DOM.undo`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		`DOM.redo`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		`DOM.undo`,
		// The selector, the condition, and a new rule.
		`DOM.markUndoableState`,
		`CSS.setRuleSelector {"styleSheetId":"S0:44","range":{"startLine":0,"startColumn":0,"endLine":0,"endColumn":2},"selector":"div"}`,
		`DOM.markUndoableState`,
		`CSS.setMediaText {"styleSheetId":"S0:44","range":{"startLine":1,"startColumn":7,"endLine":1,"endColumn":13},"text":"print"}`,
		`DOM.markUndoableState`,
		`CSS.addRule {"styleSheetId":"S0:44","ruleText":"b { top: 1px }","location":{"startLine":0,"startColumn":0,"endLine":0,"endColumn":0}}`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		`DOM.undo`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		`DOM.undo`,
		`DOM.undo`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		`DOM.redo`,
		`DOM.redo`,
		`DOM.redo`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		// The whole text.
		`DOM.markUndoableState`,
		`CSS.setStyleSheetText {"styleSheetId":"S0:44","text":"i { top: 0 }"}`,
		`DOM.undo`,
		`CSS.getStyleSheetText {"styleSheetId":"S0:44"}`,
		// The element's own style.
		`DOM.markUndoableState`,
		`CSS.setEffectivePropertyValueForNode {"nodeId":"$#a","propertyName":"left","value":"5px"}`,
		`DOM.getOuterHTML {"nodeId":"$#a"}`,
		`DOM.undo`,
		`DOM.getOuterHTML {"nodeId":"$#a"}`,
		`DOM.redo`,
		`DOM.getOuterHTML {"nodeId":"$#a"}`,
	)
}
