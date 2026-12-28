package experimental

import (
	"context"

	"github.com/tetratelabs/wazero/internal/expctxkeys"
)

// Frame is a function of a module that runs (godeep).
type Frame struct {
	Module string
	Index  uint32 // of the function, among those of the module that aren't imported
	Offset uint64 // of what it is at, from its first instruction in the binary, or Entry
}

// Entry is the Offset of a function that has not begun, as there is no room on the stack.
const Entry = 1<<64 - 1

// Walker is implemented by the api.Function of both engines (godeep).
type Walker interface {
	// Frames are the functions that run now, below one of the host that they have called,
	// the innermost first.
	Frames() []Frame
	// Trapped are those of the last call, which ended with an error.
	Trapped() []Frame
}

// WithPlaces has the modules that are compiled with it know the Offset of a Frame.
func WithPlaces(ctx context.Context) context.Context {
	return context.WithValue(ctx, expctxkeys.PlacesKey{}, true)
}
