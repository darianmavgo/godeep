package edit

import (
	"path"
	"strings"
	"unicode"
)

// Lang identifies a syntax highlighting language supported by the Gio editor.
type Lang int

const (
	LangPlain Lang = iota
	LangGo
	LangMarkdown
	LangJSON
	LangSQL
)

// String returns a human-readable language label.
func (l Lang) String() string {
	switch l {
	case LangGo:
		return "Go"
	case LangMarkdown:
		return "Markdown"
	case LangJSON:
		return "JSON"
	case LangSQL:
		return "SQL"
	default:
		return "Plain"
	}
}

// DetectLang infers a language from filePath's extension.
func DetectLang(filePath string) Lang {
	switch strings.ToLower(path.Ext(strings.TrimSpace(filePath))) {
	case ".go":
		return LangGo
	case ".md", ".markdown", ".mkd":
		return LangMarkdown
	case ".json", ".jsonc":
		return LangJSON
	case ".sql":
		return LangSQL
	default:
		return LangPlain
	}
}

// TokenKind classifies a syntax-highlighted span within a single line.
type TokenKind int

const (
	TokPlain TokenKind = iota
	TokKeyword
	TokString
	TokComment
	TokNumber
	TokHeading
	TokKey
)

// Token is one contiguous span of a highlighted line.
type Token struct {
	Text string
	Kind TokenKind
}

var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true,
	"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
	"func": true, "go": true, "goto": true, "if": true, "import": true,
	"interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true,
	"true": true, "false": true, "nil": true, "iota": true, "error": true,
	"string": true, "int": true, "int64": true, "uint32": true, "uint64": true,
	"byte": true, "rune": true, "bool": true, "any": true, "float64": true,
}

var sqlKeywords = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "INSERT": true, "INTO": true,
	"VALUES": true, "UPDATE": true, "SET": true, "DELETE": true, "CREATE": true,
	"DROP": true, "ALTER": true, "TABLE": true, "INDEX": true, "VIEW": true,
	"IF": true, "NOT": true, "EXISTS": true, "PRIMARY": true, "KEY": true,
	"UNIQUE": true, "JOIN": true, "LEFT": true, "RIGHT": true, "INNER": true,
	"OUTER": true, "ON": true, "GROUP": true, "ORDER": true, "BY": true,
	"ASC": true, "DESC": true, "LIMIT": true, "OFFSET": true, "AS": true,
	"AND": true, "OR": true, "IN": true, "IS": true, "NULL": true,
	"LIKE": true, "ESCAPE": true, "DEFAULT": true, "CHECK": true, "WITHOUT": true,
	"ROWID": true, "AUTOINCREMENT": true, "INTEGER": true, "TEXT": true,
	"BLOB": true, "REAL": true, "COUNT": true, "DISTINCT": true, "PRAGMA": true,
}

// HighlightLine tokenizes a single source line for lang. The concatenation of
// the returned tokens always equals line exactly.
func HighlightLine(lang Lang, line string) []Token {
	if line == "" {
		return nil
	}
	switch lang {
	case LangGo:
		return highlightGo(line)
	case LangMarkdown:
		return highlightMarkdown(line)
	case LangJSON:
		return highlightJSON(line)
	case LangSQL:
		return highlightSQL(line)
	default:
		return []Token{{Text: line, Kind: TokPlain}}
	}
}

func appendTok(out []Token, kind TokenKind, text string) []Token {
	if text == "" {
		return out
	}
	if n := len(out); n > 0 && out[n-1].Kind == kind {
		out[n-1].Text += text
		return out
	}
	return append(out, Token{Text: text, Kind: kind})
}

func isIdentStart(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '_'
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || b >= '0' && b <= '9'
}

func scanQuoted(s string, i int, quote byte) int {
	j := i + 1
	for j < len(s) {
		if s[j] == '\\' && quote != '`' && j+1 < len(s) {
			j += 2
			continue
		}
		if s[j] == quote {
			return j + 1
		}
		j++
	}
	return len(s)
}

func scanNumber(s string, i int) int {
	j := i
	if s[j] == '0' && j+1 < len(s) && (s[j+1] == 'x' || s[j+1] == 'X') {
		j += 2
		for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || (s[j] >= 'a' && s[j] <= 'f') || (s[j] >= 'A' && s[j] <= 'F') || s[j] == '_') {
			j++
		}
		return j
	}
	for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.' || s[j] == '_') {
		j++
	}
	return j
}

