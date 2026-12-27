package js

import (
	"context"

	"godeep/pkg/web/v8/value"
)

// Heard is a listener of an event.
type Heard struct {
	Type                   string
	Capture, Once, Passive bool
	Func, Given            value.Value // what is called, and what the script gave: maybe an object with handleEvent
}

// HeardAt are the listeners of v, those of its attributes (onclick="...") too. It has none
// if it isn't a target of events. ctx is that of Do.
func (r *Runtime) HeardAt(ctx context.Context, v value.Value) ([]Heard, error) {
	if v.Kind() != value.KindObject {
		return nil, nil
	}
	l, err := r.internal(ctx, "__heardAt", v)
	if err != nil || l.Arr() == nil {
		return nil, err
	}
	var out []Heard
	for _, e := range l.Arr().Elements {
		if f := e.Arr().Elements; len(f) == 6 {
			out = append(out, Heard{f[0].ToString(), f[1].Truthy(), f[2].Truthy(), f[3].Truthy(), f[4], f[5]})
		}
	}
	return out, nil
}
