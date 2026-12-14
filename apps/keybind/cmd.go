package keybind

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"godeep/pkg/settings"
)

// Usage is the one-line help string registered in the shell and CLI.
const Usage = "keybind [status | ls | show [PROFILE] | <PROFILE> [--target host|godeep|both] | apply <PROFILE> [--target host|godeep|both] | set PROFILE COMBO --send|--action VAL [--when SCOPE] [--fallback ACTION] [--desc TEXT] | rm PROFILE COMBO | unbind PROFILE COMBO | clone SRC DST | rm-profile PROFILE | preview [PROFILE] | reset [PROFILE]]: manage and apply keybinding profiles (stored in godeep.db) for GoDeep and the host OS"

// HostApplyResult describes what applying a profile to the host OS did.
type HostApplyResult struct {
	Applied bool
	Summary string
	Path    string
}

// Run executes the keybind app command against st and writes output to out.
// It is shared verbatim between the GoDeep shell builtin and the `godeep keybind`
// CLI subcommand so both targets have identical behavior (skill: one-app).
func Run(ctx context.Context, st *settings.Store, out io.Writer, args []string) error {
	if err := Seed(ctx, st); err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "status" {
		return runStatus(ctx, st, out)
	}
	switch args[0] {
	case "-h", "--help", "help":
		return runHelp(out)
	case "ls", "list":
		return runList(ctx, st, out)
	case "show":
		name := ""
		if len(args) > 1 {
			name = args[1]
		}
		return runShow(ctx, st, out, name)
	case "preview":
		name := ""
		if len(args) > 1 {
			name = args[1]
		}
		return runPreview(ctx, st, out, name)
	case "apply", "use":
		if len(args) < 2 {
			return fmt.Errorf("usage: keybind apply <profile> [--target host|godeep|both]")
		}
		return runApply(ctx, st, out, args[1:])
	case "set", "add":
		return runSet(ctx, st, out, args[1:])
	case "rm", "del":
		return runRemoveRule(ctx, st, out, args[1:])
	case "unbind":
		return runUnbind(ctx, st, out, args[1:])
	case "clone", "cp":
		return runClone(ctx, st, out, args[1:])
	case "rm-profile", "delete-profile":
		return runDeleteProfile(ctx, st, out, args[1:])
	case "reset":
		name := ""
		if len(args) > 1 {
			name = args[1]
		}
		names, err := Reset(ctx, st, name)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "reset profile(s) in godeep.db: %s\n", strings.Join(names, ", "))
		return nil
	default:
		// Shorthand: `keybind macos` or `keybind macos --target host`
		return runApply(ctx, st, out, args)
	}
}

func runHelp(out io.Writer) error {
	fmt.Fprintln(out, "keybind — manage and apply keybinding profiles (stored in godeep.db)")
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "Usage:")
	fmt.Fprintln(out, "  keybind                                   Show active profile and host status")
	fmt.Fprintln(out, "  keybind <profile> [--target host|godeep|both]")
	fmt.Fprintln(out, "                                            Activate and apply a profile")
	fmt.Fprintln(out, "  keybind ls                                List profiles in godeep.db")
	fmt.Fprintln(out, "  keybind show [profile]                    Show rules and unbinds in a profile")
	fmt.Fprintln(out, "  keybind preview [profile]                 Print generated Omarchy bindings.lua")
	fmt.Fprintln(out, "  keybind set PROFILE COMBO --send|--action VAL [--when SCOPE] [--fallback ACT] [--desc TEXT]")
	fmt.Fprintln(out, "                                            Add or update a binding in godeep.db")
	fmt.Fprintln(out, "  keybind rm PROFILE COMBO                  Remove a binding from a profile")
	fmt.Fprintln(out, "  keybind unbind PROFILE COMBO              Add a host keybinding to delete")
	fmt.Fprintln(out, "  keybind clone SRC DST                     Copy a profile to customize it")
	fmt.Fprintln(out, "  keybind rm-profile PROFILE                Delete a profile from godeep.db")
	fmt.Fprintln(out, "  keybind reset [profile]                   Restore built-in profile defaults")
	return nil
}

func runStatus(ctx context.Context, st *settings.Store, out io.Writer) error {
	p, a, err := ActiveProfile(ctx, st)
	if err != nil {
		return err
	}
	target := a.Target
	if target == "" {
		target = "auto"
	}
	fmt.Fprintf(out, "active profile: %s (target: %s)\n", p.Name, target)
	if p.Description != "" {
		fmt.Fprintf(out, "description:    %s\n", p.Description)
	}
	fmt.Fprintf(out, "rules:          %d bindings, %d unbinds\n", len(p.Bindings), len(p.Unbinds))
	if note := HostStatusNote(); note != "" {
		fmt.Fprintf(out, "host:           %s\n", note)
	}
	return nil
}

