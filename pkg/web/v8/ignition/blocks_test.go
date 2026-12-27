package ignition

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"godeep/pkg/web/v8/ast"
)

// The counters must not change where the debugger can stop, nor keep it from
// recognizing the code that runs.
func TestBlocksKeepBreaks(t *testing.T) {
	for _, name := range []string{"blocks.js", "blocks2.js", "blk3.mjs"} {
		text, err := os.ReadFile("../../devtools/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var said [2]string
		for i, on := range []bool{false, true} {
			opts := ast.Options{Blocks: on}
			var run *BytecodeArray
			if strings.HasSuffix(name, ".mjs") {
				prog, err := ast.ParseModuleWith(string(text), opts)
				if err != nil {
					t.Fatal(err)
				}
				m := CompileModule(prog, name)
				m.Init.Src().Opts = opts
				run = m.Body
				run.SubFuncs = append(run.SubFuncs, m.Init.SubFuncs...)
			} else {
				prog, err := ast.ParseWith(string(text), opts)
				if err != nil {
					t.Fatal(err)
				}
				run = CompileScript(prog, name, ast.Options{})
				run.Src().Opts = opts
			}
			d := DebugScript(run.Src())
			if d == nil {
				t.Fatal(name, ": no debug code")
			}
			var out strings.Builder
			n := 0
			var walk func(ba *BytecodeArray)
			walk = func(ba *BytecodeArray) {
				ba.Prepare()
				f := d.Find(ba)
				if f == nil {
					fmt.Fprintf(&out, "%s: not found\n", ba.Name) // code without a place of its own
					return
				}
				if on != (len(ba.Blocks) > 0) && !(ba.fn == nil && ba.IsClass) { // no source has a default constructor
					t.Errorf("%s: the function at %d has %d counters", name, ba.Start(), len(ba.Blocks))
				}
				fmt.Fprintf(&out, "%s %d:", ba.Name, ba.Start())
				for _, b := range f.Breaks {
					fmt.Fprint(&out, " ", b.At, b.Kind, b.Stmt)
					n++
				}
				out.WriteByte('\n')
				for _, s := range ba.SubFuncs {
					walk(s)
				}
			}
			walk(run)
			if n < 20 {
				t.Errorf("%s: only %d places", name, n)
			}
			said[i] = out.String()
		}
		a, b := strings.Split(said[0], "\n"), strings.Split(said[1], "\n")
		for i := range min(len(a), len(b)) {
			if a[i] != b[i] {
				t.Errorf("%s\n plain %s\ncounted %s", name, a[i], b[i])
			}
		}
	}
}
