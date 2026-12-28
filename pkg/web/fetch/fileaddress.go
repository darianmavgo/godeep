package fetch

import (
	"fmt"
	"runtime"
	"strings"
	"unicode/utf8"
)

// FileAddress is a file: address as Chromium writes it on this computer
// (url/url_parse_file.cc, url/url_canon_fileurl.cc): file://C:\a b.html is
// file:///C:/a%20b.html on Windows. Another address, or one whose host can't be one,
// stays as it is.
func FileAddress(raw string) string {
	if at, ok := fileAddress(raw, runtime.GOOS == "windows"); ok {
		return at
	}
	return raw
}

func isSlash(c byte) bool { return c == '/' || c == '\\' }

// isDrive reports whether s begins with a drive: C: or C|.
func isDrive(s string) bool {
	return len(s) > 1 && (s[0]|0x20 >= 'a' && s[0]|0x20 <= 'z') && (s[1] == ':' || s[1] == '|')
}

func fileAddress(raw string, drives bool) (string, bool) {
	s := strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' })
	if len(s) < 5 || !strings.EqualFold(s[:5], "file:") {
		return "", false
	}
	s = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(s[5:])
	s, part, hasPart := strings.Cut(s, "#")
	s, query, hasQuery := strings.Cut(s, "?")
	slashes := 0
	for slashes < len(s) && isSlash(s[slashes]) {
		slashes++
	}
	host, path := "", s[max(slashes-1, 0):]
	if drives && !isDrive(s[slashes:]) && slashes != 3 || !drives && slashes == 2 {
		host, path = s[slashes:], ""
		if n := strings.IndexAny(host, `/\`); n >= 0 {
			host, path = host[:n], host[n:]
		}
	}
	at, disk := driveOf(path)
	if disk != "" && strings.EqualFold(host, "localhost") {
		host = ""
	}
	if host != "" {
		name, err := HostName(host)
		if err != nil || strings.ContainsAny(name, " \"%:<>?@[]^`{|}") {
			return "", false
		}
		host = name
	}
	var b strings.Builder
	b.WriteString("file://" + host)
	if drives && disk != "" {
		b.WriteString("/" + strings.ToUpper(disk) + ":")
		path = path[at:]
	}
	if path != "" || disk == "" || !drives {
		b.WriteString(filePath(path))
	}
	if hasQuery {
		b.WriteByte('?')
		escape(&b, query, ` "<>'`)
	}
	if hasPart {
		b.WriteByte('#')
		escape(&b, part, " \"<>`")
	}
	return b.String(), true
}

// driveOf is the drive that path begins with, but for steps that lead nowhere, and where the
// rest begins.
func driveOf(path string) (rest int, letter string) {
	for i := range path {
		if isDrive(path[i:]) {
			if i > 0 && filePath(path[:i]) != "/" {
				return 0, ""
			}
			return i + 2, path[i : i+1]
		}
	}
	return 0, ""
}

// filePath is path with / for \, without the steps . and .., and escaped. Empty steps stay.
func filePath(path string) string {
	path = strings.TrimPrefix(strings.ReplaceAll(path, `\`, "/"), "/")
	var kept []string
	steps := strings.Split(path, "/")
	for i, step := range steps {
		last := i == len(steps)-1
		switch strings.ReplaceAll(strings.ToLower(step), "%2e", ".") {
		case ".":
		case "..":
			if len(kept) > 0 {
				kept = kept[:len(kept)-1]
			}
		default:
			kept = append(kept, step)
			continue
		}
		if last {
			kept = append(kept, "")
		}
	}
	var b strings.Builder
	b.WriteByte('/')
	escape(&b, strings.Join(kept, "/"), " \"<>^`{|}")
	return b.String()
}

// escape writes s with the letters of not, controls and all beyond ASCII escaped.
func escape(b *strings.Builder, s, not string) {
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if i++; c < ' ' || c == 0x7f || strings.IndexByte(not, c) >= 0 {
				fmt.Fprintf(b, "%%%02X", c)
			} else {
				b.WriteByte(c)
			}
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		for _, c := range []byte(string(r)) {
			fmt.Fprintf(b, "%%%02X", c)
		}
		i += n
	}
}
