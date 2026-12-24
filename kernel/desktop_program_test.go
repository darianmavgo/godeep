package kernel

import (
	"testing"
	"time"

	"godeep/kernel/input"
	"godeep/pkg/gooutside"
)

// What a program sends the desktop is marked as such, and what a person sends
// isn't.
func TestDesktopInputOfAProgram(t *testing.T) {
	keys := &input.Broadcaster{}
	got := keys.Subscribe(t.Context())
	for _, program := range []bool{false, true} {
		for _, inp := range []gooutside.DesktopInput{
			{Kind: "move", X: 5, Y: 6}, {Kind: "move", DX: 1}, {Kind: "button", Down: true}, {Kind: "wheel", DY: 1}, {Kind: "key", KeyCode: 4, Down: true},
		} {
			inp.Program = program
			deliverDesktopInput(keys, nil, inp)
			select {
			case e := <-got:
				if e.Program != program || e.Time.IsZero() {
					t.Errorf("%+v became %+v", inp, e)
				}
			case <-time.After(time.Second):
				t.Fatalf("%+v: no event", inp)
			}
		}
	}
}
