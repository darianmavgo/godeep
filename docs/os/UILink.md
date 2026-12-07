# UILink: godeep as the engine of a native UI

A native UI process (SqlSwift on macOS, Swift/SwiftUI) runs `godeep-hosted` as its **engine** and talks to it over one private byte stream. No network stack, no port, no name in the filesystem.

```
SqlSwift.app (UI)                                godeep-hosted (engine)
 GoDeepEngine.launch                             -headless -ui-fd 3
   socketpair(AF_UNIX) ── fd 3, inherited ──▶   board/hosted uiLink() → kernel.Board.UILink
   call / cancel  ─────────────────────────▶    uilinkd Proc: pkg/uilink.Server
   ◀──────────────────── reply / event          handlers: hello, ping, exec, logs
   close(fd) ─────────── EOF ───────────────▶   godeep powers off
   ◀────────────────────  EOF  ◀──────────────  engine exited or crashed
```

| Piece | Where |
|---|---|
| Protocol, server, Go client | `pkg/uilink` (portable, host-tested 50× with `-race` over a real socketpair) |
| Engine service (`uilinkd` Proc, the methods) | `kernel/uilink.go` |
| Inherited fd → `Board.UILink` | `board/hosted/uilink_unix.go`, flag `godeep-hosted -ui-fd N` (env `GODEEP_UI_FD`) |
| Go UI side, reference + debugging | `tools/uictl`: `go run ./tools/uictl -engine bin/darwin-arm64/godeep-hosted 'ps'` |
| Swift UI side | sqlswift `Sources/GoDeepLink/GoDeepEngine.swift`, check with `swift run godeeplink 'ps'` |

Status 2026-12-06: the Go side was run end to end on Linux (Omarchy, `tools/uictl` → `godeep-hosted`): hello, streamed `exec`, error replies, and power-off about 4 ms after the UI closes the link. The Go side has not run on macOS yet. **The Swift side has never been compiled** (it was written on Linux, where there is no Swift toolchain). First check on the Mac: `make macapp` in godeep, then `swift build && swift run godeeplink 'echo hi' ps` in sqlswift.

## Why an inherited AF_UNIX socketpair

What macOS offers for two processes on one machine, and why this one won:

