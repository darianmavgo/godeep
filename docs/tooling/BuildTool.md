# The build tool: `cmd/gd`

godeep's build and dev workflow is a Go program, `cmd/gd`. The Makefile is a 40-line shim that forwards to it:

```
make parallels PD_CPUS=4     ==  go run ./cmd/gd parallels PD_CPUS=4
make native install          ==  go run ./cmd/gd native install     (one run: install sees native did it)
make help / make vars        ==  gd help / gd vars
```

Why: godeep now has to build and run on every major OS and architecture (`make everywhere64`: 29 hosted targets plus the two bare-metal images), and the workflow should run there too, with no `sh`, `awk`, `sed`, `dd`, mtools, `shasum`, `ssh-keygen` or `air`. It follows the same rule as the rest of godeep: what can be Go is Go, and anything that is configuration, a key or a cache goes in SQLite.

## Variables

`gd vars` lists every variable, its value and where the value came from. A variable comes from, first to last:

1. `VAR=value` arguments (`gd parallels PD_CPUS=4`, or `make parallels PD_CPUS=4`, which the shim passes through the environment)
2. the environment (`PD_CPUS=4 gd parallels`)
3. the host's godeep.db, namespace `dev.build` (`gd config set PD_CPUS 4`, `gd config unset PD_CPUS`, `gd config list`; SQL view `dev_build`)
4. the default in `cmd/gd/vars.go`. Host-dependent defaults are computed in Go: `PD_CPUS` is the host's cores minus 2, `PD_MEM` is 62% of its RAM.

`gd config set` refuses names that aren't in the table, so a typo doesn't become a setting that nothing reads. On a host, godeep.db is in `fs/hostdir.UserData()` (`~/.config/GoDeep/User Data/godeep/godeep.db` on Linux). godeep-hosted, gofar and `gd` share it.

## Keys

The dev SSH keys live in godeep.db, namespace `dev.ssh`: `host_ed25519` and `id_ed25519` (each with a `.pub`), `known_hosts` and `authorized_keys.extra`. `gd keys` (which `kernel`, `image` and `macapp` depend on) does the following:
- On the first run, it imports the old `bin/ssh/` files.
- It makes missing keys with `x/crypto/ssh` (OpenSSH format, like `ssh-keygen`).
- It merges back lines that other programs added to `bin/ssh/known_hosts` and `authorized_keys.extra` (`tools/lan-ssh.sh`).
- It writes the keys out where a file is required: `apps/sshd/keys/` for `go:embed`, and `bin/ssh/` for `ssh -i`, `tools/pdlook` and `tests/parallels`. If a file differs from the database, the database wins.

`gd ssh` and `gd ssh-parallels` are a pure-Go client. It uses an interactive pty, or `CMD='ps'` for one command, and accepts a new host key the way `StrictHostKeyChecking=accept-new` does, recording it in `dev.ssh`.

## What's Go now, and what isn't

| Was | Now |
|---|---|
| `ssh-keygen`, `cp`/`cat`/`cmp` for keys | `gd keys` (keys.go) |
| `nc -z`, `ssh -i …`, sed/grep on the Parallels DHCP leases | `gd ssh` (ssh.go) |
| `mformat`, `mmd`, `mcopy`, `mdel` (mtools) on the boot disk | `fs/fat.Format` and `fs/fat` writes (parallels.go) |
| `dd conv=notrunc` | `io.Copy` into the disk image |
| `sysctl`/`awk` for PD_CPUS/PD_MEM | `runtime.NumCPU`, `/proc/meminfo` or `sysctl hw.memsize` |
| shell loops and `shasum -a 256` for `qlink-dist`/`debug-dist`/`gofar-all` | `crossBuild` and `crypto/sha256` |
| recursive `make -j` for `everywhere64` | a goroutine per build, bounded by the core count, with an ok/skip/FAIL table |
| `air` with `.air*.toml`, `tools/air-parallels.sh` | `gd hot`, `hot-gofar`, `hot-hosted`, `qlink-hot`, `logrecv-hot` (hot.go: polls file times, rebuilds, restarts) |
| `tools/progress-log.sh` (sh, head, cmp) | `gd progress` (progress.go). The script and `tools/hot-windows.ps1` are one-line wrappers. |

Still outside Go, because nothing in Go can replace these:
- `prlctl` and `prl_disk_tool` (Parallels)
- `diskutil`, `bless` and `ioreg` (macOS): `tools/godeep-partition.sh`, `tools/wififw.sh`, `gd adt`
- `mount` and `asahi-bless` (Omarchy): `tools/omarchy/native.sh`, which `gd native`, `slot`, `slots` and `promote` run
- tracefs and debugfs (the Omarchy capture kit)
- `clang` and `lld-link` for the UEFI loader `tools/efiboot/efiboot.c`
- `mkfs.fat` and `mkfs.ext4` in `tools/mktestfs.sh`. These are kept on purpose: the real tools are the oracle.

## What's tested

- **Host tests** (pure logic, `-race -count=50`): variable names, progress-log parts and the append-only check, `known_hosts` line merging, and the DHCP lease lookup.
- **Run on Linux arm64 (Omarchy):**
  - `gd help`, `vars`, `config set/get/unset`, and the precedence order with arguments, environment and godeep.db.
  - `gd keys` imported the existing `bin/ssh` keys and left every file byte-identical.
  - `gd ssh CMD=uptime` against a running godeep-hosted.
  - `make kernel BOARD=applem1` and `make everywhere64`: 29 ok, 3 cgo skips, both images.
  - `gd hot-gofar`: rebuilt and restarted on a change.
  - `gd progress --check` agrees with the old script.
- **Not tested yet** (they need a Mac with Parallels Desktop):
  - `gd parallels`, `parallels-setup`, `parallels-data`, `efiboot`, `ssh-parallels`.
  - Formatting a new boot disk with `fs/fat.Format`. It runs only after `gd clean`. Before that, the existing disk is written through `fs/fat`, not mtools.
  - Run `make parallels` and `make check` on the Mac before trusting them.
  - `gd native` on macOS (`godeep-partition.sh`) is not tested either. On Omarchy it runs the same `native.sh` the Makefile did.
- **Format checked by hand only:** `fs/fat.Format`'s output was checked with dosfstools' `fsck.fat` and `fatlabel` on a host while it was being written. No test is kept, because nofakes rightly treats a formatted image read back as a disk as a stand-in disk.
