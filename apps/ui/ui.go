// Package ui registers the `ui` godeep program: a concise shell DSL for
// launching live SwiftUI widgets and App scenes from godeep's shell.
package ui

import (
	"context"
	"fmt"
	"io"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"github.com/darianmavgo/hostui/uidsl"
	swiftui "github.com/darianmavgo/hostui/swiftui/template"
)

func init() {
	prog.Register(prog.Program{
		Name:  "ui",
		Usage: "ui <dsl | swiftui>: push live SwiftUI widgets or App scenes to the native UI",
		Main:  run,
	})
}

func run(ctx context.Context, p *proc.Proc) error {
	var src string
	switch {
	case len(p.Args) > 0 && (p.Args[0] == "-h" || p.Args[0] == "--help"):
		fmt.Fprintln(p.Stdout, usage)
		return nil
	case len(p.Args) > 0 && p.Args[0] == "show":
		fmt.Fprintln(p.Stdout, uidsl.Get())
		return nil
	case len(p.Args) > 0:
		src = strings.Join(p.Args, " ")
	default:
		if p.Stdin == nil {
			fmt.Fprintln(p.Stdout, usage)
			return nil
		}
		b, err := io.ReadAll(p.Stdin)
		if err != nil {
			return err
		}
		src = string(b)
	}

	markup := uidsl.Expand(src)
	if _, err := swiftui.ParseDoc(markup); err != nil {
		return fmt.Errorf("ui: invalid swiftui markup: %w", err)
	}
	uidsl.Set(markup)
	fmt.Fprintln(p.Stdout, "ui: pushed to live view")
	return nil
}

const usage = `usage: ui <dsl | swiftui>   (or pipe DSL on stdin; 'ui show' prints current markup)

Shell DSL commands (separate with ';' or newlines):
  win "Title" [420x260]     spawn a dynamic NSWindow (close block with 'end')
  panel "Title" [300x180]   spawn a floating HUD NSPanel
  menubar "Label" [icon]    add a live MenuBarExtra in the macOS menu bar
  alert "Title" "Message"   pop a native NSAlert
  badge "42"                set the Dock icon badge (empty clears)
  h1 "Heading"              title text
  text "Body"               body text
  caption "Note"            secondary caption
  label "Text" [sf.symbol]  SF Symbol + label
  btn "Click" [id]          prominent button
  toggle "Label" on|off     switch toggle
  slider 64 [0..100]        slider
  gauge "CPU" 72 [green]    circular gauge
  progress "Build" 0.8      linear progress bar
  input "Placeholder" [id]  text field
  divider                   horizontal divider
  clear                     reset live view

Raw SwiftUI (starting with an uppercase view/scene name) is passed through as-is.`
