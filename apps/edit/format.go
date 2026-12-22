package edit

import (
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"strings"
	"unicode/utf8"
)

// FormatGoSource formats Go source code using the pure-Go stdlib go/format.
// On syntax error it returns the error without modifying src.
func FormatGoSource(src string) (formatted string, changed bool, err error) {
	out, err := format.Source([]byte(src))
	if err != nil {
		return src, false, err
	}
	formatted = string(out)
	return formatted, formatted != src, nil
}

// CheckGoSource parses Go source code with go/parser and returns the 1-based
// line and column of the first syntax error, if any.
func CheckGoSource(filename, src string) (line, col int, err error) {
	fset := token.NewFileSet()
	_, err = parser.ParseFile(fset, filename, src, parser.AllErrors)
	if err == nil {
		return 0, 0, nil
	}
	if list, ok := err.(scanner.ErrorList); ok && len(list) > 0 {
		pos := list[0].Pos
		return pos.Line, pos.Column, list[0]
	}
	return 0, 0, err
}

// RuneOffsetForLineCol maps a 0-based (line, col) to the closest valid rune
// offset in text. Used to keep the cursor near its original position after
// gofmt reformats a buffer.
func RuneOffsetForLineCol(text string, targetLine, targetCol int) int {
	if targetLine < 0 {
		targetLine = 0
	}
	if targetCol < 0 {
		targetCol = 0
	}
	lines := strings.Split(text, "\n")
	if targetLine >= len(lines) {
		targetLine = len(lines) - 1
	}
	offset := 0
	for i := 0; i < targetLine; i++ {
		offset += utf8.RuneCountInString(lines[i]) + 1 // +1 for '\n'
	}
	lineLen := utf8.RuneCountInString(lines[targetLine])
	if targetCol > lineLen {
		targetCol = lineLen
	}
	return offset + targetCol
}
