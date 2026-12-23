# The build tool: `cmd/godev`

godeep's build and dev workflow is a Go program, `cmd/godev`. The Makefile is a 40-line shim that forwards to it:

```
make parallels PD_CPUS=4     ==  go run ./cmd/godev parallels PD_CPUS=4
make native deploy           ==  go run ./cmd/godev native deploy     (one run: deploy sees native did it)
make godeep-native           ==  godev godeep-native   (print + build board/applem1 Image)
make deploy ADDR=h:5650      ==  godev deploy ADDR=…  (slot deploy dry-run unless CONFIRM=1)
make help / make vars        ==  godev help / godev vars
```

### GoDeep native build (`make godeep-native`)

This is the OS for Apple Silicon (`board/applem1`), not GoBoot. It prints the exact `go build`, then runs it:

```
GOROOT=$PWD/goos-godeep-goarch-arm64 GOOS=godeep GOARCH=arm64 GOEXPERIMENT=simd,preemptibleloops \
  goos-godeep-goarch-arm64/bin/go build -tags applem1,tamago [-overlay …] -trimpath \
  -ldflags '-s -w -T 0x10100100000 -R 0x1000 -X godeep/kernel.Commit=… -fresh=…' \
  -o bin/godeep-arm64/godeep-applem1.elf ./cmd/godeep
go run ./cmd/godeep mkimage -ram 0x10100000000 -o bin/godeep-arm64/godeep-applem1.img …
```

Needs `make toolchain-godeep` once. `NOFW=1` skips embedded Wi-Fi/BT firmware. Send to a slot with `make deploy` (net push / local mount / ESP).

Why: godeep now has to build and run on every major OS and architecture (`make everywhere64`: 29 hosted targets plus the two bare-metal images), and the workflow should run there too, with no `sh`, `awk`, `sed`, `dd`, mtools, `shasum` or `ssh-keygen` (hot reload is air itself, a Go tool in go.mod). It follows the same rule as the rest of godeep: what can be Go is Go, and anything that is configuration, a key or a cache goes in SQLite.

## Variables

`godev vars` lists every variable, its value and where the value came from. A variable comes from, first to last:

1. `VAR=value` arguments (`godev parallels PD_CPUS=4`, or `make parallels PD_CPUS=4`, which the shim passes through the environment)
2. the environment (`PD_CPUS=4 godev parallels`)
3. the host's godeep.db, namespace `dev.build` (`godev config set PD_CPUS 4`, `godev config unset PD_CPUS`, `godev config list`; SQL view `dev_build`)
4. the default in `cmd/godev/vars.go`. Host-dependent defaults are computed in Go: `PD_CPUS` is the host's cores minus 2, `PD_MEM` is 62% of its RAM.

`godev config set` refuses names that aren't in the table, so a typo doesn't become a setting that nothing reads. On a host, godeep.db is in `fs/hostdir.UserData()` (`~/.config/GoDeep/User Data/godeep/godeep.db` on Linux). godeep-hosted, gofar and `godev` share it.

## Keys

The dev SSH keys live in godeep.db, namespace `dev.ssh`: `host_ed25519` and `id_ed25519` (each with a `.pub`), `known_hosts` and `authorized_keys.extra`. `godev keys` (which `kernel`, `image` and `hosted-run` depend on) does the following:
- On the first run, it imports the old `bin/ssh/` files.
- It makes missing keys with `x/crypto/ssh` (OpenSSH format, like `ssh-keygen`).
- It merges back lines that other programs added to `bin/ssh/known_hosts` and `authorized_keys.extra` (`tools/lan-ssh.sh`).
- It writes the keys out where a file is required: `apps/sshd/keys/` for `go:embed`, and `bin/ssh/` for `ssh -i`, `tools/pdlook` and `tests/parallels`. If a file differs from the database, the database wins.

`godev ssh` and `godev ssh-parallels` are a pure-Go client. It uses an interactive pty, or `CMD='ps'` for one command, and accepts a new host key the way `StrictHostKeyChecking=accept-new` does, recording it in `dev.ssh`.

