package devtools

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"math"
	"strings"
	"sync"
)

// paramsText has a line for each command that has parameters, with their types, as in the
// protocol of Chromium 162. Those with a question mark may be left out.
//
//go:embed params.txt
var paramsText string

type param struct {
	name, kind string
	optional   bool
}

var paramsOf = sync.OnceValue(func() map[string][]param {
	m := map[string][]param{}
	for l := range strings.Lines(paramsText) {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		for _, s := range f[1:] {
			name, kind, _ := strings.Cut(s, ":")
			kind, optional := strings.CutSuffix(kind, "?")
			m[f[0]] = append(m[f[0]], param{name, kind, optional})
		}
	}
	return m
})

// checkParams is the error of a command that lacks a parameter it needs, or has one of
// another type. Chromium does nothing then; the tools count on it, as when a row is added
// to local storage whose value isn't typed yet.
func checkParams(method string, params json.RawMessage) error {
	want := paramsOf()[method]
	if len(want) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if len(params) > 0 && json.Unmarshal(params, &m) != nil {
		return nil // Bind says what is wrong
	}
	bad := func(name, what string) error {
		return &Error{Code: invalidParams, Message: "Invalid parameters", Data: undone(name, what, len(params))}
	}
	for _, p := range want {
		if v, ok := m[p.name]; ok && !hasKind(p.kind, bytes.TrimSpace(v)) {
			return bad(p.name, expected[p.kind]+" value expected")
		}
	}
	for _, p := range want {
		if _, ok := m[p.name]; !ok && !p.optional {
			return bad(p.name, "mandatory field missing")
		}
	}
	return nil
}

var expected = map[string]string{"boolean": "bool", "integer": "int32", "number": "double", "string": "string", "binary": "string", "array": "array", "object": "object"}

func hasKind(kind string, v []byte) bool {
	if len(v) == 0 {
		return false
	}
	switch kind {
	case "boolean":
		return v[0] == 't' || v[0] == 'f'
	case "integer":
		var f float64
		return json.Unmarshal(v, &f) == nil && v[0] != 'n' && f == math.Trunc(f) && math.Abs(f) <= math.MaxInt32+1
	case "number":
		return v[0] == '-' || v[0] >= '0' && v[0] <= '9'
	case "string", "binary":
		return v[0] == '"'
	case "array":
		return v[0] == '['
	case "object":
		return v[0] == '{'
	}
	return true
}