func highlightGo(line string) []Token {
	var out []Token
	for i := 0; i < len(line); {
		if i+1 < len(line) && line[i] == '/' && line[i+1] == '/' {
			return appendTok(out, TokComment, line[i:])
		}
		if line[i] == '"' || line[i] == '`' || line[i] == '\'' {
			end := scanQuoted(line, i, line[i])
			out = appendTok(out, TokString, line[i:end])
			i = end
			continue
		}
		if line[i] >= '0' && line[i] <= '9' && (i == 0 || !isIdentPart(line[i-1])) {
			end := scanNumber(line, i)
			out = appendTok(out, TokNumber, line[i:end])
			i = end
			continue
		}
		if isIdentStart(line[i]) {
			j := i + 1
			for j < len(line) && isIdentPart(line[j]) {
				j++
			}
			word := line[i:j]
			if goKeywords[word] {
				out = appendTok(out, TokKeyword, word)
			} else {
				out = appendTok(out, TokPlain, word)
			}
			i = j
			continue
		}
		out = appendTok(out, TokPlain, line[i:i+1])
		i++
	}
	return out
}

func highlightMarkdown(line string) []Token {
	trimmed := strings.TrimLeft(line, " \t")
	lead := line[:len(line)-len(trimmed)]
	if strings.HasPrefix(trimmed, "#") {
		var out []Token
		out = appendTok(out, TokPlain, lead)
		return appendTok(out, TokHeading, trimmed)
	}
	if strings.HasPrefix(trimmed, "```") {
		var out []Token
		out = appendTok(out, TokPlain, lead)
		return appendTok(out, TokComment, trimmed)
	}
	if strings.HasPrefix(trimmed, ">") {
		var out []Token
		out = appendTok(out, TokPlain, lead)
		return appendTok(out, TokComment, trimmed)
	}
	var out []Token
	i := 0
	if lead != "" {
		out = appendTok(out, TokPlain, lead)
		i = len(lead)
	}
	if strings.HasPrefix(line[i:], "- ") || strings.HasPrefix(line[i:], "* ") {
		out = appendTok(out, TokKeyword, line[i:i+2])
		i += 2
	}
	for i < len(line) {
		if line[i] == '`' {
			end := scanQuoted(line, i, '`')
			out = appendTok(out, TokString, line[i:end])
			i = end
			continue
		}
		if i+1 < len(line) && line[i] == '*' && line[i+1] == '*' {
			if closeIdx := strings.Index(line[i+2:], "**"); closeIdx >= 0 {
				end := i + 2 + closeIdx + 2
				out = appendTok(out, TokKeyword, line[i:end])
				i = end
				continue
			}
		}
		out = appendTok(out, TokPlain, line[i:i+1])
		i++
	}
	return out
}

func highlightJSON(line string) []Token {
	var out []Token
	for i := 0; i < len(line); {
		if line[i] == '"' {
			end := scanQuoted(line, i, '"')
			rest := strings.TrimLeftFunc(line[end:], unicode.IsSpace)
			kind := TokString
			if strings.HasPrefix(rest, ":") {
				kind = TokKey
			}
			out = appendTok(out, kind, line[i:end])
			i = end
			continue
		}
		if (line[i] >= '0' && line[i] <= '9') || (line[i] == '-' && i+1 < len(line) && line[i+1] >= '0' && line[i+1] <= '9') {
			j := i
			if line[j] == '-' {
				j++
			}
			end := scanNumber(line, j)
			out = appendTok(out, TokNumber, line[i:end])
			i = end
			continue
		}
		if isIdentStart(line[i]) {
			j := i + 1
			for j < len(line) && isIdentPart(line[j]) {
				j++
			}
			w := line[i:j]
			if w == "true" || w == "false" || w == "null" {
				out = appendTok(out, TokKeyword, w)
			} else {
				out = appendTok(out, TokPlain, w)
			}
			i = j
			continue
		}
		out = appendTok(out, TokPlain, line[i:i+1])
		i++
	}
	return out
}

func highlightSQL(line string) []Token {
	var out []Token
	for i := 0; i < len(line); {
		if i+1 < len(line) && line[i] == '-' && line[i+1] == '-' {
			return appendTok(out, TokComment, line[i:])
		}
		if line[i] == '\'' || line[i] == '"' {
			end := scanQuoted(line, i, line[i])
			out = appendTok(out, TokString, line[i:end])
			i = end
			continue
		}
		if line[i] >= '0' && line[i] <= '9' && (i == 0 || !isIdentPart(line[i-1])) {
			end := scanNumber(line, i)
			out = appendTok(out, TokNumber, line[i:end])
			i = end
			continue
		}
		if isIdentStart(line[i]) {
			j := i + 1
			for j < len(line) && isIdentPart(line[j]) {
				j++
			}
			word := line[i:j]
			if sqlKeywords[strings.ToUpper(word)] {
				out = appendTok(out, TokKeyword, word)
			} else {
				out = appendTok(out, TokPlain, word)
			}
			i = j
			continue
		}
		out = appendTok(out, TokPlain, line[i:i+1])
		i++
	}
	return out
}