## What's Go now, and what isn't

| Was | Now |
|---|---|
| `ssh-keygen`, `cp`/`cat`/`cmp` for keys | `godev keys` (keys.go) |
| `nc -z`, `ssh -i …`, sed/grep on the Parallels DHCP leases | `godev ssh` (ssh.go) |
| `mformat`, `mmd`, `mcopy`, `mdel` (mtools) on the boot disk | `fs/fat.Format` and `fs/fat` writes (parallels.go) |
| `dd conv=notrunc` | `io.Copy` into the disk image |
| `sysctl`/`awk` for PD_CPUS/PD_MEM | `runtime.NumCPU`, `/proc/meminfo` or `sysctl hw.memsize` |
| shell loops and `shasum -a 256` for `gooutside-dist`/`debug-dist`/`gofar-all` | `crossBuild` and `crypto/sha256` |
| recursive `make -j` for `everywhere64` | a goroutine per build, bounded by the core count, with an ok/skip/FAIL table |
| `air` with `.air*.toml`, `tools/air-parallels.sh` | air itself, a tool in go.mod (`go tool air`): `godev parallels-hot`, `gofar-hot`, `hosted-hot`, `gooutside-hot`, `logrecv-hot`, `linux-hot`, `macos-hot`, `win11-hot`, `launch OS` start it with their `.air*.toml` (docs/MigratingAir.md). `hot`, `hot-gofar` and `hot-hosted` are aliases |
| `tools/progress-log.sh` (sh, head, cmp) | `godev progress` (progress.go: the frozen log's `--check`; internal/progress: the progress table `set`, `ls`, `md`, `message`, `commit`). The script and `tools/hot-windows.ps1` are one-line wrappers. |

Still outside Go, because nothing in Go can replace these:
- `prlctl` and `prl_disk_tool` (Parallels)
- `diskutil`, `bless` and `ioreg` (macOS): `tools/godeep-partition.sh`, `tools/wififw.sh`, `godev devicetree` (alias `godev adt`, also `godev hardware adt`)
- `mount` and `asahi-bless` (Omarchy): `tools/omarchy/native.sh`, which `godev native`, `slot`, `slots` and `promote` run
- tracefs and debugfs (the Omarchy capture kit)
- `clang` and `lld-link` for the UEFI loader `tools/efiboot/efiboot.c`
- `mkfs.fat` and `mkfs.ext4` in `tools/mktestfs.sh`. These are kept on purpose: the real tools are the oracle.

## What's tested

- **Host tests** (pure logic, `-race -count=50`): variable names, progress-log parts and the append-only check, `known_hosts` line merging, and the DHCP lease lookup.
- **Run on Linux arm64 (Omarchy):**
  - `godev help`, `vars`, `config set/get/unset`, and the precedence order with arguments, environment and godeep.db.
  - `godev keys` imported the existing `bin/ssh` keys and left every file byte-identical.
  - `godev ssh CMD=uptime` against a running godeep-hosted.
  - `make kernel BOARD=applem1` and `make everywhere64`: 29 ok, 3 cgo skips, both images.
  - `godev gofar-hot`: rebuilt and restarted on a change.
  - `godev progress --check` agrees with the old script.
- **Not tested yet** (they need a Mac with Parallels Desktop):
  - `godev parallels`, `parallels-setup`, `parallels-data`, `efiboot`, `ssh-parallels`.
  - Formatting a new boot disk with `fs/fat.Format`. It runs only after `godev clean`. Before that, the existing disk is written through `fs/fat`, not mtools.
  - Run `make parallels` and `make check-parallels` on the Mac before trusting them.
  - `godev native` on macOS (`godeep-partition.sh`) is not tested either. On Omarchy it runs the same `native.sh` the Makefile did.
- **Format checked by hand only:** `fs/fat.Format`'s output was checked with dosfstools' `fsck.fat` and `fatlabel` on a host while it was being written. No test is kept, because nofakes rightly treats a formatted image read back as a disk as a stand-in disk.
