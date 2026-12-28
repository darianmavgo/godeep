package devtools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// Where a parameter is that a command can't use. Chromium counts in the CBOR that it makes
// of the message before it reads it (third_party/inspector_protocol/crdtp).

const isMissing = "BINDINGS: mandatory field missing"

func expects(kind string) string {
	switch kind {
	case "array":
		return "CBOR: array start expected"
	case "object":
		return "CBOR: map start expected"
	}
	return "BINDINGS: " + kind + " value expected"
}

// undone is what Chromium says of a parameter that it can't use (crdtp's
// DeserializerState::ErrorMessage). In a list it is the first that is wrong and, in params,
// ends at end or later.
func undone(params json.RawMessage, field, what string, end int) string {
	if len(bytes.TrimSpace(params)) == 0 {
		return "Failed to deserialize params - CBOR: map start expected at position 0"
	}
	f := &locator{d: json.NewDecoder(bytes.NewReader(params)), field: field, absent: what == isMissing, end: int64(end)}
	f.value("")
	return fmt.Sprintf("Failed to deserialize params.%s - %s at position %d", field, what, f.found)
}

type locator struct {
	d      *json.Decoder
	field  string
	absent bool // the field isn't there: the end of what should have it is wanted
	end    int64
	at     int // in the CBOR
	found  int
	done   bool
}

func (f *locator) hit(at int) {
	if !f.done {
		f.found, f.done = at, true
	}
}

// value goes over a value with that name.
func (f *locator) value(name string) {
	start := f.at
	t, err := f.d.Token()
	if err != nil {
		return
	}
	in := name
	if in != "" {
		in += "."
	}
	switch v := t.(type) {
	case json.Delim:
		f.at += 8 // the envelope with its length, and the start
		if !f.absent && name == f.field && f.d.InputOffset() >= f.end {
			f.hit(start) // and not one of its own
		}
		holder, last := false, ""
		if i := strings.LastIndexByte(f.field, '.'); v == '{' {
			holder, last = name == f.field[:max(i, 0)], f.field[i+1:]
		}
		has := false
		for f.d.More() {
			if v == '{' {
				k, err := f.d.Token()
				if err != nil {
					return
				}
				key, _ := k.(string)
				f.at += textSize(key)
				has = has || key == last
				f.value(in + key)
			} else {
				f.value(name)
			}
		}
		if _, err := f.d.Token(); err != nil {
			return
		}
		if f.absent && holder && !has {
			f.hit(f.at)
		}
		f.at++
	case string:
		f.at += textSize(v)
	case float64:
		f.at += numberSize(v)
	default:
		f.at++
	}
	if !f.absent && name == f.field && f.d.InputOffset() >= f.end {
		f.hit(start)
	}
}

func headSize(n uint64) int {
	switch {
	case n < 24:
		return 1
	case n <= math.MaxUint8:
		return 2
	case n <= math.MaxUint16:
		return 3
	case n <= math.MaxUint32:
		return 5
	}
	return 9
}

// textSize is for a string, which is in UTF-16 unless it is ASCII.
func textSize(s string) int {
	n, ascii := 0, true
	for _, r := range s {
		n += 2
		if r > 0xffff {
			n += 2
		}
		ascii = ascii && r < 0x80
	}
	if ascii {
		n = len(s)
	}
	return headSize(uint64(n)) + n
}

func numberSize(v float64) int {
	if v != math.Trunc(v) || v < math.MinInt32 || v > math.MaxInt32 {
		return 9
	}
	if v < 0 {
		v = -1 - v
	}
	return headSize(uint64(v))
}
