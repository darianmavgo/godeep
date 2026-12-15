# Hot reload is air

godeep's hot reload is [air](https://github.com/air-verse/air), not a loop of
its own. air is a tool in `go.mod` (`tool github.com/air-verse/air`), so
`go tool air` runs the pinned version on macOS, Linux and Windows with
nothing to install. `go get -tool github.com/air-verse/air@latest` updates it.

An earlier `hotLoop` in `cmd/godev/hot.go` re-implemented air (polling file
times, rebuilding, restarting). It was deleted on 2026-12-10: air already
does this in Go, and keeping a copy of it meant two behaviours to maintain.

## Targets and their configs

godev only starts air and fills in what differs by host (a binary's `.exe`,
its arguments, the arch directory) with air's own flags (`-build.cmd`,
`-build.entrypoint`, `-build.args_bin`).

| Target | Config | What air rebuilds and restarts |
|---|---|---|
| `make launch linux` (`linux-hot`) | `.air.linux.toml` | godeep + godeep-ui (Qt); each build runs `make stop linux` first |
| `make launch macos` (`macos-hot`) | `.air.macos.toml` | godeep + GoDeep.app (Swift); `make stop macos` |
| `make launch win11` (`win11-hot`) | `.air.win11.toml` | godeep.exe + GoDeepUI.exe (WPF); `make stop win11` |
| `make parallels-hot` (alias `make hot`) | `.air.toml` | `make parallels` (reboots the VM; starts clipd) |
| `make gofar-hot` (alias `make hot-gofar`) | `.air.gofar.toml` | `godeep gofar --gui` on 127.0.0.1:8088 |
| `make hosted-hot` (alias `make hot-hosted`) | `.air.hosted.toml` | `godeep` running here |
| `make gooutside-hot` | `.air.gooutside.toml` | `godeep gooutside $GOOUTSIDE_ADDR $GOOUTSIDE_SUB [CMD]` |
| `make logrecv-hot` | `.air.logrecv.toml` | `godeep logrecv` |

`make launch OS` stops the godeep --tray and native windows already running
(older builds) before every start (`make stop OS`), and again on ^C
(`post_cmd`). `HOT=0 make launch OS`, and `make OS-run`, do it once without
air.
