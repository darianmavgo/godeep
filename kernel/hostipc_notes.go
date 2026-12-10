package kernel

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/apps/notes"
	"godeep/pkg/banquetframe"
	"godeep/pkg/settings"
	"godeep/pkg/uiview"
	qml "godeep/qml/template"
)

// The Notes view: the notes the shell's `notes` keeps in godeep.db
// (namespace godeep/apps/notes, one row per note), in the Banquet bar
// frame (pkg/banquetframe). The navigator lists them, newest first; the
// editor saves as you type. The bar's address is Banquet-style:
// notes/ (all), notes/ID (one note), notes?words (a search through the
// text); typing words in the bar and Enter searches.
//
// Only a qml template so far (the Linux window). Windows and macOS: not
// yet.

const notesNS = "godeep/apps/notes"

var notesTemplates = sync.OnceValue(func() map[string]uiview.Executer {
	t := qml.Must(qml.ParseFS(viewFiles, "views/notes.qml"))
	return map[string]uiview.Executer{"qml": qml.Must(t.ParseFS(banquetframe.Templates, "qml/frame.qml"))}
})

// notesState is the Notes view's state, shared by every window showing
// it (one godeep, as browseState).
type notesState struct {
	mu       sync.Mutex
	frame    banquetframe.View
	sel      string // the note in the editor; "" a new one not saved yet
	gen      int    // bumped when the editor shows another note
	open     string // the editor's text when it was opened
	query    string // a search through the notes' text
	askDel   string // the note Delete was pressed once for
	status   string
	last     banquetframe.Model
	selected bool // sel was chosen (else the newest note is shown)
}

type notesViewData struct {
	Frame      banquetframe.Data
	EditorID   string
	EditorText string
}

func (s *hostIPCService) notesView() *uiview.View {
	ns := s.notes
	if ns == nil { // a service made without one (tests)
		ns = &notesState{}
		s.notes = ns
	}
	return &uiview.View{
		Name:      "notes",
		Templates: notesTemplates(),
		Data: func(ctx context.Context) (any, error) {
			t, err := s.notesTable(ctx)
			if err != nil {
				return nil, err
			}
			all, err := t.All(ctx)
			if err != nil {
				return nil, err
			}
			return ns.data(all, time.Now()), nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			t, err := s.notesTable(ctx)
			if err != nil {
				return "", err
			}
			return "", ns.input(ctx, t, id, event, value, time.Now())
		},
	}
}

func (s *hostIPCService) notesTable(ctx context.Context) (settings.Table[notes.Note], error) {
	st, err := s.openSettings(ctx)
	if err != nil {
		return settings.Table[notes.Note]{}, err
	}
	return settings.ForPackage[notes.Note](st, notesNS), nil
}

// newest sorts notes most recently changed first.
func newest(all []notes.Note) []notes.Note {
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b notes.Note) int { return b.Updated.Compare(a.Updated) })
	return all
}

// data is the view for the stored notes.
func (ns *notesState) data(all []notes.Note, now time.Time) notesViewData {
	ns.mu.Lock()
	defer ns.mu.Unlock()
	all = newest(all)
	if !ns.selected && len(all) > 0 {
		ns.show(all[0])
	}
	if ns.sel != "" && !slices.ContainsFunc(all, func(n notes.Note) bool { return n.ID == ns.sel }) {
		// Deleted elsewhere (the shell's notes): show the newest.
		ns.sel, ns.selected = "", false
		if len(all) > 0 {
			ns.show(all[0])
		} else {
			ns.gen++
			ns.open = ""
		}
	}
	m := ns.model(all, now)
	ns.last = m
	return notesViewData{
		Frame:      ns.frame.Data(m),
		EditorID:   fmt.Sprintf("ed_%d", ns.gen),
		EditorText: ns.open,
	}
}

// show puts n in the editor.
func (ns *notesState) show(n notes.Note) {
	ns.sel, ns.open, ns.selected = n.ID, n.Text, true
	ns.gen++
}

func (ns *notesState) model(all []notes.Note, now time.Time) banquetframe.Model {
	m := banquetframe.Model{
		Title:       "Notes",
		Placeholder: "Search your notes, or notes/ID",
		NavHint:     "Filter titles",
		Meta:        plural(len(all), "note"),
		Leading:     []banquetframe.Button{{Key: "new", Label: "+ New", Shortcut: "Ctrl+N"}},
		Trailing:    []banquetframe.Button{{Key: "delete", Label: "Delete", Disabled: ns.sel == ""}},
		Status:      ns.status,
		StatusRight: "godeep.db · " + notesNS,
	}
	if ns.askDel != "" && ns.askDel == ns.sel {
		m.Trailing[0].Label, m.Trailing[0].On = "Delete? Click again", true
	}
	switch {
	case ns.query != "":
		m.Address = "notes?" + ns.query
	case ns.sel != "":
		m.Address = "notes/" + ns.sel
	default:
		m.Address = "notes/"
	}
	shown := all
	section := "Notes"
	if ns.query != "" {
		shown = nil
		q := strings.ToLower(ns.query)
		for _, n := range all {
			if strings.Contains(strings.ToLower(n.Text), q) {
				shown = append(shown, n)
			}
		}
		section = "Matching “" + ns.query + "”"
	}
	m.Nav = append(m.Nav, banquetframe.Item{Section: section, Count: fmt.Sprint(len(shown))})
	if ns.sel == "" {
		m.Nav = append(m.Nav, banquetframe.Item{Label: "New note", Detail: "not saved yet", Active: true})
	}
	for _, n := range shown {
		detail := when(n.Updated, now)
		if p := n.Preview(); p != "" {
			detail += " · " + p
		}
		m.Nav = append(m.Nav, banquetframe.Item{Label: n.Title(), Detail: detail, Key: n.ID, Active: n.ID == ns.sel})
	}
	return m
}

