package css

import "strings"

// keywords are the values of properties that only have words for values, each
// between two spaces: those that Chromium 149 takes.
var keywords = [propCount]string{
	propTextTransform:     " none uppercase lowercase capitalize math-auto ",
	propTextAlign:         " left right start end center justify match-parent -webkit-match-parent -webkit-left -webkit-right -webkit-center -webkit-auto -internal-center ",
	propTextAlignLast:     " auto left right start end center justify ",
	propVisibility:        " visible hidden collapse ",
	propOverflowX:         " auto visible hidden scroll clip overlay ",
	propOverflowY:         " auto visible hidden scroll clip overlay ",
	propFloat:             " none left right inline-start inline-end ",
	propClear:             " none left right inline-start inline-end both ",
	propBaselineSource:    " auto first last ",
	propLineBreak:         " auto loose normal strict anywhere after-white-space ",
	propWordBreak:         " normal break-all keep-all break-word auto-phrase ",
	propOverflowWrap:      " normal break-word anywhere ",
	propBoxSizing:         " border-box content-box ",
	propObjectFit:         " none fill contain cover scale-down ",
	propPointerEvents:     " none auto visible fill all stroke painted visiblepainted visiblefill visiblestroke bounding-box ",
	propListStylePosition: " inside outside ",
	propResize:            " none auto both horizontal vertical block inline ",
	propDirection:         " ltr rtl ",
	propBorderCollapse:    " collapse separate ",
	propTableLayout:       " auto fixed ",
	propCaptionSide:       " top bottom ",
	propEmptyCells:        " show hide ",
	propFieldSizing:       " fixed content ",
	propOldOrient:         " horizontal vertical inline-axis block-axis ",
	propOldDirection:      " normal reverse ",
	propOldPack:           " start end center justify ",
	propOldAlign:          " stretch start end center baseline ",
	propIsolation:         " auto isolate ",
}

// isKeyword reports whether val is a value of a property that is in keywords.
func isKeyword(id propID, val string) bool {
	val = strings.TrimSpace(val)
	return val != "" && strings.IndexByte(val, ' ') < 0 && strings.Contains(keywords[id], " "+strings.ToLower(val)+" ")
}

const cursorWords = " auto none default context-menu help pointer progress wait cell crosshair text vertical-text alias copy move no-drop not-allowed grab grabbing all-scroll" +
	" col-resize row-resize n-resize e-resize s-resize w-resize ne-resize nw-resize se-resize sw-resize ew-resize ns-resize nesw-resize nwse-resize zoom-in zoom-out "

// cursorWord is the word at the end of a value of cursor, "" if that is wrong.
func cursorWord(val string) string {
	val = strings.ToLower(strings.TrimSpace(val[strings.LastIndexByte(val, ',')+1:]))
	if val = strings.TrimPrefix(val, "-webkit-"); val == "" || strings.IndexByte(val, ' ') >= 0 || !strings.Contains(cursorWords, " "+val+" ") {
		return ""
	}
	return val
}
