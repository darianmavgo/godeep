# Everything godeep keeps is in SQLite

godeep keeps **one** database: `GODEEPDATA:godeep/godeep.db`. Wi-Fi networks, Bluetooth bonds, environment variables, config files and every package's own data are all stored in it. godeep has no other config files, JSON state files or dotfiles. Code: `pkg/settings`.

| What | Namespace | SQL view | Go | Shell |
|---|---|---|---|---|
| Wi-Fi networks | `wifi.networks` | `wifi_networks` | `settings.Of[brcmfmac.Network](st, settings.WiFiNetworks)` | `wifi save`, `wifi auto` |
| Bluetooth bonds (LE keys, link keys) | `bluetooth.bonds` | `bluetooth_bonds` | `settings.Of[bluetooth.Bond](st, settings.BluetoothBonds)` | `bt pair`, `bt import`, `bt forget` |
| Environment variables | `env` | `env` | `st.Env`, `st.SetEnv`, `st.UnsetEnv` | `setenv NAME VALUE`, `setenv -u NAME` |
| Config files (`godeep.conf`, `rc`, …) | `config.files` | `config_files` | `st.ReadConfig`, `st.WriteConfig` | `settings cat NAME`, `settings put NAME VOLUME:PATH`, `source settings:rc` |
| Any package's own data | `pkg.<import path>` | `packages` | `settings.ForPackage[T](st, "godeep/apps/foo")` | `settings ls pkg.godeep/apps/foo` |
| Everything, summarised | – | `namespaces` | `st.Namespaces` | `settings` |

## Where it is

| From | Path |
|---|---|
| godeep | `GODEEPDATA:godeep/godeep.db` |
| Omarchy (Linux on this Mac) | `/mnt/godeepdata/godeep/godeep.db` |
| macOS | `/Volumes/GODEEPDATA/godeep/godeep.db` |
| godeep-hosted | its GODEEPDATA directory (`board/hosted`) + `godeep/godeep.db` |

It is an ordinary SQLite 3 file, so any `sqlite3` can open it:

```
sqlite3 /mnt/godeepdata/godeep/godeep.db '.tables'
sqlite3 /mnt/godeepdata/godeep/godeep.db 'SELECT addr, name, source FROM bluetooth_bonds'
sqlite3 /mnt/godeepdata/godeep/godeep.db 'SELECT ssid FROM wifi_networks'
```

And from godeep's shell:

```
settings                                  # namespaces, item counts, last change
settings sql 'SELECT * FROM env'          # read-only
settings sql -w "DELETE FROM settings WHERE ns = 'pkg.godeep/apps/foo'"   # one transaction
setenv EDITOR micro                       # every new shell has $EDITOR
settings put godeep.conf GODEEPDATA:new.conf
```

## Schema

```sql
CREATE TABLE settings (
  ns      TEXT NOT NULL,                              -- namespace
  key     TEXT NOT NULL,
  value   TEXT NOT NULL CHECK (json_valid(value)),    -- JSON
  updated TEXT NOT NULL,                              -- RFC 3339, UTC
  PRIMARY KEY (ns, key)
) WITHOUT ROWID;
-- + one view per kind of data (the table above)
```

`PRAGMA user_version` is the schema version (2 today). `pkg/settings` `migrations` is append-only. Each migration can be run again safely, and runs inside the first write transaction. A godeep that finds a newer version reads the database but never writes it (`ErrNewer`).

## How it is used

- **One transaction per call.** Each `Store` call opens the database, runs one transaction and closes it. A `Store` holds no connection and can be shared. Writes are `BEGIN IMMEDIATE`. Two writers on one volume (the Bluetooth host and a shell, say) exclude each other through `pkg/sqlvfs`'s per-volume lock table, and readers never see half a write. `Replace` swaps a whole namespace atomically.
- **Kill works.** Every call takes a `context.Context`. `SetInterrupt(ctx)` stops a query when the Proc is killed.
- **Files go in once.** `Store.ImportFile` moves a file into the database and renames it `.imported`. The database copy is then the only one used. This covers JSON files from before the database (`bonds.json`, `networks.json`, where database keys win) and config files dropped on GODEEPDATA from macOS or Linux (`godeep/godeep.conf`, `godeep/rc`, where the file wins). confd imports them at boot. On a read-only volume the files are used as they are.
- **Writing from Linux.** `tools/btbond` and `tools/wifinet` write the same file from Omarchy through `board/hosted` and the same `pkg/settings` code.
- **Privacy.** Nothing is encrypted. Wi-Fi passphrases and Bluetooth keys are readable by anything that mounts GODEEPDATA.

## Adding a new kind of data

1. Use `settings.ForPackage[T](st, "<your import path>")`. For data shared across packages, add a namespace constant in `pkg/settings`.
2. If people will look at it, append a migration that adds a view named for it.
3. Don't write a file of your own to keep state. If an older file exists, import it with `ImportFile`.

## Tests

`pkg/settings` (views, typed tables, env, config files, `Query` read-only vs `-w` atomicity, migration from v1, `ErrNewer`, `ImportFile`, two stores writing at once), `apps/sh` `TestSettingsCmd` (the `settings`, `setenv` and `source settings:` commands, and saved env reaching new shells in both runners) and `kernel` `TestConfigFilesInDB` are host tests, run with `-race -count=50`. They use `fs/memfs` volumes through the real `pkg/sqlvfs` and the real SQLite. confd's boot path has not been run on the Mac or Parallels yet.
