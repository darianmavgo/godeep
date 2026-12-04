package sh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"

	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

// Everything the shell keeps between boots (Wi-Fi networks, Bluetooth
// bonds, environment variables, config files, any package's own data) is
// in ONE SQLite database: GODEEPDATA:godeep/godeep.db (pkg/settings).
// `settings` shows and changes it; `setenv` is its env namespace.

func init() {
	builtins["settings"] = builtin{"settings [ls NS | get NS KEY | set NS KEY VALUE | rm NS KEY | sql [-w] SQL | cat NAME | put NAME VOLUME:PATH]: godeep's SQLite database (GODEEPDATA:godeep/godeep.db): Wi-Fi, Bluetooth, env, config files, packages", settingsCmd}
	builtins["setenv"] = builtin{"setenv [NAME VALUE | -u NAME]: environment variables saved in godeep.db; every new shell starts with them", setenvCmd}
}

// godeepData is the GODEEPDATA volume, where godeep keeps its database.
func godeepData(ctx context.Context, env Env) (vfs.Volume, error) {
	if env.FS == nil {
		return nil, errors.New("no filesystem")
	}
	vol, err := env.FS.Open(ctx, "GODEEPDATA")
	if err != nil {
		return nil, fmt.Errorf("no GODEEPDATA volume (godeep.db, the settings database, is kept there): %w", err)
	}
	return vol, nil
}

func godeepDB(ctx context.Context, env Env) (*settings.Store, error) {
	vol, err := godeepData(ctx, env)
	if err != nil {
		return nil, err
	}
	return settings.Open(vol), nil
}

// importLegacy moves a JSON file from before the database into namespace
// ns, once (pkg/settings ImportFile): keys the database already has keep
// their values, and the file is renamed .imported, so a later empty
// namespace (everything forgotten) doesn't bring it back.
func importLegacy(ctx context.Context, vol vfs.Volume, ns, file string, decode func([]byte) (map[string]any, error)) error {
	_, err := settings.Open(vol).ImportFile(ctx, file, ns, false, decode)
	return err
}

const settingsUsage = `usage: settings                           what godeep.db holds, by namespace
       settings ls NS                    a namespace's keys and values (wifi.networks, bluetooth.bonds, env, config.files, pkg.IMPORT/PATH)
       settings get NS KEY               one value (JSON)
       settings set NS KEY VALUE         store VALUE (JSON; anything else is stored as a string)
       settings rm NS KEY                forget one
       settings sql [-w] SQL             run SQL on godeep.db (-w: may change it; one transaction)
       settings cat NAME                 a config file (godeep.conf, rc)
       settings put NAME VOLUME:PATH     store a file as config file NAME`

// settingsViews are the database's views, one per kind of data.
const settingsViews = "namespaces, wifi_networks, bluetooth_bonds, env, config_files, packages"

func settingsCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	out := env.out()
	if len(args) == 0 {
		return settingsOverview(ctx, out, st)
	}
	switch {
	case args[0] == "ls" && len(args) == 2:
		items, err := st.List(ctx, args[1])
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		for _, it := range items {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", it.Key, it.Value, it.Updated.Format("2006-01-02 15:04"))
		}
		return tw.Flush()
	case args[0] == "get" && len(args) == 3:
		it, ok, err := st.Lookup(ctx, args[1], args[2])
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("settings: no %s in %s", args[2], args[1])
		}
		fmt.Fprintf(out, "%s\n", it.Value)
		return nil
	case args[0] == "set" && len(args) >= 4:
		return st.Put(ctx, args[1], args[2], settingsValue(strings.Join(args[3:], " ")))
	case args[0] == "rm" && len(args) == 3:
		return st.Delete(ctx, args[1], args[2])
	case args[0] == "sql" && len(args) >= 2:
		write := args[1] == "-w"
		q := args[1:]
		if write {
			q = args[2:]
		}
		res, err := st.Query(ctx, strings.Join(q, " "), write)
		if err != nil {
			return err
		}
		printResult(out, res)
		return nil
	case args[0] == "cat" && len(args) == 2:
		b, ok, err := st.ReadConfig(ctx, args[1])
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("settings: no config file %s", args[1])
		}
		_, err = out.Write(b)
		return err
	case args[0] == "put" && len(args) == 3:
		fsys, rel, err := openPath(ctx, env, args[2])
		if err != nil {
			return err
		}
		b, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}
		if err := st.WriteConfig(ctx, args[1], b); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %d bytes in %s (config.files)\n", args[1], len(b), st.Path())
		return nil
	}
	return errors.New(settingsUsage)
}

