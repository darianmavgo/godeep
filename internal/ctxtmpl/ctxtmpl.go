// Package ctxtmpl is the contextual escaping shared by godeep's markup
// template packages (xaml/template, qml/template, swiftui/template), done
// the way html/template does it: the template's parse tree is walked once,
// the text between actions is scanned to know where each action lands
// (element text, an attribute value, a string literal, code), and each
// action's pipeline gets one more command, the escaper for that place. So
// data can never change the structure of the markup a native UI loads.
//
// Each language supplies its own lexical states (Lang); the walk, the
// branch checks and the rewriting are here.
package ctxtmpl

import (
	"fmt"
	"text/template"
	"text/template/parse"
)

// State is a language's lexical state between two actions. Zero is the
// start state (element content, top-level code).
type State int

// Lang is one markup language's escaping rules.
type Lang struct {
	Name string // for errors: "xaml", "qml", "swiftui"
	// Next scans text, which starts in state s, and returns the state at
	// its end.
	Next func(s State, text string) (State, error)
	// Escaper is the escaping function for an action in state s ("" with
	// an error when no action may appear there, e.g. inside a tag name or
	// a comment).
	Escaper func(s State) (string, error)
	// End reports whether a template may end in state s (a string literal
	// or attribute left open may not).
	End func(s State) bool
	// After is the state after an action's output in state s (nil: s).
	// An XML attribute's value is no longer at its start once an action
	// wrote into it.
	After func(s State) State
	// Join is the state after a branch that may end in a or b (ok false:
	// an error). Nil: only equal states join. XML joins "an attribute's
	// value, at its start" with "past its start" to the start, so the
	// stricter escaping holds either way.
	Join func(a, b State) (State, bool)
}

func (l Lang) join(a, b State) (State, bool) {
	if a == b {
		return a, true
	}
	if l.Join != nil {
		return l.Join(a, b)
	}
	return a, false
}

// Error is an escaping failure, positioned like a template error.
type Error struct {
	Template string
	Line     int
	Msg      string
}

func (e *Error) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", e.Template, e.Line, e.Msg)
	}
	return e.Template + ": " + e.Msg
}

type escaper struct {
	lang Lang
	tree *parse.Tree
}

// Escape rewrites every template defined in t's set. Each starts in the
// start state; a {{template}} call is allowed only where the start state
// holds, so every template is escaped once, the same for every caller.
func Escape(t *template.Template, lang Lang) error {
	for _, tt := range t.Templates() {
		if tt.Tree == nil || tt.Tree.Root == nil {
			continue
		}
		e := &escaper{lang: lang, tree: tt.Tree}
		s, err := e.list(0, tt.Tree.Root)
		if err != nil {
			return err
		}
		if lang.End != nil && !lang.End(s) {
			return e.errorf(tt.Tree.Root, "template ends inside an unfinished %s construct (state %d)", lang.Name, s)
		}
	}
	return nil
}

func (e *escaper) errorf(n parse.Node, format string, args ...any) error {
	line := 0
	if n != nil && e.tree != nil {
		loc, _ := e.tree.ErrorContext(n)
		fmt.Sscanf(afterColon(loc), "%d", &line)
	}
	return &Error{Template: e.tree.ParseName, Line: line, Msg: fmt.Sprintf(format, args...)}
}

// afterColon turns "name:LINE:COL" into "LINE:COL".
func afterColon(loc string) string {
	for i := 0; i < len(loc); i++ {
		if loc[i] == ':' {
			return loc[i+1:]
		}
	}
	return loc
}

func (e *escaper) list(s State, l *parse.ListNode) (State, error) {
	if l == nil {
		return s, nil
	}
	var err error
	for _, n := range l.Nodes {
		if s, err = e.node(s, n); err != nil {
			return s, err
		}
	}
	return s, nil
}

func (e *escaper) node(s State, n parse.Node) (State, error) {
	switch n := n.(type) {
	case *parse.TextNode:
		ns, err := e.lang.Next(s, string(n.Text))
		if err != nil {
			return s, e.errorf(n, "%v", err)
		}
		return ns, nil
	case *parse.ActionNode:
		if len(n.Pipe.Decl) > 0 {
			return s, nil // {{$x := ...}} prints nothing
		}
		name, err := e.lang.Escaper(s)
		if err != nil {
			return s, e.errorf(n, "%v", err)
		}
		n.Pipe.Cmds = append(n.Pipe.Cmds, &parse.CommandNode{
			NodeType: parse.NodeCommand,
			Pos:      n.Pos,
			Args:     []parse.Node{parse.NewIdentifier(name).SetTree(nil).SetPos(n.Pos)},
		})
		if e.lang.After != nil {
			return e.lang.After(s), nil
		}
		return s, nil
	case *parse.IfNode:
		return e.branch(s, n, &n.BranchNode)
	case *parse.WithNode:
		return e.branch(s, n, &n.BranchNode)
	case *parse.RangeNode:
		after, err := e.list(s, n.List)
		if err != nil {
			return s, err
		}
		if j, ok := e.lang.join(s, after); !ok || j != s {
			return s, e.errorf(n, "{{range}} body ends in a different %s context than it starts in", e.lang.Name)
		}
		if n.ElseList != nil {
			if after, err = e.list(s, n.ElseList); err != nil {
				return s, err
			}
			if j, ok := e.lang.join(s, after); !ok || j != s {
				return s, e.errorf(n, "{{range}} else ends in a different %s context", e.lang.Name)
			}
		}
		return s, nil
	case *parse.TemplateNode:
		if s != 0 {
			return s, e.errorf(n, "{{template %q}} is only allowed where the template's start context holds", n.Name)
		}
		return s, nil
	case *parse.CommentNode, *parse.BreakNode, *parse.ContinueNode:
		return s, nil
	case *parse.ListNode:
		return e.list(s, n)
	}
	return s, e.errorf(n, "unexpected node %T", n)
}

func (e *escaper) branch(s State, n parse.Node, b *parse.BranchNode) (State, error) {
	a, err := e.list(s, b.List)
	if err != nil {
		return s, err
	}
	c := s
	if b.ElseList != nil {
		if c, err = e.list(s, b.ElseList); err != nil {
			return s, err
		}
	}
	j, ok := e.lang.join(a, c)
	if !ok {
		return s, e.errorf(n, "branches end in different %s contexts", e.lang.Name)
	}
	return j, nil
}
