package devtools

import (
	"encoding/hex"
	"errors"
	"strconv"
)

// WebAssembly in the Debugger domain: modules are scripts of one line, whose columns are the
// offsets in the binary.

// tellWasm changes what scriptParsed says for a module.
func (x *script) tellWasm(e map[string]any) {
	i := x.Wasm.Inspect()
	type symbols struct {
		Type string `json:"type"`
		URL  string `json:"externalURL,omitempty"`
	}
	l := []symbols{}
	if x.sourceMap = i.Map; i.Map != "" {
		l = append(l, symbols{"SourceMap", i.Map})
	}
	if i.Dwarf {
		l = append(l, symbols{Type: "EmbeddedDWARF"})
	}
	if i.External != "" {
		l = append(l, symbols{"ExternalDWARF", i.External})
	}
	e["scriptLanguage"], e["codeOffset"], e["debugSymbols"] = "WebAssembly", i.Code, l
	e["endColumn"], e["length"] = len(i.Raw), len(i.Raw)
	e["buildId"], e["sourceMapURL"] = hex.EncodeToString(i.BuildID), i.Map
}

// The longest binary that is sent.
const mostBytecode = (1 << 28) * 3 / 4

func (x *script) bytecode() ([]byte, error) {
	if len(x.Wasm.Raw) > mostBytecode {
		return nil, errors.New("WebAssembly bytecode exceeds the transfer limit")
	}
	return x.Wasm.Raw, nil
}

func (d *debugger) bytecode(c *Call) (any, error) {
	var in struct {
		Script string `json:"scriptId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	x := d.scripts[scriptNumber(in.Script)]
	if x == nil {
		return nil, errors.New("No script for id: " + in.Script)
	}
	if x.Wasm == nil {
		return nil, errors.New("Script with id " + in.Script + " is not WebAssembly")
	}
	b, err := x.bytecode()
	return map[string]any{"bytecode": b}, err
}

// wat is what is left to send of a module's text.
type wat struct {
	Lines []string `json:"lines"`
	At    []int    `json:"bytecodeOffsets"`
}

const watLines = 200_000 // of one answer

func (t *wat) next() wat {
	n := min(len(t.Lines), watLines)
	a := wat{t.Lines[:n], t.At[:n]}
	t.Lines, t.At = t.Lines[n:], t.At[n:]
	return a
}

func (d *debugger) disassemble(c *Call) (any, error) {
	var in struct {
		Script string `json:"scriptId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	x := d.scripts[scriptNumber(in.Script)]
	if x == nil {
		return nil, &Error{Code: invalidParams, Message: "No script for id: " + in.Script}
	}
	if x.Wasm == nil {
		return nil, &Error{Code: invalidParams, Message: "Script with id " + in.Script + " is not WebAssembly"}
	}
	t := x.Wasm.Inspect().Text()
	a := map[string]any{"totalNumberOfLines": len(t.Lines), "functionBodyOffsets": t.Bodies}
	rest := &wat{t.Lines, t.At}
	a["chunk"] = rest.next()
	if len(rest.Lines) > 0 {
		id := strconv.Itoa(d.wats)
		if d.wats++; d.texts == nil {
			d.texts = map[string]*wat{}
		}
		a["streamId"], d.texts[id] = id, rest
	}
	return a, nil
}

func (d *debugger) disassembled(c *Call) (any, error) {
	var in struct {
		Stream string `json:"streamId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	t := d.texts[in.Stream]
	if t == nil {
		return nil, &Error{Code: invalidParams, Message: "No chunks available for stream " + in.Stream}
	}
	if len(t.Lines) == 0 {
		delete(d.texts, in.Stream)
	}
	return map[string]any{"chunk": t.next()}, nil
}
