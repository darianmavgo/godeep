package simplefb

import (
	"testing"

	"godeep/kernel/input"
)

func TestOwnedMouseDoesNotPasteOrMove(t *testing.T) {
	c := newTestConsole(t, 20, 6)
	var got []byte
	m := &Mouse{C: c, Paste: func(p []byte) { got = append(got, p...) }}
	m.mu.Lock()
	m.clip = "echo hi\n"
	m.mu.Unlock()
	m.SetLineOwner(func() bool { return true })

	m.HandleInput(input.Event{Kind: input.Motion, DX: 30, DY: 10})
	if _, _, on := c.Pointer(); on {
		t.Fatal("motion moved the console pointer while the desktop owns the screen")
	}
	m.HandleInput(input.Event{Kind: input.Button, Code: 0, Down: true})
	if c.drag {
		t.Fatal("left click started a console selection while the desktop owns the screen")
	}
	m.HandleInput(input.Event{Kind: input.Button, Code: 1, Down: true})
	if len(got) != 0 {
		t.Fatalf("right click typed %q into the terminal", got)
	}

	m.SetLineOwner(func() bool { return false })
	m.HandleInput(input.Event{Kind: input.Button, Code: 1, Down: true})
	if string(got) != "echo hi\n" {
		t.Fatalf("console right click pasted %q", got)
	}
}