func runList(ctx context.Context, st *settings.Store, out io.Writer) error {
	profiles, err := List(ctx, st)
	if err != nil {
		return err
	}
	_, active, _ := ActiveProfile(ctx, st)
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ACTIVE\tPROFILE\tRULES\tUNBINDS\tDESCRIPTION")
	for _, p := range profiles {
		mark := ""
		if p.Name == active.Profile {
			mark = "*"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%s\n", mark, p.Name, len(p.Bindings), len(p.Unbinds), p.Description)
	}
	return tw.Flush()
}

func runShow(ctx context.Context, st *settings.Store, out io.Writer, name string) error {
	p, err := loadProfileOrActive(ctx, st, name)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Profile: %s\n", p.Name)
	if p.Description != "" {
		fmt.Fprintf(out, "Description: %s\n", p.Description)
	}
	if len(p.Unbinds) > 0 {
		fmt.Fprintf(out, "Unbinds (%d): %s\n", len(p.Unbinds), strings.Join(p.Unbinds, ", "))
	}
	fmt.Fprintln(out, "")
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "COMBO\tWHEN\tDOES\tFALLBACK\tDESCRIPTION")
	for _, r := range p.Bindings {
		does := r.Action
		if r.Send != "" {
			does = "send " + r.Send
		}
		fb := r.FallbackAction
		if r.FallbackSend != "" {
			fb = "send " + r.FallbackSend
		}
		when := r.When
		if when == "" {
			when = "always"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Combo, when, does, fb, r.Description)
	}
	return tw.Flush()
}

func runPreview(ctx context.Context, st *settings.Store, out io.Writer, name string) error {
	p, err := loadProfileOrActive(ctx, st, name)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, RenderOmarchyLua(p))
	return err
}

func runApply(ctx context.Context, st *settings.Store, out io.Writer, args []string) error {
	var profileName string
	var targetRaw string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--target" || a == "-t":
			if i+1 >= len(args) {
				return fmt.Errorf("keybind: %s requires a value (host, godeep, or both)", a)
			}
			i++
			targetRaw = args[i]
		case strings.HasPrefix(a, "--target="):
			targetRaw = strings.TrimPrefix(a, "--target=")
		case strings.HasPrefix(a, "-t="):
			targetRaw = strings.TrimPrefix(a, "-t=")
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("keybind: unknown flag %q", a)
		default:
			if profileName == "" {
				profileName = a
			} else if targetRaw == "" {
				targetRaw = a
			} else {
				return fmt.Errorf("keybind: unexpected argument %q", a)
			}
		}
	}
	if profileName == "" {
		return fmt.Errorf("usage: keybind <profile> [--target host|godeep|both]")
	}
	target, err := NormalizeTarget(targetRaw)
	if err != nil {
		return err
	}
	p, ok, err := Get(ctx, st, profileName)
	if err != nil {
		return err
	}
	if !ok {
		all, _ := List(ctx, st)
		var names []string
		for _, pr := range all {
			names = append(names, pr.Name)
		}
		return fmt.Errorf("keybind: unknown profile %q (available: %s)", profileName, strings.Join(names, ", "))
	}

	effTarget := target
	if effTarget == TargetAuto {
		effTarget = defaultApplyTarget()
	}

	if effTarget == TargetGoDeep || effTarget == TargetBoth {
		if err := SetActive(ctx, st, Active{Profile: p.Name, Target: effTarget}); err != nil {
			return err
		}
		fmt.Fprintf(out, "godeep: active keybinding profile set to %q in godeep.db\n", p.Name)
	}
	if effTarget == TargetHost || effTarget == TargetBoth {
		if effTarget == TargetHost {
			// Record active choice in godeep.db too so `keybind status` stays accurate.
			if err := SetActive(ctx, st, Active{Profile: p.Name, Target: effTarget}); err != nil {
				return err
			}
		}
		res, err := ApplyHost(ctx, p)
		if err != nil {
			return err
		}
		if res.Summary != "" {
			fmt.Fprintln(out, res.Summary)
		}
	}
	return nil
}

