# GROK.md: godeep

Instructions for Grok working in this repository. The full project rules, build commands and constraints are in [`CLAUDE.md`](CLAUDE.md) (identical in substance to [`GEMINI.md`](GEMINI.md)); read it first and follow it as if it were written here. The rules below are repeated because they are the ones most often broken.

## No fake hardware

No fake hardware. Never write, keep or use anything that stands in for hardware: register models (no `mmio.Fake`, it's deleted), device or firmware models, simulated coprocessors, mailboxes, buses, NICs, disks, RAM disks, disk images used as disks, displays, framebuffers, physical memory, fake `/proc` or `/sys` trees, test-only roots, mocking libraries, or replays of recorded traffic standing in for the other side. Real environments are the test environments: **Parallels counts as real** (`make parallels`, `make check`), so does the Mac (`make native`) and the host OS. Code that no real environment can run yet is written without a stand-in, and its untested state is said plainly in its status doc (`docs/mac/NativeMac.md` for the Mac) and the progress log (`tools/progress-log.sh`): "not tested against real X; needs Y". Never call fake-backed results "tested". Pure logic (parsers, encoders, protocol arithmetic, algorithms on plain data) may have host tests, which still run 50× under the race detector. Enforced: `go run ./tools/nofakes` runs first in `make test` and in the pre-commit hook; a software-only double of godeep's own software goes in `tools/nofakes/allow.txt` with its reason, and only the user adds entries. The procedure for finding and removing fakes: skill `no-fakes`.

## The rest, in brief

- Every kernel API takes `context.Context` first and returns promptly when it's cancelled.
- No bare `go` statements in kernel or program code: `p.Go(fn)`.
- Platform code only in `board/*`; `kernel/*` never imports `board/*`.
- `docs/TargetMyMacProgress.log` is append-only: add entries only with `tools/progress-log.sh`.
- Commit only when the user asks.
- Tests start with `go test`, one directory and build tag per target (`docs/Testing.md`): `make test` (host, pure logic), `make check` (Parallels, `tests/parallels`), `make check-omarchy` (Omarchy on this Mac), `make check-native` (a native boot's log).
- Native Mac status and plan: `docs/mac/NativeMac.md`. Package tour: `docs/os/Layout.md`.