| Mechanism | Verdict |
|---|---|
| **`socketpair(AF_UNIX)` inherited by the child** | **Chosen.** Full duplex, kernel-buffered, no name anyone else can open (no port, no path), and lifetime is free: either side exiting or crashing is EOF on the other. Pure Go on the engine side (no cgo), plain POSIX on the Swift side. It can later carry descriptors (`SCM_RIGHTS`) for bulk data. It is not the network stack: AF_UNIX never touches IP. |
| TCP/UDP on loopback (incl. QUIC) | Rejected: a port any local process can connect to, so it needs authentication, and congestion/loss machinery that does nothing locally. |
| Named Unix socket (path) | Only for a UI that attaches to an engine it did not start (not needed yet). A path is discoverable, so check the peer with `getpeereid`/`LOCAL_PEERPID`. |
| Pipes (stdin/stdout or `mkfifo`) | Work, but they are one-way (two are needed), stdout is the engine's console log, FIFOs have names in the filesystem, and they can't pass descriptors. |
| Mach ports / XPC | The most native choice on macOS, but Go reaches them only through cgo (the hosted build has no cgo on macOS), and they are macOS-only, where the link should also run on Linux. Reconsider only for an XPC service bundled in the app. |
| Shared memory (`mmap`) | For bulk data only, alongside a control channel: pass the descriptor over the socket. |
| The SQLite database | Already the channel for **state** (godeep.db, FileStudio's `data_version` polling). It suits durable facts, not requests/replies or streams. Use both: the link for calls and events, the database for anything that must outlive either process. |

## The protocol (version 1)

- **Frame:** 4-byte big-endian length, then that many bytes of JSON. At most 16 MiB (`MaxFrame`). One `write` per frame.
- **Message:** `{"t": type, "id": n, "m": method, "p": params, "r": result, "e": error}`
  - `call` (UI → engine): `id`, `m`, `p`. Ids are unique per link and start at 1.
  - `reply` (engine → UI): `r` or `e`. Always the **last** message about that id.
  - `event` (engine → UI): `m`, `p`, and the `id` of the call it belongs to (a stream). Events are sent before that call's reply. `id` 0 means an unsolicited notice.
  - `cancel` (UI → engine): the call's context ends; its reply still comes, with an error.
  - Unknown `t` values are ignored, so newer peers can add some.
- **Hello first:** the first call is `hello` `{"proto":1,"name":"sqlswift"}`. The engine refuses any other call before it and replies `{"proto":1,"name":"godeep","version":...}`. A different `proto` is refused.
- **Methods now:** `ping`; `exec {"cmd": line}` (godeep shell; output as `out {"data": text}` events, UTF-8 safe across writes; reply `{"ok":true}` or the error); `logs` → `{"text": kernel log}`.

## Rules (best practices)

1. **The UI owns the engine's lifetime.** The UI spawns the engine and the engine never outlives it: link EOF → power-off (`kernel.Boot`). Stdin EOF does not stop an engine started by a UI. A UI crash needs no cleanup code: the kernel closes the UI's end.
2. **Keep only the child's copy of the link open.** The UI's end is close-on-exec, the child's end is closed in the UI right after spawn, and on macOS the spawn uses `POSIX_SPAWN_CLOEXEC_DEFAULT`, so no other descriptor leaks either. A leaked copy would hide EOF: neither side would ever see the other go.
3. **The engine never calls the UI and waits.** The engine sends replies, call events and notices. A blocked UI must not stall the engine's work beyond the send queue (64 frames). The engine does not hold the UI's state.
4. **Every call is cancellable**, and a cancelled handler returns promptly (kernel rule). Swift task cancellation sends `cancel`, and Go `ctx` cancellation does the same.
5. **Backpressure, not unbounded queues.** `Emit` blocks when the queue is full. A producer of high-rate updates (progress, cursor positions) merges or drops them itself before emitting, keeping only the latest.
6. **Frames are for control, not bulk.** Large results go in a SQLite database (godeep.db or the document itself: the UI already reads SQLite in constant time) or, later, a descriptor passed over the socket (`SCM_RIGHTS`: a file, a shared-memory segment). Send the path or handle, not the rows.
7. **Plain JSON objects, additive changes.** New fields and methods don't bump `Proto`. Changing a field's meaning does. Decoders ignore unknown fields.
8. **One goroutine owns each direction.** In the engine, one writer goroutine owns the socket's write side and the read loop owns the read side. Every goroutine is started with the `uilinkd` Proc's `p.Go` (`Server.Go`), so `ps` accounts for them. A refused `p.Go` becomes a `busy` reply.
9. **A panicking handler is an error reply,** not a dead link: one bad request must not cut the UI off from the engine.
10. **Never let a write signal kill the UI.** Set `SO_NOSIGPIPE` on the UI's end, so a write to a dead engine is an error. (Go already returns `EPIPE` for non-stdio descriptors.)
11. **Validate the descriptor.** `godeep-hosted` refuses a `-ui-fd` that is not an AF_UNIX socket, and unsets `GODEEP_UI_FD` so nothing it starts inherits the idea.

## Next

- Run `godeeplink` and `uictl` on the Mac, fix what the Swift compiler finds, and add a `tests/`-style check that runs `uictl` against the real binary.
- Methods SqlSwift needs from the engine: open a database through godeep's `pkg/sqlvfs`, query with keyset paging, notices for `data_version` changes, settings in godeep.db. Each one is a handler in `kernel/uilink.go`.
- Descriptor passing (`SCM_RIGHTS`) for bulk data, with `net.UnixConn.WriteMsgUnix` on the engine side.
- A supervisor in the app, like FileStudio's `WorkerSupervisor`: restart with backoff, status in the UI.
- Engines started by a UI still start sshd and gooutside on the host network. Those are separate services, not this link. Add a flag to turn them off if the app should open no ports at all.
