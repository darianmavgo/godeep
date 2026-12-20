package edit

import (
	"time"
	"unicode"
	"unicode/utf8"
)

// EditKind classifies an edit for undo coalescing.
type EditKind int

const (
	EditOther EditKind = iota
	EditInsert
	EditDelete
)

// HistoryEntry is one buffer snapshot with its caret/selection range (in runes).
type HistoryEntry struct {
	Text       string
	CaretStart int
	CaretEnd   int
}

const (
	defaultHistoryDepth    = 200
	defaultCoalesceWindow  = 750 * time.Millisecond
)

// History is an undo/redo stack with edit coalescing for consecutive typing or
// deletion bursts.
type History struct {
	undo           []HistoryEntry
	redo           []HistoryEntry
	cur            HistoryEntry
	lastKind       EditKind
	lastAt         time.Time
	maxDepth       int
	coalesceWindow time.Duration
}

// NewHistory creates a History rooted at initial.
func NewHistory(initial string) *History {
	return &History{
		cur:            HistoryEntry{Text: initial},
		maxDepth:       defaultHistoryDepth,
		coalesceWindow: defaultCoalesceWindow,
	}
}

// Current returns the latest tracked snapshot.
func (h *History) Current() HistoryEntry { return h.cur }

// CanUndo reports whether an undo step is available.
func (h *History) CanUndo() bool { return len(h.undo) > 0 }

// CanRedo reports whether a redo step is available.
func (h *History) CanRedo() bool { return len(h.redo) > 0 }

// UndoLen returns the number of states on the undo stack.
func (h *History) UndoLen() int { return len(h.undo) }

// RedoLen returns the number of states on the redo stack.
func (h *History) RedoLen() int { return len(h.redo) }

// Record tracks a new buffer state, coalescing consecutive single-rune typing
// or deletion bursts that occur within the coalesce window.
func (h *History) Record(text string, caretStart, caretEnd int, now time.Time) bool {
	if text == h.cur.Text {
		h.cur.CaretStart = caretStart
		h.cur.CaretEnd = caretEnd
		return false
	}
	kind := classifyEdit(h.cur.Text, text)
	h.redo = h.redo[:0]

	canCoalesce := kind != EditOther &&
		kind == h.lastKind &&
		len(h.undo) > 0 &&
		!h.lastAt.IsZero() &&
		!now.IsZero() &&
		now.Sub(h.lastAt) >= 0 &&
		now.Sub(h.lastAt) <= h.coalesceWindow

	if !canCoalesce {
		h.pushUndo(h.cur)
	}
	h.cur = HistoryEntry{Text: text, CaretStart: caretStart, CaretEnd: caretEnd}
	h.lastKind = kind
	h.lastAt = now
	return true
}

// ForceCheckpoint records text as a distinct undo step that will not coalesce
// with prior or subsequent typing (used for gofmt-on-save or bulk replacements).
func (h *History) ForceCheckpoint(text string, caretStart, caretEnd int, now time.Time) bool {
	if text == h.cur.Text {
		h.cur.CaretStart = caretStart
		h.cur.CaretEnd = caretEnd
		return false
	}
	h.redo = h.redo[:0]
	h.pushUndo(h.cur)
	h.cur = HistoryEntry{Text: text, CaretStart: caretStart, CaretEnd: caretEnd}
	h.lastKind = EditOther
	h.lastAt = now
	return true
}

// Undo pops the previous state onto current and pushes current onto redo.
func (h *History) Undo() (HistoryEntry, bool) {
	if len(h.undo) == 0 {
		return HistoryEntry{}, false
	}
	h.redo = append(h.redo, h.cur)
	n := len(h.undo) - 1
	h.cur = h.undo[n]
	h.undo = h.undo[:n]
	h.lastKind = EditOther
	h.lastAt = time.Time{}
	return h.cur, true
}

// Redo pops the next redo state onto current and pushes current onto undo.
func (h *History) Redo() (HistoryEntry, bool) {
	if len(h.redo) == 0 {
		return HistoryEntry{}, false
	}
	h.pushUndo(h.cur)
	n := len(h.redo) - 1
	h.cur = h.redo[n]
	h.redo = h.redo[:n]
	h.lastKind = EditOther
	h.lastAt = time.Time{}
	return h.cur, true
}

func (h *History) pushUndo(e HistoryEntry) {
	h.undo = append(h.undo, e)
	if h.maxDepth > 0 && len(h.undo) > h.maxDepth {
		drop := len(h.undo) - h.maxDepth
		copy(h.undo, h.undo[drop:])
		h.undo = h.undo[:h.maxDepth]
	}
}

// classifyEdit inspects the difference between prev and next. Single non-space
// rune insertions classify as EditInsert; single non-newline rune deletions
// classify as EditDelete; everything else starts a new undo boundary.
func classifyEdit(prev, next string) EditKind {
	// Common prefix (byte-aligned on rune boundaries).
	pre := 0
	for pre < len(prev) && pre < len(next) {
		r1, s1 := utf8.DecodeRuneInString(prev[pre:])
		r2, s2 := utf8.DecodeRuneInString(next[pre:])
		if r1 != r2 || s1 != s2 {
			break
		}
		pre += s1
	}
	// Common suffix after pre.
	pEnd, nEnd := len(prev), len(next)
	for pEnd > pre && nEnd > pre {
		r1, s1 := utf8.DecodeLastRuneInString(prev[pre:pEnd])
		r2, s2 := utf8.DecodeLastRuneInString(next[pre:nEnd])
		if r1 != r2 || s1 != s2 {
			break
		}
		pEnd -= s1
		nEnd -= s2
	}

	removed := prev[pre:pEnd]
	added := next[pre:nEnd]

	if removed == "" && utf8.RuneCountInString(added) == 1 {
		r, _ := utf8.DecodeRuneInString(added)
		if !unicode.IsSpace(r) {
			return EditInsert
		}
		return EditOther
	}
	if added == "" && utf8.RuneCountInString(removed) == 1 {
		r, _ := utf8.DecodeRuneInString(removed)
		if r != '\n' {
			return EditDelete
		}
		return EditOther
	}
	return EditOther
}
