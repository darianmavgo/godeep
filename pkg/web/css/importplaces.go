package css

import (
	"strings"
	"unicode/utf16"
)

// ImportPlaces are where the rules head of text (ImportHead) begin: lines and columns from
// 1 on, the latter in UTF-16.
func ImportPlaces(text string, head []string) [][2]int {
	places := make([][2]int, len(head))
	at, line, start := 0, 1, 0
	for i, rule := range head {
		places[i] = [2]int{1, 1}
		for at < len(text) {
			if strings.HasPrefix(text[at:], "/*") {
				end := strings.Index(text[at+2:], "*/")
				if end < 0 {
					return places
				}
				for end += at + 4; at < end; at++ {
					if text[at] == '\n' {
						line, start = line+1, at+1
					}
				}
				continue
			}
			if text[at] == '@' && startsRule(text[at:], rule) {
				places[i] = [2]int{line, len(utf16.Encode([]rune(text[start:at]))) + 1}
				at++
				break
			}
			if text[at] == '\n' {
				line, start = line+1, at+1
			}
			at++
		}
	}
	return places
}

// startsRule reports whether text begins with rule once its comments are out.
func startsRule(text, rule string) bool {
	if strings.HasPrefix(text, rule) {
		return true
	}
	end := strings.IndexAny(rule, ";{")
	if end < 0 {
		end = len(rule)
	}
	return strings.Contains(text, "/*") && strings.HasPrefix(stripComments(text[:min(len(text), 4*len(rule)+4096)]), rule[:end])
}
