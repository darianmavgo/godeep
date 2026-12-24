package gomium

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"godeep/pkg/settings"
	"godeep/pkg/web/mode"
)

// AboutModes reports whether the switches ask about the browser's modes, and
// not for a page.
func (o *CLIOptions) AboutModes() bool {
	return o.Modes || o.Gaps || o.ChooseMode != "" || o.Compare
}

// RunModes answers them from godeep.db (st; nil: from what is built in).
func RunModes(ctx context.Context, o *CLIOptions, st *settings.Store, out io.Writer) error {
	if o.ChooseMode != "" {
		if st == nil {
			return fmt.Errorf("there is no godeep.db to keep the choice in; --mode=%s is for one time", o.ChooseMode)
		}
		if err := st.ChooseBrowserMode(ctx, o.ChooseMode); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "The choice %s is kept, but Gomium starts in %s for now; --mode=%s is for one launch.\n", o.ChooseMode, mode.Today, o.ChooseMode); err != nil {
			return err
		}
	}
	t, err := st.BrowserModes(ctx)
	if err != nil {
		return err
	}
	now, err := st.BrowserMode(ctx, "")
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	if o.Modes {
		for _, m := range t.Modes {
			mark := " "
			if m.Name == now.Name {
				mark = "*"
			}
			fmt.Fprintf(w, "%s %s\t%s\t%s\n", mark, m.Name, cmp.Or(m.Parent, "-"), m.About)
		}
	}
	if two := o.CompareModes; o.Compare {
		a, b := two[0], two[1]
		if a == "" {
			if a, b = mode.Default, now.Name; a == b {
				b = "native"
			}
		}
		diff, err := t.Compare(a, b, mode.Platform())
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "\t%s\t%s\n", a, b)
		long := diff[:0:0]
		for _, d := range diff {
			x, y := cmp.Or(d.A, "(empty)"), cmp.Or(d.B, "(empty)")
			if len(x) > 60 || len(y) > 60 { // too long for columns
				x, y = "below", "below"
				long = append(long, d)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", d.Name, x, y)
		}
		for _, d := range long {
			fmt.Fprintf(w, "%s\n  %s: %s\n  %s: %s\n", d.Name, a, cmp.Or(d.A, "(empty)"), b, cmp.Or(d.B, "(empty)"))
		}
		fmt.Fprintf(w, "%d of %d values differ\n", len(diff), len(t.Keys))
	}
	if o.Gaps {
		fmt.Fprintln(w, "In the table (partly, not used yet: not as Chromium; fixed: on purpose)")
		for _, k := range t.Keys {
			if k.Used != "used" {
				fmt.Fprintf(w, "%s\t%s\t%s\n", k.Name, k.Used, k.Note)
			}
		}
		ds := mode.Differences()
		if len(ds) > 0 {
			fmt.Fprintf(w, "\nMeasured on the same pages, against %s\nwhat\tChrome\tGomium\n", ds[0].Reference)
		}
		for _, d := range ds {
			fmt.Fprintf(w, "%s\t%s\t%s\n", d.What, short(d.Chrome), short(d.Gomium))
		}
	}
	return w.Flush()
}

func short(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:57]) + "..."
	}
	return cmp.Or(s, "-")
}
