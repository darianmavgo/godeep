package gomiumgio

import (
	"testing"

	"gioui.org/io/key"
)

// The keys of Chromium's tables, on each system.
func TestShortcutTables(t *testing.T) {
	for _, c := range []struct {
		mac  bool
		mods key.Modifiers
		name key.Name
		want command
	}{
		{true, cmd, "Y", cmdHistory}, {true, cmd | alt, "I", cmdDevTools}, {true, cmd | alt, "U", cmdSource}, {true, cmd, "U", cmdNone},
		{true, cmd | shift, "I", cmdNone}, {true, alt, key.NameLeftArrow, cmdNone}, {true, cmd, key.NameLeftArrow, cmdBack},
		{true, cmd | alt, key.NameLeftArrow, cmdPreviousTab}, {true, cmd | shift, "]", cmdNextTab}, {true, ctrl, "T", cmdNone},
		{false, ctrl, "H", cmdHistory}, {false, ctrl, "Y", cmdNone}, {false, ctrl | shift, "I", cmdDevTools}, {false, ctrl, "U", cmdSource},
		{false, alt, key.NameLeftArrow, cmdBack}, {false, 0, key.NameF5, cmdReload}, {false, ctrl, key.NameF5, cmdReloadAnew}, {false, ctrl, "[", cmdNone},
		{true, cmd | shift, "D", cmdBookmarkAll}, {false, ctrl | shift, "D", cmdBookmarkAll},
		{true, ctrl | shift, key.NamePageDown, cmdMoveTabNext}, {false, ctrl | shift, key.NamePageUp, cmdMoveTabPrevious},
	} {
		table := otherShortcuts
		if c.mac {
			table = macShortcuts
		}
		if got := commandIn(table, key.Event{Name: c.name, Modifiers: c.mods}); got != c.want {
			t.Errorf("mac %v %v %s: %d, want %d", c.mac, c.mods, c.name, got, c.want)
		}
	}
	for _, table := range [][]keyCommand{macShortcuts, otherShortcuts} {
		seen := map[chord]bool{}
		for _, s := range table {
			for _, k := range s.keys {
				if seen[k] {
					t.Errorf("%v does two things", k)
				}
				seen[k] = true
			}
		}
	}
	if got := keysIn(otherShortcuts, cmdDevTools); got != "Ctrl+Shift+I" {
		t.Error(got)
	}
}

// What is a command isn't taken by a field, and the other way around.
func TestFieldKeysAndCommands(t *testing.T) {
	for _, c := range []struct {
		mac  bool
		mods key.Modifiers
		name key.Name
		want string
	}{
		{true, cmd, "Y", ""}, {true, cmd | shift, "Z", "Redo"}, {true, cmd, "Z", "Undo"}, {true, cmd | alt, "I", ""}, {true, cmd, "I", "Italic"},
		{true, cmd | alt, "U", ""}, {true, cmd, key.NameLeftArrow, "Home"}, {true, alt, key.NameLeftArrow, "ArrowLeft"}, {true, cmd | alt, key.NameRightArrow, ""},
		{false, ctrl, "Y", "Redo"}, {false, ctrl | shift, "I", ""}, {false, alt, key.NameLeftArrow, ""}, {false, ctrl, key.NameLeftArrow, "ArrowLeft"},
		{false, alt, key.NameHome, ""}, {false, shift, key.NameHome, "Home"}, {false, ctrl | shift, key.NameDeleteForward, ""}, {false, ctrl, key.NameDeleteForward, "Delete"},
	} {
		ev, ok := fieldKeyOn(c.mac, key.Event{Name: c.name, Modifiers: c.mods})
		if !ok {
			ev.Key = ""
		}
		if ev.Key != c.want {
			t.Errorf("mac %v %v %s: %q, want %q", c.mac, c.mods, c.name, ev.Key, c.want)
		}
	}
}

// chordOf is the first of the system's keys for do.
func chordOf(do command) chord {
	for _, s := range shortcuts() {
		if s.do == do {
			return s.keys[0]
		}
	}
	return chord{}
}

// The keys work where the page's text field has the focus, too, unless the
// page keeps them to itself.
func TestShortcutsFromAField(t *testing.T) {
	w, r, press, release, _ := keysRig(t)
	do := func(c command) {
		k := chordOf(c)
		press(k.name, k.mods)
		release(k.name, k.mods)
	}
	field := func() {
		r.click(200, 15)
		release(key.NameShift, 0) // some frames
	}
	field()
	if !w.web.typing() {
		t.Fatal("the field has no focus")
	}
	do(cmdDevTools)
	if w.tools == nil {
		t.Error("no developer tools")
	}
	do(cmdDevTools)
	field()
	do(cmdHistory)
	if got := w.addressNow(); got != HistoryURL {
		t.Errorf("at %s, want the history", got)
	}
}

func press(c chord) key.Event {
	return key.Event{Name: c.name, Modifiers: c.mods, State: key.Press}
}
