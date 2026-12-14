package sh

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/gdl"
)

func init() {
	builtins["ui"] = builtin{"ui [show|set|import|check|reset|rm …]: the desktop's UI documents (.gdl) in godeep.db; ui with no arguments lists them", uiCmd}
}

const uiUsage = `usage: ui                              the UI documents in godeep.db (bar, …)
       ui show NAME                    a document as .gdl text
       ui set NAME NODE PROP VALUE…    change one declaration (VALUE as in .gdl: 40px, #7aa2f7, "text";
                                       PROP:STATE for a state, bind, on-click; no VALUE removes it)
       ui import PATH                   store a .gdl file (replaces the document it names)
       ui check PATH                    parse a .gdl file and report, without storing it
       ui reset NAME                   put the built-in document back
       ui rm NAME                      forget a document
       ui kinds                        the node kinds and their properties
The desktop re-reads its documents every second: a change shows up on screen by itself.
Tables: ui_doc, ui_node, ui_bind, ui_action; view ui_tree (settings sql 'SELECT * FROM ui_tree').`

func uiCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	out := env.out()
	if len(args) == 1 && args[0] == "kinds" {
		for _, k := range gdl.KindNames() {
			fmt.Fprintf(out, "%-8s %s\n", k, strings.Join(gdl.PropNames(k), " "))
		}
		fmt.Fprintf(out, "states   :%s\nevents   on-%s\nsignals ", strings.Join(gdl.States, " :"), strings.Join(gdl.Events, " on-"))
		for _, s := range sortedSignals() {
			fmt.Fprintf(out, " %s", s)
		}
		fmt.Fprintln(out)
		return nil
	}
	if len(args) == 2 && args[0] == "check" {
		d, err := uiReadFile(ctx, env, args[1])
		if err != nil {
			return err
		}
		n := 0
		d.Root.Walk(func(*gdl.Node, *gdl.Node) { n++ })
		fmt.Fprintf(out, "%s: document %q, %d nodes: ok\n", args[1], d.Name, n)
		return nil
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		docs, err := st.UIDocs(ctx)
		if err != nil {
			return err
		}
		if len(docs) == 0 {
			fmt.Fprintln(out, "no UI documents yet (the desktop stores its built-in ones when it starts)")
			return nil
		}
		fmt.Fprintf(out, "%-12s %-8s %5s  %s\n", "NAME", "SOURCE", "NODES", "UPDATED")
		for _, d := range docs {
			fmt.Fprintf(out, "%-12s %-8s %5d  %s\n", d.Name, d.Source, d.Nodes, d.Updated.Local().Format(time.DateTime))
		}
		return nil
	case len(args) == 2 && args[0] == "show":
		d, err := st.UIDoc(ctx, args[1])
		if err != nil {
			return err
		}
		fmt.Fprint(out, gdl.Format(d))
		return nil
	case len(args) >= 4 && args[0] == "set":
		d, err := st.UIDoc(ctx, args[1])
		if err != nil {
			return err
		}
		n := d.Root.Find(args[2])
		if n == nil {
			return fmt.Errorf("ui: %s has no node %q", args[1], args[2])
		}
		if err := n.Set(args[3], strings.Join(args[4:], " ")); err != nil {
			return fmt.Errorf("ui: %s %s: %w", args[1], args[2], err)
		}
		if err := st.SaveUIDoc(ctx, d); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %s %s\n", args[1], args[2], strings.TrimSpace(args[3]+": "+strings.Join(args[4:], " ")))
		return nil
	case len(args) == 2 && args[0] == "import":
		d, err := uiReadFile(ctx, env, args[1])
		if err != nil {
			return err
		}
		if err := st.SaveUIDoc(ctx, d); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: stored as document %q\n", args[1], d.Name)
		return nil
	case len(args) == 2 && args[0] == "reset":
		d, err := wm.Doc(args[1])
		if err != nil {
			return err
		}
		if err := st.DeleteUIDoc(ctx, args[1]); err != nil {
			return err
		}
		if _, err := st.SeedUIDoc(ctx, d); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: the built-in document again\n", args[1])
		return nil
	case len(args) == 2 && args[0] == "rm":
		return st.DeleteUIDoc(ctx, args[1])
	}
	return errors.New(uiUsage)
}

func uiReadFile(ctx context.Context, env Env, arg string) (*gdl.Doc, error) {
	fsys, rel, err := openPath(ctx, env, arg)
	if err != nil {
		return nil, err
	}
	b, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return nil, err
	}
	return gdl.Parse(string(b))
}

func sortedSignals() []string {
	var out []string
	for name, fields := range gdl.Signals {
		s := name
		if len(fields) > 0 {
			s += "(" + strings.Join(fields, ",") + ")"
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
