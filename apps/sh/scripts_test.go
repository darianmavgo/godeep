package sh

import (
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"

	_ "godeep/apps/coreutils" // sleep, echo, ... as in the image
	"godeep/kernel/prog"
)

func isProgram(name string) bool { _, ok := prog.Lookup(name); return ok }

// Every built-in script line must parse the way source runs it: one line
// at a time, through mvdan unless it's a godeep-native line, and every
// command it names must exist in the image.
func TestBuiltinScripts(t *testing.T) {
	ents, err := builtinScripts.ReadDir("scripts")
	if err != nil || len(ents) == 0 {
		t.Fatalf("no built-in scripts: %v", err)
	}
	for _, e := range ents {
		name := strings.TrimSuffix(e.Name(), ".sh")
		b, err := builtinScript(name)
		if err != nil {
			t.Fatal(err)
		}
		for n, line := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if needsLegacy(line) {
				if strings.Contains(line, "#") {
					t.Errorf("%s:%d: no comments on a %q line (godeep's own parser)", name, n+1, line)
				}
				continue
			}
			f, err := syntax.NewParser().Parse(strings.NewReader(line), "")
			if err != nil {
				t.Errorf("%s:%d: %v", name, n+1, err)
				continue
			}
			syntax.Walk(f, func(x syntax.Node) bool {
				c, ok := x.(*syntax.CallExpr)
				if !ok || len(c.Args) == 0 {
					return true
				}
				cmd := c.Args[0].Lit()
				if _, ok := builtins[cmd]; !ok && !isProgram(cmd) && cmd != "echo" && cmd != "test" {
					t.Errorf("%s:%d: no command %q in the image", name, n+1, cmd)
				}
				return true
			})
		}
	}
	if _, err := builtinScript("GODEEPDATA:nextboot"); err == nil {
		t.Error("a VOLUME:PATH must not resolve to a built-in script")
	}
}