func runSet(ctx context.Context, st *settings.Store, out io.Writer, args []string) error {
	if len(args) < 4 {
		return fmt.Errorf("usage: keybind set PROFILE COMBO --send|--action VAL [--when SCOPE] [--fallback ACTION] [--fallback-send COMBO] [--desc TEXT]")
	}
	profName := args[0]
	combo := args[1]
	r := Rule{Combo: combo}
	for i := 2; i < len(args); i++ {
		switch args[i] {
		case "--send":
			if i+1 >= len(args) {
				return fmt.Errorf("keybind set: --send requires a value")
			}
			i++
			r.Send = args[i]
		case "--action":
			if i+1 >= len(args) {
				return fmt.Errorf("keybind set: --action requires a value")
			}
			i++
			r.Action = args[i]
		case "--when":
			if i+1 >= len(args) {
				return fmt.Errorf("keybind set: --when requires a value")
			}
			i++
			r.When = args[i]
		case "--fallback":
			if i+1 >= len(args) {
				return fmt.Errorf("keybind set: --fallback requires a value")
			}
			i++
			r.FallbackAction = args[i]
		case "--fallback-send":
			if i+1 >= len(args) {
				return fmt.Errorf("keybind set: --fallback-send requires a value")
			}
			i++
			r.FallbackSend = args[i]
		case "--desc":
			if i+1 >= len(args) {
				return fmt.Errorf("keybind set: --desc requires a value")
			}
			i++
			r.Description = args[i]
		default:
			return fmt.Errorf("keybind set: unknown argument %q", args[i])
		}
	}
	p, ok, err := Get(ctx, st, profName)
	if err != nil {
		return err
	}
	if !ok {
		n, err := NormalizeName(profName)
		if err != nil {
			return err
		}
		p = Profile{Name: n, Description: "Custom profile"}
	}
	if err := p.SetRule(r); err != nil {
		return err
	}
	if err := Put(ctx, st, p); err != nil {
		return err
	}
	fmt.Fprintf(out, "saved %s in profile %q (run `keybind %s` to apply)\n", r.Combo, p.Name, p.Name)
	return nil
}

func runRemoveRule(ctx context.Context, st *settings.Store, out io.Writer, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: keybind rm PROFILE COMBO")
	}
	p, ok, err := Get(ctx, st, args[0])
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("keybind: unknown profile %q", args[0])
	}
	removed, err := p.RemoveRule(args[1])
	if err != nil {
		return err
	}
	if !removed {
		return fmt.Errorf("keybind: no binding for %q in profile %q", args[1], p.Name)
	}
	if err := Put(ctx, st, p); err != nil {
		return err
	}
	fmt.Fprintf(out, "removed %s from profile %q\n", args[1], p.Name)
	return nil
}

func runUnbind(ctx context.Context, st *settings.Store, out io.Writer, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: keybind unbind PROFILE COMBO")
	}
	p, ok, err := Get(ctx, st, args[0])
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("keybind: unknown profile %q", args[0])
	}
	nc, err := p.AddUnbind(args[1])
	if err != nil {
		return err
	}
	if err := Put(ctx, st, p); err != nil {
		return err
	}
	fmt.Fprintf(out, "added unbind %s to profile %q\n", nc, p.Name)
	return nil
}

func runClone(ctx context.Context, st *settings.Store, out io.Writer, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: keybind clone SRC DST")
	}
	src, ok, err := Get(ctx, st, args[0])
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("keybind: unknown profile %q", args[0])
	}
	dstName, err := NormalizeName(args[1])
	if err != nil {
		return err
	}
	dst := src
	dst.Name = dstName
	dst.Description = fmt.Sprintf("Cloned from %s", src.Name)
	if err := Put(ctx, st, dst); err != nil {
		return err
	}
	fmt.Fprintf(out, "cloned %q -> %q in godeep.db\n", src.Name, dst.Name)
	return nil
}

func runDeleteProfile(ctx context.Context, st *settings.Store, out io.Writer, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: keybind rm-profile PROFILE")
	}
	n, err := NormalizeName(args[0])
	if err != nil {
		return err
	}
	if err := Delete(ctx, st, n); err != nil {
		return err
	}
	fmt.Fprintf(out, "deleted profile %q from godeep.db\n", n)
	return nil
}

func loadProfileOrActive(ctx context.Context, st *settings.Store, name string) (Profile, error) {
	if name == "" {
		p, _, err := ActiveProfile(ctx, st)
		return p, err
	}
	p, ok, err := Get(ctx, st, name)
	if err != nil {
		return Profile{}, err
	}
	if !ok {
		return Profile{}, fmt.Errorf("keybind: unknown profile %q", name)
	}
	return p, nil
}
