package edit

import (
	"path"
	"slices"
	"strings"
	"unicode"
)

// FuzzyResult is a file path ranked by FuzzyFilter.
type FuzzyResult struct {
	Path  string
	Score int
}

// FuzzyFilter ranks paths matching query (case-insensitive subsequence) in
// descending score order. An empty query returns all paths sorted
// lexicographically.
func FuzzyFilter(paths []string, query string) []FuzzyResult {
	q := strings.TrimSpace(query)
	if q == "" {
		sorted := slices.Clone(paths)
		slices.Sort(sorted)
		out := make([]FuzzyResult, len(sorted))
		for i, p := range sorted {
			out[i] = FuzzyResult{Path: p, Score: 0}
		}
		return out
	}

	qRunes := []rune(strings.ToLower(q))
	var out []FuzzyResult
	for _, p := range paths {
		if score, ok := fuzzyScore(p, qRunes); ok {
			out = append(out, FuzzyResult{Path: p, Score: score})
		}
	}
	slices.SortFunc(out, func(a, b FuzzyResult) int {
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out
}

func fuzzyScore(candidate string, qRunes []rune) (int, bool) {
	fullScore, ok := matchSubseq(candidate, qRunes)
	if !ok {
		return 0, false
	}
	base := path.Base(candidate)
	if baseScore, baseOK := matchSubseq(base, qRunes); baseOK {
		// Reward basename matches strongly so typing "editgio" surfaces editgio.go first.
		bonus := baseScore + 25
		if strings.HasPrefix(strings.ToLower(base), string(qRunes)) {
			bonus += 30
		}
		if bonus > fullScore {
			fullScore = bonus
		}
	}
	// Mild length tie-breaker favoring shorter paths.
	return fullScore - len(candidate)/4, true
}

func matchSubseq(s string, qRunes []rune) (int, bool) {
	if len(qRunes) == 0 {
		return 0, true
	}
	cRunes := []rune(s)
	qi := 0
	score := 0
	prevMatch := -2

	for ci, cr := range cRunes {
		if unicode.ToLower(cr) != qRunes[qi] {
			continue
		}
		score += 10
		if ci == prevMatch+1 {
			score += 12 // consecutive characters
		}
		if ci == 0 || isWordSep(cRunes[ci-1]) {
			score += 15 // start of path/word segment
		} else if unicode.IsUpper(cr) && unicode.IsLower(cRunes[ci-1]) {
			score += 10 // camelCase boundary
		}
		prevMatch = ci
		qi++
		if qi == len(qRunes) {
			return score, true
		}
	}
	return 0, false
}

func isWordSep(r rune) bool {
	return r == '/' || r == '\\' || r == '_' || r == '-' || r == '.' || r == ' '
}
