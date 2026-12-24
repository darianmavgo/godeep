package sh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"godeep/kernel/block"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

// Everything the shell keeps between boots (Wi-Fi networks, Bluetooth
// bonds, environment variables, config files, any package's own data) is
// in ONE SQLite database: GODEEPDATA:godeep/godeep.db (pkg/settings).
// `settings` shows and changes it; `setenv` is its env namespace.

func init() {
	builtins["settings"] = builtin{"settings [ls NS | get NS KEY | set NS KEY VALUE | rm NS KEY | sql [-w] SQL | cat NAME | put NAME PATH | import PATH]: godeep's SQLite database (/Volumes/GODEEPDATA/godeep/godeep.db): Wi-Fi, Bluetooth, env, config files, packages", settingsCmd}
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

// waitGodeepData waits up to maxWait for a real (non-memfs) GODEEPDATA volume
// to mount while storage drivers are still starting at boot. On hosts or tests
// with no pending storage drivers, it returns immediately.
func waitGodeepData(ctx context.Context, env Env, maxWait time.Duration) (vfs.Volume, error) {
	vol, err := godeepData(ctx, env)
	if err != nil || vol.Type() != "memfs" || env.Dev == nil || maxWait <= 0 {
		return vol, err
	}
	deadline := time.Now().Add(maxWait)
	var readyGrace time.Time
	for time.Now().Before(deadline) {
		pending, hasDisk := StorageBootState(env.Dev)
		if !pending {
			if !hasDisk {
				return vol, nil
			}
			// Give logd a short window (up to 250ms) to mount GODEEPDATA after the
			// block device becomes ready, then stop waiting (e.g. Parallels with no
			// GODEEPDATA partition).
			if readyGrace.IsZero() {
				readyGrace = time.Now().Add(250 * time.Millisecond)
			}
			if time.Now().After(readyGrace) {
				return vol, nil
			}
		} else {
			readyGrace = time.Time{}
		}
		t := time.NewTimer(30 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return vol, err
		}
		if v, verr := godeepData(ctx, env); verr == nil {
			vol = v
			if vol.Type() != "memfs" {
				return vol, nil
			}
		}
	}
	return vol, nil
}

// StorageBootState reports whether the driver of a disk is still starting, and
// whether a disk is ready.
func StorageBootState(mgr *dev.Manager) (pending, hasDisk bool) {
	for _, s := range mgr.List() {
		if _, ok := s.Service.(block.Device); ok && s.State == dev.Ready {
			hasDisk = true
		}
		isStorage := strings.HasPrefix(s.Name, "nvme") ||
			strings.HasPrefix(s.Name, "ans") ||
			strings.HasPrefix(s.Name, "sart") ||
			strings.HasPrefix(s.Name, "sdhci")
		if isStorage && (s.State == dev.Starting || s.State == dev.Waiting || s.State == dev.Restarting) {
			pending = true
		}
	}
	return pending, hasDisk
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
       settings put NAME VOLUME:PATH     store a file as config file NAME (yaml, toml, json, xml, ini, csv, txt are projected into tables)
       settings import VOLUME:PATH       read that file once and store it the same way, under its path
       settings cache                    the cache table's namespaces and sizes, and the hash table (gomium's HTTP cache)
       settings cache prune NS BYTES     evict NS's least recently used entries down to BYTES (e.g. 50M)
       settings cache clear NS           empty cache namespace NS (hash: gomium's HTTP cache)
       settings targets NS               every target's value of NS's keys ("" is every platform)
       settings -for TARGET ls|get|set|rm …   as target TARGET (darwin, darwin/arm64, godeep/arm64):
                                         ls and get show what it reads; set and rm change its own value`

// settingsViews are the database's views, one per kind of data.
const settingsViews = "namespaces, settings_all, settings_by_target, target_settings, wifi_networks, bluetooth_bonds, env, fs_paths, config_files, packages, dev_build, dev_ssh, cache_usage, hash_usage, claude_auth, grok_auth, antigravity_auth, ai_auth, ai_sessions, focus_block, focus_allow, focus_session, focus_config, clock_config, tailscale_config, ui_targets, wasm_apps, desktop_prefs, notifications, trash, screenshot_list, file_index_usage, net_setup"

func settingsCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	out := env.out()
	if len(args) == 0 {
		return settingsOverview(ctx, out, st)
	}
	// -for TARGET: values for another platform, as Go builds for one.
	var forT *settings.Target
	if len(args) >= 3 && args[0] == "-for" {
		t, err := settings.ParseTarget(args[1])
		if err != nil {
			return err
		}
		forT, st, args = &t, st.As(t), args[2:]
	}
	switch {
	case args[0] == "targets" && len(args) == 2 && forT == nil:
		items, err := st.ListTargets(ctx, args[1])
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "KEY\tTARGET\tVALUE\tUPDATED")
		for _, it := range items {
			tgt := it.Target
			if tgt == "" {
				tgt = "(all)"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", it.Key, tgt, shownValue(args[1], it.Key, it.Value), it.Updated.Format("2006-01-02 15:04"))
		}
		return tw.Flush()
	case args[0] == "set" && len(args) >= 4 && forT != nil && settings.ScopeOf(args[1]) == settings.ForAll:
		return st.PutFor(ctx, *forT, args[1], args[2], settingsValue(strings.Join(args[3:], " ")))
	case args[0] == "rm" && len(args) == 3 && forT != nil && settings.ScopeOf(args[1]) == settings.ForAll:
		return st.DeleteFor(ctx, *forT, args[1], args[2])
	case args[0] == "ls" && len(args) == 2:
		items, err := st.List(ctx, args[1])
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		for _, it := range items {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", it.Key, shownValue(args[1], it.Key, it.Value), it.Updated.Format("2006-01-02 15:04"))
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
		fmt.Fprintf(out, "%s\n", shownValue(args[1], args[2], it.Value))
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
	case args[0] == "cache":
		return settingsCache(ctx, out, st, args[1:])
	case args[0] == "put" && len(args) == 3:
		fsys, rel, err := openPath(ctx, env, args[2])
		if err != nil {
			return err
		}
		b, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}
		if err := st.ImportDocument(ctx, args[1], b); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %d bytes in %s (config.files)\n", args[1], len(b), st.Path())
		return nil
	case args[0] == "import" && len(args) == 2:
		fsys, rel, err := openPath(ctx, env, args[1])
		if err != nil {
			return err
		}
		b, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}
		if err := st.ImportDocument(ctx, rel, b); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %d bytes in %s (config.files)\n", rel, len(b), st.Path())
		return nil
	}
	return errors.New(settingsUsage)
}

// shownValue is a value as the lists show it: a private key only by what it is.
func shownValue[V ~string | ~[]byte](ns, key string, v V) string {
	if ns == settings.GoShareConfig && key == "identity" {
		return `"(this device's private key)"`
	}
	return string(v)
}

// settingsCache is `settings cache …`: the blob cache table.
func settingsCache(ctx context.Context, out io.Writer, st *settings.Store, args []string) error {
	switch {
	case len(args) == 0:
		u, err := st.CacheUsage(ctx)
		if err != nil {
			return err
		}
		h, err := st.Hash().Total(ctx)
		if err != nil {
			return err
		}
		if len(u) == 0 && h.Entries == 0 {
			fmt.Fprintln(out, "cache: empty")
			return nil
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAMESPACE\tENTRIES\tBYTES")
		for _, c := range u {
			fmt.Fprintf(tw, "%s\t%d\t%s\n", c.NS, c.Entries, humanBytes(c.Bytes))
		}
		if h.Entries > 0 {
			fmt.Fprintf(tw, "hash (gomium http)\t%d\t%s\n", h.Entries, humanBytes(h.Bytes))
		}
		return tw.Flush()
	case args[0] == "prune" && len(args) == 3:
		max, err := parseBytes(args[2])
		if err != nil {
			return err
		}
		n, err := st.Cache(args[1]).Prune(ctx, max)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "cache %s: evicted %d\n", args[1], n)
		return nil
	case args[0] == "clear" && len(args) == 2 && args[1] == "hash":
		return st.Hash().Clear(ctx)
	case args[0] == "clear" && len(args) == 2:
		return st.Cache(args[1]).Clear(ctx)
	}
	return errors.New(settingsUsage)
}

// parseBytes reads a size: 1048576, 512K, 50M, 2G.
func parseBytes(s string) (int64, error) {
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "K"):
		mult, s = 1<<10, strings.TrimSuffix(s, "K")
	case strings.HasSuffix(s, "M"):
		mult, s = 1<<20, strings.TrimSuffix(s, "M")
	case strings.HasSuffix(s, "G"):
		mult, s = 1<<30, strings.TrimSuffix(s, "G")
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("settings: bad size %q (bytes, or a number with K, M or G)", s)
	}
	return n * mult, nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(n)/(1<<10))
	}
	return strconv.FormatInt(n, 10)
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
	case ns == settings.PathsConfig:
		return "standard filesystem paths (Home, Documents)"
	case ns == settings.ConfigFiles:
		return "config files (settings put, godeep.conf, rc)"
	case ns == settings.DevBuild:
		return "dev tool variables (godev config, godev vars)"
	case ns == settings.DevSSH:
		return "dev SSH keys and known_hosts (godev keys, godev ssh)"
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
	// setenv -for TARGET …: a variable for one platform only (a macOS
	// PATH), which every other platform ignores. This shell's own
	// variables change only when TARGET is this platform.
	var forT *settings.Target
	live := env.Sh
	if len(args) >= 3 && args[0] == "-for" {
		t, err := settings.ParseTarget(args[1])
		if err != nil {
			return err
		}
		forT, args = &t, args[2:]
		if h := settings.Here(); t != h && t != h.OS() {
			live = nil
		}
	}
	switch {
	case forT != nil && len(args) == 2 && args[0] == "-u":
		if err := st.DeleteFor(ctx, *forT, settings.Env, args[1]); err != nil {
			return err
		}
		if live != nil {
			live.mu.Lock()
			delete(live.vars, args[1])
			live.mu.Unlock()
		}
		if runtime.GOOS == "godeep" {
			_ = os.Unsetenv(args[1])
		}
		return nil
	case forT != nil && len(args) >= 2:
		if !settings.ValidEnvName(args[0]) {
			return fmt.Errorf("setenv: bad variable name %q", args[0])
		}
		v := strings.Join(args[1:], " ")
		if err := st.PutFor(ctx, *forT, settings.Env, args[0], v); err != nil {
			return err
		}
		if live != nil {
			live.set(args[0], v)
		}
		if runtime.GOOS == "godeep" {
			_ = os.Setenv(args[0], v)
		}
		return nil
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
		if runtime.GOOS == "godeep" {
			_ = os.Unsetenv(args[1])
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
		if runtime.GOOS == "godeep" {
			_ = os.Setenv(args[0], v)
		}
		return nil
	}
	return errors.New("usage: setenv [-for TARGET] [NAME VALUE | -u NAME]   (saved in /Volumes/GODEEPDATA/godeep/godeep.db; TARGET: darwin, godeep/arm64, …)")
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
	if runtime.GOOS == "godeep" {
		for k, v := range m {
			_ = os.Setenv(k, v)
		}
	}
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

// Store is the settings database the shell uses (GODEEPDATA's godeep.db),
// for programs that start shells: init's startd.
func Store(ctx context.Context, env Env) (*settings.Store, error) { return godeepDB(ctx, env) }
