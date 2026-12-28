package gomiumgio

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/darianmavgo/gomium/web/content"
)

// How the menu's search finds things, with the numbers of Chromium 162's
// FuzzyFinder (chrome/browser/ui/fuzzy_search/fuzzy_finder.cc) and the weights of
// kChroMenuSearch.
const (
	fuzzyMatch       = 16
	fuzzyFirst       = 16 // the first letter begins a word
	fuzzyFirstCJK    = 12
	fuzzyBoundary    = 8
	fuzzyRow         = 6 // letters next to each other
	fuzzyTypo        = -12
	fuzzySwap        = -6
	fuzzyGap         = 6
	fuzzyGapMore     = 2
	fuzzyBias        = 0.25
	fuzzyCoverage    = 0.02
	fuzzyWords       = 0.88 // each word for itself
	fuzzySecond      = 0.80
	fuzzySynonym     = 0.85
	fuzzyLeast       = 0.60
	fuzzyNoTypoUpTo  = 3 // letters
	fuzzyMostQueried = 50
)

// fuzzyItem is what is searched for.
type fuzzyItem struct{ title, second, synonyms string }

func wordBegins(s []rune, i int) bool { return i == 0 || unicode.IsSpace(s[i-1]) }

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// longEnough is HasMinQueryLength: two letters, or one that is a word.
func longEnough(q string) bool {
	r := []rune(q)
	return len(r) > 1 || len(r) == 1 && (unicode.In(r[0], unicode.Han, unicode.Katakana) || r[0] >= 0xac00 && r[0] <= 0xd7a3)
}

// fuzzyScore is how well query is in s, from 0 to 1. Both are in small letters.
func fuzzyScore(query, s string) float64 {
	q, c := []rune(query), []rune(s)
	m, n := len(q), len(c)
	if m == 0 || m > n {
		return 0
	}
	type cell struct{ score, row int }
	cells := make([]cell, m*n)
	at := func(j, i int) cell { return cells[j*n+i] }
	for j := range m {
		gap := false
		for i := j; i < n; i++ {
			left := 0
			if i > 0 {
				left = at(j, i-1).score
			}
			if gap {
				left -= fuzzyGapMore
			} else {
				left -= fuzzyGap
			}
			diagonal, row := 0, 0
			switch {
			case q[j] == c[i] && j == 0:
				diagonal, row = fuzzyMatch, 1
				if wordBegins(c, i) {
					diagonal += fuzzyFirst
				} else if isCJK(c[i]) {
					diagonal += fuzzyFirstCJK
				}
			case q[j] == c[i]:
				if d := at(j-1, i-1); d.score > 0 {
					diagonal = d.score + fuzzyMatch
					if wordBegins(c, i) {
						diagonal, row = diagonal+fuzzyBoundary, 1
					} else if row = d.row + 1; row > 1 {
						diagonal += fuzzyRow
					}
				}
			case j > 0 && q[j] == c[i-1] && q[j-1] == c[i]:
				if j == 1 {
					diagonal, row = 2*fuzzyMatch+fuzzySwap, 2
				} else if d := at(j-2, i-2); d.score > 0 {
					diagonal, row = d.score+2*fuzzyMatch+fuzzySwap, 2
				}
			case j > 0 && m > fuzzyNoTypoUpTo:
				if d := at(j-1, i-1); d.score > 0 {
					diagonal = d.score + fuzzyTypo
				}
			}
			gap = left > diagonal
			switch {
			case gap && left > 0:
				cells[j*n+i] = cell{left, 0}
			case !gap && diagonal > 0:
				cells[j*n+i] = cell{diagonal, row}
			default:
				gap = false
			}
		}
	}
	best := 0
	for i := range n {
		best = max(best, at(m-1, i).score)
	}
	if best == 0 {
		return 0
	}
	most := float64(fuzzyFirst + fuzzyMatch + (fuzzyBoundary+fuzzyMatch)*(m-1))
	return max(0, min(1, fuzzyBias+float64(best)/most*(1-fuzzyBias-fuzzyCoverage)+float64(m)/float64(n)*fuzzyCoverage))
}

// score is the best of the title, what is below it and its synonyms.
func (it fuzzyItem) score(q string) float64 {
	best := max(fuzzyScore(q, strings.ToLower(it.title)), fuzzyScore(q, strings.ToLower(it.second))*fuzzySecond)
	for s := range strings.SplitSeq(it.synonyms, ",") {
		best = max(best, fuzzyScore(q, strings.ToLower(strings.TrimSpace(s)))*fuzzySynonym)
	}
	return best
}

// fuzzyHit is one that was found: which of them, and what of its title is bold.
type fuzzyHit struct {
	at   int
	bold [][2]int
}

// fuzzyFind are those of items that q is in, the best first.
func fuzzyFind(q string, items []fuzzyItem) []fuzzyHit {
	q = strings.TrimSpace(q)
	words := strings.Fields(strings.ToLower(q))
	if !longEnough(q) || len(words) > 1 && !slices.ContainsFunc(words, longEnough) {
		return nil
	}
	type scored struct {
		at    int
		score float64
	}
	var found []scored
next:
	for i, it := range items {
		best := it.score(strings.ToLower(q))
		if len(words) > 1 {
			sum := 0.0
			for _, w := range words {
				s := it.score(w)
				if s < fuzzyLeast {
					continue next
				}
				sum += s
			}
			best = max(best, sum/float64(len(words))*fuzzyWords)
		}
		if best >= fuzzyLeast {
			found = append(found, scored{i, best})
		}
	}
	slices.SortStableFunc(found, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	found = found[:min(len(found), fuzzyMostQueried)]
	hits := make([]fuzzyHit, len(found))
	for i, f := range found {
		hits[i] = fuzzyHit{f.at, boldIn(items[f.at].title, q, words)}
	}
	return hits
}

// boldIn is the first place of q in title, or else those of its words.
func boldIn(title, q string, words []string) (out [][2]int) {
	if all := foldedIn(title, content.Fold(q)); len(all) > 0 {
		return all[:1]
	}
	if len(words) < 2 {
		return nil
	}
	for _, w := range words {
		for _, r := range foldedIn(title, content.Fold(w)) {
			if longEnough(w) || r[0] == 0 || title[r[0]-1] == ' ' {
				out = append(out, r)
				break
			}
		}
	}
	slices.SortFunc(out, func(a, b [2]int) int { return a[0] - b[0] })
	merged := out[:0]
	for _, r := range out {
		if n := len(merged); n > 0 && r[0] <= merged[n-1][1] {
			merged[n-1][1] = max(merged[n-1][1], r[1])
		} else {
			merged = append(merged, r)
		}
	}
	return merged
}
