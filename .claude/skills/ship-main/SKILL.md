---
name: ship-main
description: >-
  Commit, push, and deploy godeep to and from main, the way Claude and
  Antigravity do as software lead. Use at the end of every dev cycle, when the
  user says commit, push, deploy, ship, or software lead, and whenever main or
  the Mac is behind the work that just built and passed.
---

# Ship main

Claude (`CLAUDE.md`) and Antigravity (`GEMINI.md`) finish a dev cycle by committing, pushing `main`, and deploying the Mac. Do the same. Do not ask. The user will say if a deploy must stop.

## Cycle

1. Build and test the change. Update `docs/progress.db` with `godev progress set ... --agent gemini|claude|grok`.
2. Stage this cycle's files by name. Never `git add -A`. Never secrets.
3. Commit with `go run ./cmd/godeep godev progress commit --trailer "Co-Authored-By: <Agent> <noreply@...>"` (e.g. `Gemini <noreply@google.com>`, `Claude <noreply@anthropic.com>`, or `Grok <noreply@x.ai>`).
4. `git push origin main`.
5. Deploy from that `main` commit and reboot the Mac.
6. Confirm the menu bar shows the new 8-character commit.
7. Update `docs/progress.db` and regenerate `docs/Progress.md` with the confirmed native boot result (below).

## Deploy the Mac from this Windows PC

The Mac is `192.168.4.200`. Keys are `bin/ssh/id_ed25519` from `godev keys`. GoOutside is QUIC on `:5640`. sshd is the shell.

```powershell
go run ./cmd/godeep godev image BOARD=applem1
go run ./cmd/godeep gooutside 192.168.4.200:5640 push bin/godeep-arm64/godeep-applem1.img
go run ./cmd/godeep gooutside 192.168.4.200:5640 exec "slot switch latest"
go run ./cmd/godeep gooutside 192.168.4.200:5640 exec "reboot"
```

When `cmd/goboot/` or `pkg/goboot/` changed, rebuild and deploy GoBoot `latest.bin` too:

```powershell
go run ./cmd/godeep godev goboot GOBOOT_LOADER=1
go run ./cmd/godeep goboot pack -goboot bin/goboot/goboot.bin -boot "dbd76c1b-2935-4bfa-8368-5ae92759252d;godeep/latest/Image.gz;-;-" -o bin/goboot/latest.bin
go run ./cmd/godeep gooutside 192.168.4.200:5640 put bin/goboot/latest.bin BOOTGODEEP1:godeep/latest.bin
go run ./cmd/godeep gooutside 192.168.4.200:5640 exec "slot switch latest"
```

`GODEEPDATA:/goboot/goboot.conf` defaults the boot menu to `godeep/latest/Image.gz`. An A/B `slot install` alone does not change what the menu boots. Put the new image in **latest**, switch `boot.bin` to latest, then reboot.

USB-C, when the cable is up: `REBOOT=1 go run ./cmd/godeep godev push`.

## Verify and update `docs/Progress.md`

```powershell
go run ./cmd/godeep gooutside 192.168.4.200:5640 exec "slot; uptime; dmesg | grep -i -E 'godeep 0.1.0|loader stage'"
go run ./cmd/godeep gooutside 192.168.4.200:5640 shot bin/gooutside-shot.jpg
```

The bar pill is the running commit. `slot` shows which image is on disk. Both must match the commit just pushed. A new `latest` timestamp with an old bar means the Mac has not rebooted.

After verifying the boot, record confirmed native results in `docs/progress.db` and regenerate `docs/Progress.md` (never edit `docs/Progress.md` by hand):

```powershell
go run ./cmd/godeep godev progress set DRIVER "CAPABILITY" --agent gemini|claude|grok --native "YYYY-MM-DD HH:MM" --notes "evidence from boot log/shot"
go run ./cmd/godeep godev progress md
go run ./cmd/godeep godev progress commit --trailer "Co-Authored-By: <Agent> <noreply@...>"
git push origin main
```

For multi-boot verification cycles (`godev hwloop multiboot 192.168.4.200 godeep` or `godeep,omarchy,macos`), `godev hwloop multiboot` runs `godev progress set` and `godev progress md` automatically after each target boot.

## From main

If local `main` is behind `origin/main`, fast-forward first, then rebuild and deploy that commit. Do not deploy an uncommitted tree and call it main.
