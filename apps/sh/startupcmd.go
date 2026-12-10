package sh

import (
	"context"
	"errors"
	"fmt"
	"text/tabwriter"

	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

func init() {
	builtins["startup"] = builtin{
		"startup: what starts once the boot is done (the startup_services table: wifi, then tailscale), in the order init's startd runs it",
		startupCmd,
	}
}

func startupCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: startup   (change rows with: settings sql -w \"UPDATE startup_services SET enabled = 0 WHERE name = 'tailscale'\")")
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	all, err := st.StartupServices(ctx)
	if err != nil {
		return err
	}
	waves, skipped := settings.StartupOrder(all)
	w := tabwriter.NewWriter(env.out(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "WAVE\tNAME\tRUN\tAFTER\tDELAY\tNOTE")
	for i, wave := range waves {
		for _, v := range wave {
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%v\t%s\n", i, v.Name, v.Run, v.After, v.Delay, v.Note)
		}
	}
	for _, v := range all {
		if !v.Enabled {
			fmt.Fprintf(w, "off\t%s\t%s\t%s\t%v\t%s\n", v.Name, v.Run, v.After, v.Delay, v.Note)
		} else if why := skipped[v.Name]; why != "" {
			fmt.Fprintf(w, "skip\t%s\t%s\t%s\t%v\t%s\n", v.Name, v.Run, v.After, v.Delay, why)
		}
	}
	return w.Flush()
}