// input acts on what the person did.
func (ns *notesState) input(ctx context.Context, t settings.Table[notes.Note], id, event, value string, now time.Time) error {
	ns.mu.Lock()
	defer ns.mu.Unlock()
	if strings.HasPrefix(id, "ed_") && event == "change" {
		if id != fmt.Sprintf("ed_%d", ns.gen) {
			return nil // typed into a note no longer shown
		}
		return ns.save(ctx, t, value, now)
	}
	ev, ok := ns.frame.Input(ns.last, id, event, value)
	if !ok {
		return nil
	}
	if !(ev.Kind == banquetframe.Press && ev.Key == "delete") {
		ns.askDel = ""
	}
	switch ev.Kind {
	case banquetframe.Pick:
		if ev.Key == ns.sel {
			return nil
		}
		n, found, err := t.Get(ctx, ev.Key)
		if err != nil || !found {
			return err
		}
		if err := ns.leave(ctx, t); err != nil {
			return err
		}
		ns.show(n)
		ns.status = ""
	case banquetframe.Submit:
		return ns.address(ctx, t, value)
	case banquetframe.Press:
		switch ev.Key {
		case "new":
			if ns.sel == "" {
				ns.gen++ // focus the empty editor again
				return nil
			}
			if err := ns.leave(ctx, t); err != nil {
				return err
			}
			ns.sel, ns.open, ns.selected = "", "", true
			ns.gen++
			ns.status = "New note: start typing"
		case "delete":
			if ns.sel == "" {
				return nil
			}
			if ns.askDel != ns.sel {
				ns.askDel = ns.sel
				ns.status = "Click Delete again to delete this note"
				return nil
			}
			n, _, _ := t.Get(ctx, ns.sel)
			if err := t.Delete(ctx, ns.sel); err != nil {
				return err
			}
			ns.askDel, ns.sel, ns.selected = "", "", false
			ns.status = "Deleted “" + n.Title() + "”"
		}
	}
	return nil
}

// save stores what the editor holds in the note shown; the first text
// in a new note makes it.
func (ns *notesState) save(ctx context.Context, t settings.Table[notes.Note], text string, now time.Time) error {
	if ns.sel == "" {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		ns.sel, ns.selected = now.UTC().Format("20060102-150405.000"), true
		if err := t.Put(ctx, ns.sel, notes.Note{ID: ns.sel, Text: text, Created: now, Updated: now}); err != nil {
			return err
		}
		ns.status = "Saved " + now.Format("15:04:05")
		return nil
	}
	n, found, err := t.Get(ctx, ns.sel)
	if err != nil {
		return err
	}
	if !found {
		n = notes.Note{ID: ns.sel, Created: now}
	}
	if n.Text == text {
		return nil
	}
	n.Text, n.Updated = text, now
	if err := t.Put(ctx, ns.sel, n); err != nil {
		return err
	}
	ns.status = "Saved " + now.Format("15:04:05")
	return nil
}

// leave drops the note shown if it was left empty.
func (ns *notesState) leave(ctx context.Context, t settings.Table[notes.Note]) error {
	if ns.sel == "" {
		return nil
	}
	n, found, err := t.Get(ctx, ns.sel)
	if err != nil || !found || strings.TrimSpace(n.Text) != "" {
		return err
	}
	return t.Delete(ctx, ns.sel)
}

// address acts on what was typed in the bar: notes/ID opens a note,
// notes/ or nothing clears the search, anything else searches.
func (ns *notesState) address(ctx context.Context, t settings.Table[notes.Note], s string) error {
	s = strings.TrimSpace(s)
	switch {
	case s == "" || s == "notes" || s == "notes/":
		ns.query, ns.status = "", ""
	case strings.HasPrefix(s, "notes/"):
		id := strings.TrimPrefix(s, "notes/")
		n, found, err := t.Get(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			ns.status = "No note " + id
			return nil
		}
		if err := ns.leave(ctx, t); err != nil {
			return err
		}
		ns.query = ""
		ns.show(n)
	default:
		ns.query = strings.TrimSpace(strings.TrimPrefix(s, "notes?"))
		ns.status = ""
	}
	return nil
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// when is a note's time as a list shows it.
func when(t, now time.Time) string {
	switch {
	case t.IsZero():
		return ""
	case now.Sub(t) < time.Minute:
		return "just now"
	case t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2 2006")
}