// settingsValue is VALUE as JSON: itself if it is JSON, else a string.
func settingsValue(s string) any {
	if json.Valid([]byte(s)) {
		return json.RawMessage(s)
	}
	return s
}

func settingsOverview(ctx context.Context, out io.Writer, st *settings.Store) error {
	ns, err := st.Namespaces(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s (SQLite): everything godeep keeps between boots\n", st.Path())
	if len(ns) == 0 {
		fmt.Fprintln(out, "  empty: the first wifi save, bt pair, setenv or settings put makes it")
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  NAMESPACE\tITEMS\tUPDATED\tWHAT")
	for _, n := range ns {
		fmt.Fprintf(tw, "  %s\t%d\t%s\t%s\n", n.Name, n.Items, n.Updated.Format("2006-01-02 15:04"), namespaceWhat(n.Name))
	}
	tw.Flush()
	fmt.Fprintf(out, "views: %s\n", settingsViews)
	fmt.Fprintln(out, "  settings sql 'SELECT * FROM wifi_networks'   (from Linux: sqlite3 /mnt/godeepdata/godeep/godeep.db)")
	return nil
}

func namespaceWhat(ns string) string {
	switch {
	case ns == settings.WiFiNetworks:
		return "Wi-Fi networks (wifi save, wifi auto)"
	case ns == settings.BluetoothBonds:
		return "Bluetooth bonds (bt pair, bt import)"
	case ns == settings.Env:
		return "environment variables (setenv)"
	case ns == settings.ConfigFiles:
		return "config files (settings put, godeep.conf, rc)"
	case strings.HasPrefix(ns, settings.Package("")):
		return "package " + strings.TrimPrefix(ns, settings.Package(""))
	}
	return ""
}

func printResult(out io.Writer, res settings.Result) {
	if len(res.Columns) == 0 {
		return
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(res.Columns, "\t"))
	for _, r := range res.Rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	tw.Flush()
}

func setenvCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		m, err := st.Env(ctx)
		if err != nil {
			return err
		}
		for _, k := range slices.Sorted(maps.Keys(m)) {
			fmt.Fprintf(env.out(), "%s=%s\n", k, m[k])
		}
		return nil
	case len(args) == 2 && args[0] == "-u":
		if err := st.UnsetEnv(ctx, args[1]); err != nil {
			return err
		}
		if env.Sh != nil {
			env.Sh.mu.Lock()
			delete(env.Sh.vars, args[1])
			env.Sh.mu.Unlock()
		}
		return nil
	case len(args) >= 2 && args[0] != "-u":
		v := strings.Join(args[1:], " ")
		if err := st.SetEnv(ctx, args[0], v); err != nil {
			return err
		}
		if env.Sh != nil {
			env.Sh.set(args[0], v)
		}
		return nil
	}
	return errors.New("usage: setenv [NAME VALUE | -u NAME]   (saved in GODEEPDATA:godeep/godeep.db)")
}

// loadSavedEnv starts a shell with the variables saved by setenv. No
// GODEEPDATA (Parallels without a data disk, a test) is no variables.
func loadSavedEnv(ctx context.Context, env Env) error {
	st, err := godeepDB(ctx, env)
	if err != nil || env.Sh == nil {
		return nil
	}
	m, err := st.Env(ctx)
	if err != nil {
		return fmt.Errorf("saved environment (%s): %w", st.Path(), err)
	}
	env.Sh.mu.Lock()
	maps.Copy(env.Sh.vars, m)
	env.Sh.mu.Unlock()
	return nil
}

// configScript is source's settings:NAME: a config file in godeep.db.
func configScript(ctx context.Context, env Env, name string) ([]byte, error) {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return nil, err
	}
	b, ok, err := st.ReadConfig(ctx, name)
	if err == nil && !ok {
		err = fmt.Errorf("no config file %s in %s", name, st.Path())
	}
	return b, err
}
