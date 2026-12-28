package devtools

import (
	"encoding/json"
	"strings"
	"testing"
)

// The positions are what Chromium 162 answered.
func TestWhereParametersAreWrong(t *testing.T) {
	type bounds struct {
		Left  *int    `json:"left"`
		State *string `json:"windowState"`
	}
	type window struct {
		ID     int    `json:"windowId" need:""`
		Bounds bounds `json:"bounds"`
	}
	for _, c := range []struct{ params, want string }{
		{``, "params - CBOR: map start expected at position 0"},
		{`{}`, "params.windowId - BINDINGS: mandatory field missing at position 8"},
		{`{"other":1}`, "params.windowId - BINDINGS: mandatory field missing at position 15"},
		{`{"windowId":"x"}`, "params.windowId - BINDINGS: int32 value expected at position 17"},
		{`{"windowId":null}`, "params.windowId - BINDINGS: int32 value expected at position 17"},
		{`{"windowId":[1,2]}`, "params.windowId - BINDINGS: int32 value expected at position 17"},
		{`{"a":"héé","windowId":"x"}`, "params.windowId - BINDINGS: int32 value expected at position 26"},
		{`{"a":100000,"windowId":"x"}`, "params.windowId - BINDINGS: int32 value expected at position 24"},
		{`{"a":-300,"windowId":"x"}`, "params.windowId - BINDINGS: int32 value expected at position 22"},
		{`{"a":[1,"b"],"windowId":"x"}`, "params.windowId - BINDINGS: int32 value expected at position 31"},
		{`{"a":3000000000,"windowId":"x"}`, "params.windowId - BINDINGS: int32 value expected at position 28"},
		{`{"windowId":1,"bounds":{"left":"q"}}`, "params.bounds.left - BINDINGS: int32 value expected at position 38"},
		{`{"windowId":1,"bounds":{"left":1,"windowState":7},"zz":1}`, "params.bounds.windowState - BINDINGS: string value expected at position 51"},
	} {
		var v window
		err := (&Call{Params: json.RawMessage(c.params)}).Bind(&v)
		e, ok := err.(*Error)
		if !ok || strings.TrimPrefix(e.Data, "Failed to deserialize ") != c.want {
			t.Errorf("%s: %v, not %s", c.params, err, c.want)
		}
	}
}
