package devtools

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCheckParams(t *testing.T) {
	for _, c := range []struct{ method, params, want string }{
		{"DOMStorage.setDOMStorageItem", `{"storageId":{},"key":"made"}`, "params.value - BINDINGS: mandatory field missing"},
		{"DOMStorage.setDOMStorageItem", `{"storageId":{},"key":"made","value":null}`, "params.value - BINDINGS: string value expected"},
		{"DOMStorage.setDOMStorageItem", `{"storageId":{},"key":"made","value":""}`, ""},
		{"DOMStorage.setDOMStorageItem", ``, "params.storageId - BINDINGS: mandatory field missing"},
		{"Page.reload", ``, ""},
		{"Page.reload", `{"ignoreCache":1}`, "params.ignoreCache - BINDINGS: bool value expected"},
		{"DOM.getBoxModel", `{"nodeId":1.5}`, "params.nodeId - BINDINGS: int32 value expected"},
		{"DOM.getBoxModel", `{"nodeId":2.0,"other":[]}`, ""},
		{"Page.enable", `{}`, ""},
	} {
		got := ""
		if err := checkParams(c.method, json.RawMessage(c.params)); err != nil {
			got = err.(*Error).Data
		}
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s %s: %q, not %q", c.method, c.params, got, c.want)
		}
	}
}
