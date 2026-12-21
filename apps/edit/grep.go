package edit

import (
	"bytes"
	"context"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxSearchFileSize skips files larger than 512 KB during project-wide search.
	MaxSearchFileSize = 512 * 1024
	// MaxSearchMatches caps project-wide search results for instant responsiveness.
	MaxSearchMatches = 200
)

// GrepMatch represents one matching line from a project-wide search.
type GrepMatch struct {
	Path      string // full VFS file path
	Line      int    // 1-based line number
	Col       int    // 1-based rune column of the first match on Line
	StartRune int    // 0-based rune offset of match start in normalized text
	EndRune   int    // 0-based rune offset of match end in normalized text
	Snippet   string // trimmed line text
}

var skipSearchDirs = map[string]bool{
	".git":         true,
	"bin":          true,
	"vendor":       true,
	"node_modules": true,
}

var skipBinaryExts = map[string]bool{
	".a":      true,
	".bin":    true,
	".bmp":    true,
	".db":     true,
	".dll":    true,
	".dylib":  true,
	".elf":    true,
	".exe":    true,
	".gif":    true,
	".gz":     true,
	".ico":    true,
	".img":    true,
	".jpeg":   true,
	".jpg":    true,
	".o":      true,
	".otf":    true,
	".pdf":    true,
	".png":    true,
	".so":     true,
	".sqlite": true,
	".tar":    true,
	".ttf":    true,
	".wasm":   true,
	".webp":   true,
	".woff":   true,
	".woff2":  true,
	".zip":    true,
}

// ShouldSkipSearchPath reports whether p resides inside an excluded directory
// (.git, bin, vendor, node_modules) or has a known binary file extension.
func ShouldSkipSearchPath(p string) bool {
	norm := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if skipSearchDirs[seg] {
			return true
		}
	}
	ext := strings.ToLower(path.Ext(norm))
	return skipBinaryExts[ext]
}

// IsBinaryData reports whether data appears to be binary (contains a NUL byte
// in its first 8 KB).
func IsBinaryData(data []byte) bool {
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	return bytes.IndexByte(sample, 0) >= 0
}

// SearchFiles searches query across files using readFile, skipping excluded
// directories, binary files, and files larger than MaxSearchFileSize. It stops
// promptly when ctx is cancelled or maxMatches is reached.
func SearchFiles(ctx context.Context, files []string, readFile func(string) ([]byte, error), query string, caseSensitive bool, maxMatches int) (matches []GrepMatch, truncated bool) {
	if query == "" || readFile == nil || len(files) == 0 {
		return nil, false
	}
	if maxMatches <= 0 {
		maxMatches = MaxSearchMatches
	}
	qRunes := []rune(query)
	if !caseSensitive {
		for i, r := range qRunes {
			qRunes[i] = unicode.ToLower(r)
		}
	}
	qLower := string(qRunes)

	for _, fp := range files {
		if ctx != nil && ctx.Err() != nil {
			return matches, truncated
		}
		if ShouldSkipSearchPath(fp) {
			continue
		}
		data, err := readFile(fp)
		if err != nil || len(data) == 0 || len(data) > MaxSearchFileSize {
			continue
		}
		if IsBinaryData(data) {
			continue
		}
		content := strings.ReplaceAll(string(data), "\r\n", "\n")

		// Fast whole-file pre-check before line splitting.
		if caseSensitive {
			if !strings.Contains(content, query) {
				continue
			}
		} else {
			if !strings.Contains(strings.ToLower(content), qLower) {
				continue
			}
		}

		lineNum := 1
		lineStartRune := 0
		for _, line := range strings.Split(content, "\n") {
			if ctx != nil && ctx.Err() != nil {
				return matches, truncated
			}
			col := findFirstRuneMatch(line, qRunes, caseSensitive)
			if col >= 0 {
				matches = append(matches, GrepMatch{
					Path:      fp,
					Line:      lineNum,
					Col:       col + 1,
					StartRune: lineStartRune + col,
					EndRune:   lineStartRune + col + len(qRunes),
					Snippet:   trimSnippet(line, 120),
				})
				if len(matches) >= maxMatches {
					return matches, true
				}
			}
			lineStartRune += utf8.RuneCountInString(line) + 1 // +1 for '\n'
			lineNum++
		}
	}
	return matches, false
}

func findFirstRuneMatch(line string, qRunes []rune, caseSensitive bool) int {
	lRunes := []rune(line)
	qLen := len(qRunes)
	if qLen == 0 || qLen > len(lRunes) {
		return -1
	}
	for i := 0; i <= len(lRunes)-qLen; i++ {
		matched := true
		for j := 0; j < qLen; j++ {
			lr := lRunes[i+j]
			if !caseSensitive {
				lr = unicode.ToLower(lr)
			}
			if lr != qRunes[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

func trimSnippet(line string, maxRunes int) string {
	s := strings.TrimSpace(strings.ReplaceAll(line, "\t", "  "))
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes-1]) + "…"
}
