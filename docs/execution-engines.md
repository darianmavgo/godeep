# Execution Engine Comparison: Go Templates vs. V8 vs. SQLite

| Dimension | Go Templates (`text/html/template`) | V8 (JavaScript) | SQLite (SQL) |
| :--- | :--- | :--- | :--- |
| **Execution Model** | **AST tree-walk interpreter** — parses text into a tree and recursively walks nodes directly. | **Multi-tier JIT** — interprets bytecode first, then dynamically compiles hot code to native machine code. | **Bytecode Virtual Machine** — compiles SQL into a register-based program executed by the VDBE. |
| **Intermediate Representation (IR)** | Abstract Syntax Tree (`parse.Tree`). | Ignition bytecode, plus SSA/CFG graphs for optimizing tiers. | Portable VDBE bytecode (~191 specialized database opcodes, inspectable via `EXPLAIN`). |
| **Optimization Pipeline** | None beyond initial parsing; no bytecode or machine-code generation. | **Adaptive & speculative:** Ignition (interpreter) → Sparkplug (fast baseline) → Maglev (mid-tier) → TurboFan (peak optimizing), with deoptimization fallbacks. | **Upfront & static:** Query planner optimizes joins and index selection once during `sqlite3_prepare_v2()`; no runtime JIT. |
| **Type & Data Resolution** | Runtime Go `reflect` lookups against the current cursor (`.`) for struct fields, maps, and methods. | Dynamic typing accelerated by **hidden classes (Maps)**, transition trees, and Inline Caches (ICs). | Dynamic manifest typing (type affinity) evaluated per-register inside VDBE opcodes. |
| **Memory & Concurrency** | Uses Go's host GC. Parsed AST is read-only and safe for concurrent `Execute()` calls. | Generational incremental GC with isolated heaps per V8 Isolate; single-threaded JS execution per isolate. | Manual C memory management + fixed-size page cache over B-trees; `sqlite3_step()` pulls one row at a time. |
| **Startup vs. Peak Speed** | Near-instant parse; moderate throughput limited by reflection. | Higher memory and warmup overhead; extreme peak throughput on long-running hot loops. | Microsecond compile time; predictable, low-memory execution tailored for short-lived queries. |
| **Primary Bottleneck** | `reflect` overhead and string/buffer formatting. | Type instability triggering deoptimization, GC pauses, and JIT warmup. | Page/disk I/O, B-tree traversal, and write-lock contention. |

## Key Takeaway

* **Go templates** prioritize simplicity and zero-dependency embedding—walking an AST directly is plenty fast for rendering text.
* **SQLite** sits in the middle—compiling declarative SQL into a compact, domain-specific bytecode VM (VDBE) keeps the binary tiny and portable while eliminating AST-walking overhead during row-by-row B-tree scans.
* **V8** sits at the heavy end—paying a large memory and complexity cost to profile dynamic code at runtime and emit native CPU instructions for general-purpose compute.
