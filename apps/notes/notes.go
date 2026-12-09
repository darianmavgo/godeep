// Package notes is the desktop's note-taking app: the notes listed down
// the left, the selected one open in an editor (apps/edit) on the right,
// saved as you type. It is pure logic: the shell's notes command (apps/sh
// notescmd.go) feeds it keys and the time, draws Screen on a terminal and
// stores what Pending hands back in godeep.db (namespace
// pkg.godeep/apps/notes, one row per note).
//
// Keys: ^N new note, Up/Down pick one (in the list), Enter or Tab edit
// it, Esc back to the list, ^S save now, ^D delete (twice), ^Q quit.
// Everything else is the editor's (^F find, ^G go to line, ^K/^U cut and
// paste lines). A note is saved a second after the last change, and when
// you leave it; a note left empty is dropped.
package notes

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"godeep/apps/edit"
)

// Note is one note as stored.
type Note struct {
	ID      string    `json:"id"`
	Text    string    `json:"text"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// Title is the note's first non-blank line (a Markdown heading's #s
// dropped), or "New note".
func (n Note) Title() string {
	if t := line(n.Text, 0); t != "" {
		return t
	}
	return "New note"
}

// Preview is the line after the title, if any.
func (n Note) Preview() string { return line(n.Text, 1) }

// line is the i-th non-blank line of s, trimmed.
func line(s string, i int) string {
	for l := range strings.SplitSeq(s, "\n") {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#"))
		if l == "" {
			continue
		}
		if i == 0 {
			return l
		}
		i--
	}
	return ""
}

// AutosaveAfter is how long after the last change a note is saved.
const AutosaveAfter = time.Second

type focus int

const (
	onList focus = iota
	onEditor
)

// App is the notes, the selection and the editor.
type App struct {
	notes   []Note // most recently changed first
	stored  map[string]bool
	sel     int // index in notes; -1: none
	focus   focus
	ed      *edit.Editor
	edID    string    // the note in the editor
	changed time.Time // the editor's first unsaved change (zero: none)
	live    string    // the editor's text as last typed (the list shows it)
	w, h    int
	listTop int
	msg     string
	delAsk  string // the note ^D asked about
	now     time.Time
	save    []Note
	del     []string
}

// New starts the app on the stored notes for a w x h terminal.
func New(stored []Note, w, h int, now time.Time) *App {
	a := &App{notes: slices.Clone(stored), stored: map[string]bool{}, sel: -1, now: now}
	for _, n := range a.notes {
		a.stored[n.ID] = true
	}
	slices.SortStableFunc(a.notes, func(x, y Note) int { return y.Updated.Compare(x.Updated) })
	a.w, a.h = max(w, 30), max(h, 6)
	if len(a.notes) == 0 {
		a.newNote()
	} else {
		a.open(0)
	}
	return a
}

// Resize sets the terminal size.
func (a *App) Resize(w, h int) {
	a.w, a.h = max(w, 30), max(h, 6)
	if a.ed != nil {
		a.ed.Resize(a.editW(), a.h-1)
	}
}

// Message shows s in the header until the next key.
func (a *App) Message(s string) { a.msg = s }

// Notes is the list as shown (most recently changed first).
func (a *App) Notes() []Note { return slices.Clone(a.notes) }

// Pending returns the notes to store and the IDs to delete since the
// last call; the caller writes them to the database.
func (a *App) Pending() (save []Note, del []string) {
	save, del = a.save, a.del
	a.save, a.del = nil, nil
	return save, del
}

// listW is the list's width; the editor gets the rest, after a rule.
func (a *App) listW() int { return min(36, max(18, a.w/4)) }
func (a *App) editW() int { return a.w - a.listW() - 1 }

func (a *App) index(id string) int {
	return slices.IndexFunc(a.notes, func(n Note) bool { return n.ID == id })
}

// open puts note i in the editor, leaving the one there (which may drop
// it, if empty: i is found again by ID).
func (a *App) open(i int) {
	id := a.notes[i].ID
	if a.ed != nil && a.edID != id {
		a.leave()
	}
	i = a.index(id)
	a.sel = i
	n := a.notes[i]
	a.ed = edit.New(n.Title(), []byte(n.Text), a.editW(), a.h-1)
	a.ed.Message(" ")
	a.edID, a.live = n.ID, n.Text
	a.changed = time.Time{}
}

// newID is a fresh note ID: the time, made unique.
func (a *App) newID() string {
	base := a.now.UTC().Format("20060102-150405.000")
	id := base
	for i := 2; a.index(id) >= 0; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	return id
}

// newNote adds an empty note at the top and edits it.
func (a *App) newNote() {
	if a.ed != nil {
		a.leave()
	}
	n := Note{ID: a.newID(), Created: a.now, Updated: a.now}
	a.notes = slices.Insert(a.notes, 0, n)
	a.ed, a.edID = nil, ""
	a.open(0)
	a.focus = onEditor
}

// text is the editor's buffer as a note's text.
func (a *App) text() string { return strings.TrimSuffix(string(a.ed.Text()), "\n") }

// commit stores the editor's note if it changed. A note left empty is
// kept on screen (it may be about to get text), but not stored.
func (a *App) commit() {
	if a.ed == nil {
		return
	}
	i := a.index(a.edID)
	if i < 0 {
		return
	}
	t := a.text()
	a.changed = time.Time{}
	if t == a.notes[i].Text {
		return
	}
	n := a.notes[i]
	n.Text, n.Updated = t, a.now
	a.notes = slices.Delete(a.notes, i, i+1)
	a.notes = slices.Insert(a.notes, 0, n)
	a.sel = 0
	a.ed.Saved(len(t))
	a.ed.Message(" ")
	if strings.TrimSpace(t) == "" {
		return
	}
	a.stored[n.ID] = true
	a.save = append(a.save, n)
}

// leave commits the editor's note and drops it if it is empty.
func (a *App) leave() {
	a.commit()
	i := a.index(a.edID)
	if i < 0 || strings.TrimSpace(a.notes[i].Text) != "" {
		return
	}
	a.notes = slices.Delete(a.notes, i, i+1)
	if a.stored[a.edID] {
		delete(a.stored, a.edID)
		a.del = append(a.del, a.edID)
	}
	a.ed, a.edID, a.sel = nil, "", -1
}

// remove deletes note i for good.
func (a *App) remove(i int) {
	id := a.notes[i].ID
	title := a.notes[i].Title()
	a.notes = slices.Delete(a.notes, i, i+1)
	if a.stored[id] {
		delete(a.stored, id)
		a.del = append(a.del, id)
	}
	a.ed, a.edID = nil, ""
	a.sel = -1
	if len(a.notes) == 0 {
		a.newNote()
	} else {
		a.open(min(i, len(a.notes)-1))
		a.focus = onList
	}
	a.msg = "deleted “" + title + "”"
}

// Tick saves the note in the editor once it has rested AutosaveAfter.
func (a *App) Tick(now time.Time) {
	a.now = now
	if !a.changed.IsZero() && now.Sub(a.changed) >= AutosaveAfter {
		a.commit()
	}
}

// Key handles one keypress at now; true: quit (everything is committed,
// take Pending once more).
func (a *App) Key(k edit.Key, now time.Time) bool {
	a.now = now
	ask := a.delAsk
	a.delAsk, a.msg = "", ""
	switch k.Code {
	case edit.CtrlQ:
		if a.ed != nil {
			a.leave()
		}
		return true
	case edit.CtrlN:
		a.newNote()
		return false
	case edit.CtrlD:
		if a.sel < 0 {
			return false
		}
		if id := a.notes[a.sel].ID; ask != id {
			a.delAsk = id
			a.msg = "^D again deletes “" + a.notes[a.sel].Title() + "”"
			return false
		}
		a.commit()
		a.remove(a.sel)
		return false
	case edit.CtrlS:
		a.commit()
		a.msg = "saved"
		return false
	}
	if a.ed == nil {
		return false
	}
	if a.focus == onList {
		a.listKey(k)
		return false
	}
	if k.Code == edit.Escape && !a.ed.Prompting() {
		a.commit()
		a.focus = onList
		return false
	}
	before := a.ed.Dirty()
	if a.ed.Key(k) == edit.Save {
		a.commit()
	}
	if a.ed.Dirty() {
		if !before || a.changed.IsZero() {
			a.changed = now
		}
		a.live = a.text() // the list shows the title as it's typed
	}
	return false
}

func (a *App) listKey(k edit.Key) {
	switch k.Code {
	case edit.Up:
		if a.sel > 0 {
			a.open(a.sel - 1)
		}
	case edit.Down:
		if a.sel+1 < len(a.notes) {
			a.open(a.sel + 1)
		}
	case edit.Home, edit.PageUp:
		if len(a.notes) > 0 {
			a.open(0)
		}
	case edit.End, edit.PageDown:
		if len(a.notes) > 0 {
			a.open(len(a.notes) - 1)
		}
	case edit.Enter, edit.Tab, edit.Right:
		if a.ed != nil {
			a.focus = onEditor
		}
	}
	if k.Rune != 0 { // typing in the list starts editing
		a.focus = onEditor
		a.Key(k, a.now)
	}
}
