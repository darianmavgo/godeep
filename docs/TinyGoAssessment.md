# TinyGo vs. Custom `GOOS=godeep` Compiler Assessment

This document compares `godeep`'s custom Go 1.27.4 fork (`goos-godeep-goarch-arm64`) against [TinyGo](https://tinygo.org/) and summarizes what breaks if `godeep` were built with TinyGo.

---

## 1. Technical Differences

| Dimension | `goos-godeep-goarch-arm64` (Current) | TinyGo |
|---|---|---|
| **Compiler backend** | Standard Go SSA compiler (`cmd/compile`) + `cmd/asm` + `cmd/link` (100% pure Go) | Go `go/types` frontend → **LLVM IR** → `lld` (C++ / LLVM dependency) |
| **Runtime & Scheduler** | Full Go M:N GMP scheduler with **SMP** (8 cores on Parallels, 10 cores on Apple M1 Pro) | Lightweight cooperative single-core scheduler (no true SMP) |
| **Garbage Collector** | Concurrent, tri-color mark-and-sweep Go GC tuned for multi-GB RAM | Conservative stop-the-world GC (or leaking/none), tuned for KB–MB MCUs |
| **Standard Library** | Full Go 1.27 stdlib (`net/http`, `crypto/tls`, `reflect`, `runtime/pprof`, `image/*`, `html`) | Partial stdlib; `reflect`, `net/http`, `crypto/tls`, and `runtime/pprof` are incomplete or unsupported |
| **Binary size** | ~13 MB kernel image (negligible on 4–16 GB RAM) | Tens to hundreds of KB (critical on microcontrollers) |
| **Self-hosting inside `godeep`** | Feasible (entire toolchain is pure Go; see [`GoToolchain.md`](GoToolchain.md)) | **Not feasible** (requires porting LLVM + C++ runtime + `lld`) |
| **Bare-metal hooks** | Custom `GOOS=godeep` runtime hooks (`runtime/goos`) + ARM64 assembly (`entry_arm64.s`, `pgtable`) | LLVM target triples + TinyGo machine packages |

---

## 2. What Features in `godeep` Break Under TinyGo

Switching `godeep` to TinyGo would break most of the OS core and userland:

1. **Multi-core SMP (`GOMAXPROCS > 1`)**
   - `board/virt` (8 cores via PSCI) and `board/applem1` (10 cores via spin-table) rely on Go's real M:N GMP scheduler (`runtime.wakep`, per-core `M`/`P`, `goos.Wake`). TinyGo's scheduler is single-core cooperative.
2. **Process Model Accounting (`ps`, `top`, `pprof`)**
   - `kernel/proc.Snapshot()` relies on `runtime/pprof.Do` goroutine labels (`pid`/`proc`) and full `runtime.Stack()` dumps to attribute goroutines to `proc.Proc` PIDs. TinyGo does not support `runtime/pprof` goroutine labels or full runtime stack inspection.
3. **Fault & Panic Containment (`p.Go`)**
   - `godeep` uses `recover()` in `p.Go` so a panicking goroutine kills only its `Proc` rather than the whole kernel. TinyGo's `recover()` support is limited and does not support Go's full runtime signal/fault-to-`sigpanic` path.
4. **Networking Stack (`net/netstack` / gVisor)**
   - `godeep` uses gVisor's `pkg/tcpip` + `gonet` for IPv4, ARP, DHCP, DNS, TCP, UDP, and ICMP. gVisor depends heavily on full Go `sync`, `reflect`, and runtime internals and does not compile under TinyGo.
5. **SSH Server, SFTP, & Outbound SSH Client (`programs/sshd`, `programs/sh/sshcmd.go`)**
   - `golang.org/x/crypto/ssh` and `crypto/tls` (used by `curl`, `get`, `browse`) rely on stdlib `crypto/*`, `math/big`, and `net/http` features that are missing or broken in TinyGo.
6. **POSIX/Bash Shell (`programs/sh` / `mvdan.cc/sh/v3`)**
   - `mvdan.cc/sh/v3/interp` relies on full stdlib `os`, `io/fs`, `reflect`, and `regexp` behavior that fails to build or run under TinyGo.
7. **Self-Hosting the Go Toolchain**
   - Because TinyGo depends on C++ LLVM libraries and `lld`, `godeep` could never compile itself on-device with TinyGo. Our `GOOS=godeep` fork is 100% pure Go and can be self-hosted once `os` / `os/exec` hooks are wired.

---

## 3. Verdict

TinyGo is built for **resource-constrained microcontrollers (KB of RAM) and small WebAssembly modules**. `godeep` targets **multi-core, multi-GB 64-bit ARM64 machines (Parallels VM & Apple M1 Pro)** where binary size (~13 MB) is irrelevant and full Go stdlib, SMP, concurrent GC, `pprof`, gVisor, `x/crypto/ssh`, and pure-Go self-hosting are essential.

**Keep `goos-godeep-goarch-arm64` (standard Go fork).** TinyGo is not a viable compiler for `godeep`.
