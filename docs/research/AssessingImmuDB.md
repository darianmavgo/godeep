# Assessing immudb as the Fundamental Data Store for godeep

Assessment, 2026-12-08. Covers [codenotary/immudb](https://github.com/codenotary/immudb) (embedded Go layers through v1.11+) across three questions:

1. How useful is `immudb` as the fundamental store of data for `godeep` **native** (`GOOS=godeep GOARCH=arm64`) and **hosted** (`darwin`/`linux`/`windows`)?
2. Which data structure inside `immudb` would best map to a filesystem (`kernel/vfs`)?
3. How much translation would be needed to move `godeep`'s current SQLite SQL (`pkg/settings`, `fs/sqlfs`, `apps/gotable`) to `immudb`'s SQL dialect?

---

## TL;DR

- **Do not replace SQLite with immudb as `godeep`'s fundamental store** (neither native nor hosted). Keep `github.com/ncruces/go-sqlite3` for `GODEEPDATA:godeep/godeep.db` (`pkg/settings`) and raw-partition filesystems (`fs/sqlfs` + `pkg/sqlraw`).
- **Four decisive blockers for the core store:**
  1. **Append-only immutability fights mutable caches and filesystems:** Every update or delete appends new versions forever. `pkg/settings` updates `cache.used` on every `Cache.Get` hit and relies on `Cache.Prune`, and `fs/sqlfs` relies on `PRAGMA incremental_vacuum` + TRIM to reclaim space from `WriteAt`/`Truncate`/`Remove`. `immudb`'s `TruncateUptoTx` only drops a global prefix of old transactions and cannot free overwritten chunks while keeping older untouched files without building an LFS-style segment cleaner.
  2. **No cross-process locking (`docs/EMBEDDING.md`):** Opening the same `embedded/store` directory from two host processes silently corrupts the append logs. That breaks `godeep`'s hosted multi-process workflow (`godeep-hosted`, `cmd/godev`, `cmd/gomium`, `tools/btbond`, `tools/wifinet`, and direct opens from native UI apps).
  3. **Multi-stream directory layout vs. single-file / 2-region simplicity:** An `immudb` store maintains 6–7+ independent append-only log streams (`val_*`, `tx`, `commit`, `aht`, `index/nodes`, `index/history`, `index/commit`). Mapping that onto a raw NVMe partition (`pkg/sqlraw`) or carrying it cleanly on FAT32 `GODEEPDATA` is far heavier than SQLite's single `.db` file (or `main.db` + `-wal`).
  4. **Loss of native UI & CLI interoperability:** `mac-app` (`libsqlite3`), `windows-app` (`Microsoft.Data.Sqlite`), `linux-app` (`QtSql`), and `sqlite3` CLI inspection all depend on `godeep.db` being a standard SQLite 3 file.
- **Where immudb *does* fit:** Narrow, genuinely append-only subsystems—tamper-evident `apps/focus` policy/enforcement history, a cryptographic kernel/boot audit log, or an optional hosted sync/ledger service.
- **Best filesystem data structure in immudb:** **`embedded/tbtree` (Timed B-Tree) via `embedded/store` KV** (`Set`/`Get`/`Prefix`+`Seek` scans with `vLog` value separation, atomic multi-key transactions, and point-in-time snapshots)—**not** `embedded/sql` or `embedded/document`.
- **SQLite → immudb SQL translation effort:**
  - `fs/sqlfs` (~15 simple queries): **Low (~1–2 days)** for the SQL itself.
  - `pkg/settings` (~17 views, JSON1 expressions, `WITHOUT ROWID`, `PRAGMA`, `GROUP BY max(r)`, `Cache.Prune` window `DELETE`, non-empty index migrations): **High (1–2+ weeks + schema redesign)**.

---

## 1. What `godeep`'s Fundamental Store Does Today

`godeep` currently relies on pure-Go SQLite (`github.com/ncruces/go-sqlite3`, wasm2go) in two distinct stacks:

| Stack | Location | Storage backing | Shape & workload |
|---|---|---|---|
| **State, config, UI & cache DB** | `pkg/settings`, `pkg/sqlvfs` | One file: `GODEEPDATA:godeep/godeep.db` (FAT32 on Mac/Parallels, `<UserData>/godeep/godeep.db` hosted) | Short open-tx-close calls (`BEGIN IMMEDIATE`); `settings`, `settings_for`, `cache`, `ui_doc`/`ui_node`/`ui_bind`/`ui_action`, ~17 SQL views; frozen-core append-only migrations; `db.SetInterrupt(ctx)` for Proc kill |
| **Block-backed filesystem** | `fs/sqlfs`, `pkg/sqlraw` | Raw disk/partition (`block.Writer`) | Double-buffered 16 KiB superblocks + 2 regions (`main.db` + `-wal`); `EXCLUSIVE` locking; `PRAGMA incremental_vacuum` + TRIM; 3 tables (`meta`, `inode`, `chunk` with 64 KiB sparse rows) |

A key platform detail on `GOOS=godeep GOARCH=arm64`: the runtime's built-in `syscall/fs_godeep.go` is purely in-memory and disconnected from `kernel/vfs` and `kernel/block`. SQLite only reaches real persistent storage because `ncruces/go-sqlite3` exposes a Go `vfs.VFS` interface (`pkg/sqlvfs` for volume paths, `pkg/sqlraw` for raw block offsets).

On hosted OSes (`darwin`, `linux`, `windows`), `godeep.db` is also opened directly by multiple separate processes: `godeep-hosted` / `godeep --tray`, `cmd/godev`, `cmd/gomium`, `tools/btbond`, `tools/wifinet`, `apps/gotable`, standard `sqlite3` CLI tools, and the three native UI launchers (`mac-app` via `libsqlite3`, `windows-app` via `Microsoft.Data.Sqlite`, `linux-app` via `QtSql`).

---

## 2. Assessing `codenotary/immudb` as `godeep`'s Fundamental Store

### 2.1 Architecture and Embedding Layers

Internally, `immudb` stacks its pure-Go engines as follows:

```
┌─────────────────────────────── immudb (embedded) ───────────────────────────────┐
│  embedded/sql  (ANSI/PG-like SQL, views, CTEs, window fns)                      │
│  embedded/document  (JSON collections, BSON-style/multi-index queries)          │
├─────────────────────────────────────────────────────────────────────────────────┤
│  embedded/store  (ImmuStore: MVCC tx, KV Set/Get/Scan, Verify*, TruncateUptoTx) │
│    └── embedded/tbtree  (Timed B-Tree: sorted keys + revision history)          │
├─────────────────────────────────────────────────────────────────────────────────┤
│  embedded/appendable  (singleapp / multiapp segmented append-only logs)         │
│    ├── val_*          (vLog: raw value bytes separated from index)              │
│    ├── tx / commit    (txLog & cLog: tx headers + txid→offset index)            │
│    ├── index/{nodes,history,commit}  (persisted TBTree state)                   │
│    └── embedded/ahtree  (Append-only Merkle Hash Tree for tamper proofs)        │
└─────────────────────────────────────────────────────────────────────────────────┘
```

Per `codenotary/immudb`'s `docs/EMBEDDING.md`, embedders choose between two layers:

- **Layer A (`pkg/database`):** Full database semantics (KV, SQL, documents, proofs) matching the standalone server without opening network sockets, but pulls gRPC and protobuf dependencies for types and status errors.
- **Layer B (`embedded/store` + `embedded/sql`):** Leanest pure-Go core. Drops gRPC and protobuf, though it still pulls `google/uuid` and `prometheus/client_golang`, and requires `store.DefaultOptions().WithMultiIndexing(true)` when initializing `sql.NewEngine`.

### 2.2 Genuine Strengths

1. **100% pure Go (no cgo, no Wasm runtime):** `ncruces/go-sqlite3` runs SQLite compiled to WebAssembly (`go-sqlite3-wasm`). `immudb` runs natively in Go, giving direct stack traces, Go GC visibility, and standard `runtime/pprof` attribution when goroutines are managed properly.
2. **Sequential append-only I/O:** Every log (`val_*`, `tx`, `commit`, `aht`) appends sequentially. On raw NVMe/flash, that avoids SQLite's unaligned 24-byte WAL frame read-modify-write hazard (`pkg/sqlraw`) and naturally resists torn-page corruption.
3. **Tamper-evidence and built-in time travel:** `ahtree` cryptographic inclusion/consistency proofs, `BEFORE TX` / `SINCE TX` queries, and `DIFF OF <table>` (added in v1.11) come built in without custom audit tables.
4. **Combined KV + SQL + Document model:** Lower-level paths (`fs/sqlfs` chunks) could use the KV store directly while higher-level metadata uses SQL.

### 2.3 Critical Drawbacks — Native (`GOOS=godeep GOARCH=arm64`)

1. **Storage wiring is far heavier than SQLite's VFS:**
   `store.Options.WithAppFactory` lets an embedder supply custom `appendable.Appendable` backends (`Append`, `ReadAt`, `Sync`, `Flush`, `Offset`, `SetOffset`, `Size`, `Close`). However, a single `ImmuStore` opens **6–7+ independent appendable streams** (`val_*`, `tx`, `commit`, `aht`, plus `index/nodes`, `index/history`, `index/commit`) and assumes hierarchical directories (`os.MkdirAll`, `os.Stat`, segment rotation inside `multiapp`).
   - On a **raw block partition**, `pkg/sqlraw` only has to carve out 2 contiguous regions (`main.db` + `-wal`) under a 16 KiB superblock. Multiplexing 7+ independently growing segmented logs onto one raw partition requires building a mini log-structured block allocator or virtual volume layer underneath `AppFactory`.
   - On **FAT32 `GODEEPDATA`**, replacing one `godeep.db` file with dozens of segmented log files in subdirectories increases FAT cluster/directory overhead and makes cross-OS file copying (`wifi export host:wifi.db`) brittle.
2. **Immutability actively harms mutable OS workloads:**
   - `pkg/settings.Cache.Get` (`pkg/settings/cache.go:57`) runs `UPDATE cache SET used = ? WHERE ns = ? AND key = ?` on every HTTP cache read to maintain LRU ordering. Under `immudb`, every cache *read* appends a new database transaction and row revision.
   - `Cache.Prune(maxBytes)` (`cache.go:128`) and `fs/sqlfs` `WriteAt`/`Truncate`/`Remove` expect deleted/overwritten space to be reclaimed. `immudb`'s `TruncateUptoTx` can only discard transactions globally *older* than a cutoff tx (with a 24-hour default retention floor in standard workflows). If a 50 MiB file or setting written at tx 100 is still live while a 200 MiB cache written at tx 500 is pruned at tx 600, `TruncateUptoTx(600)` cannot free tx 500 without losing tx 100 unless you rewrite tx 100 forward first.
3. **Kernel conventions and `GOOS=godeep` build risk:**
   - **Rule 2 (no bare `go`):** `embedded/store` and `embedded/tbtree` spawn background goroutines for async indexing, flushing, and index compaction. Under `godeep`, an unrecovered panic in a bare goroutine halts the kernel instead of terminating a single `proc.Proc`.
   - **Rule 1 (`context.Context` cancellation):** `pkg/settings` relies on SQLite's `db.SetInterrupt(ctx)` so killing a Proc aborts long queries mid-flight. `immudb`'s `embedded/sql` and `tbtree` scans do not uniformly honor `ctx.Done()` inside inner execution loops.
   - **Dependency surface:** `prometheus/client_golang` and direct `os` file/process assumptions in `embedded/store` have **not** been compile-tested against `GOOS=godeep GOARCH=arm64` in this assessment; a build spike would be needed to see what breaks.
4. **Creation-time rigid limits:** `FileSize`, `MaxKeyLen`, `MaxValueLen`, and `MaxTxEntries` are fixed when the store is created (`embedded/store` ignores or warns on mismatch upon reopen). Large files or large bulk transactions can hit `MaxTxEntries` / `MaxValueLen` caps unless chunked carefully.

### 2.4 Critical Drawbacks — Hosted (`darwin`, `linux`, `windows`)

1. **No cross-process file locking (`docs/EMBEDDING.md`):**
   `store.Open` does **not** take an OS `flock` or lockfile. As `immudb`'s own embedding documentation warns, opening the same data directory from two separate processes succeeds without error and both processes append concurrently to the same logs, causing **silent, unrecoverable corruption**. In `godeep` today, multiple host processes access `godeep.db` directly (`godeep-hosted`, `godev`, `gomium`, `btbond`, `wifinet`, `sqlite3`, native UI bootstrap). Switching to `immudb` would force every host tool to talk to a single always-on storage daemon (or acquire an external advisory lock around every short-lived CLI invocation).
2. **Breaks native UI offline bootstrap & inspection:**
   `mac-app`, `windows-app`, and `linux-app` already link native SQLite drivers (`libsqlite3`, `Microsoft.Data.Sqlite`, `QtSql`) to read `godeep.db` before the daemon starts, and `apps/gotable` + `sqlite3` let developers inspect and query `godeep.db` directly (`docs/os/Settings.md`). None of those tools can read an `immudb` `embedded/store` directory offline.
3. **Single-file portability:** `wifi export host:wifi.db` and `scp`/`cp` of `GODEEPDATA:godeep/godeep.db` assume one self-contained file, not a multi-file directory tree.

### 2.5 Summary Comparison Matrix

| Dimension | SQLite (`ncruces/go-sqlite3`) | `immudb` (`embedded/store` + `sql`) |
|---|---|---|
| **Runtime** | Pure Go (wasm2go) | Pure Go (native Go; untested on `GOOS=godeep`) |
| **On-disk footprint** | 1 file (`godeep.db`) or 2 raw regions (`main.db` + `-wal`) | Directory of 6–7+ segmented append-only logs |
| **Native block backing** | Simple (`pkg/sqlvfs`, `pkg/sqlraw` ~600 LOC) | Complex (`AppFactory` + `os.*` audit + log-region mux) |
| **Space reclamation** | `DELETE` + `PRAGMA incremental_vacuum` + TRIM | Append-only; global `TruncateUptoTx` only (needs live-data GC) |
| **Hosted multi-process** | Safe (OS locks + `BusyTimeout`) | Unsafe without external `flock` or single-daemon broker |
| **Audit / time-travel** | Manual (application tables/triggers) | Built-in (`ahtree` Merkle proofs, `BEFORE TX`, `DIFF OF`) |
| **Cross-app ecosystem** | `sqlite3`, `libsqlite3`, `Microsoft.Data.Sqlite`, `QtSql`, `gotable` | Go library only (or PG wire server when running a daemon) |

### 2.6 Narrow Niches Where `immudb` *Would* Be Useful

If `godeep` ever wants an immutable, tamper-evident log *alongside* SQLite (rather than replacing it):
- **`apps/focus` enforcement/audit trail:** Recording policy changes, block sessions, and bypass attempts in an append-only store where history cannot be silently edited.
- **Kernel/security audit log:** A verifiable log of boot measurements, driver loads, or SSH auth events (`ahtree` proofs).
- **Hosted sync / replication ledger:** Using `immudb` on the host side to replicate verifiable state snapshots between a dev station and `godeep` native.

---

## 3. Which immudb Data Structure Best Maps to a File System?

### 3.1 Candidate Evaluation

| immudb component | Role in immudb | Fit for `kernel/vfs` | Why |
|---|---|---|---|
| **`embedded/tbtree` (via `embedded/store` KV)** | Timed B-Tree index over `vLog` + `txLog` | **Best fit** | Lexicographic key sorting, `Prefix`+`Seek` range scans, value-log separation keeps 64 KiB chunks out of index nodes, atomic multi-key tx, `Snapshot` + history |
| **`embedded/sql`** | Relational engine layered over `embedded/store` | Runner-up (not ideal) | Adds SQL parse/plan overhead and 256-byte indexed column limits for something `fs/sqlfs` only needs 3 simple tables for |
| **`embedded/document`** | JSON document engine over `embedded/store` | Poor fit | Forces binary file chunks into JSON/base64 bloat; poor fit for sparse `ReadAt`/`WriteAt` byte ranges |
| **`embedded/appendable`** (`singleapp` / `multiapp`) | Raw append-only byte log segments | Too low-level | Only gives sequential byte logs; no key lookup, directory indexing, or atomic multi-file updates |
| **`embedded/ahtree` / `htree`** | Merkle Append-only Hash Tree | Verification only | Not a data-lookup structure; automatically underpins `embedded/store` + `tbtree` to provide Merkle-verified filesystem snapshots |

### 3.2 Why `embedded/tbtree` (via `embedded/store`) Is the Best Fit

1. **Sorted directory scans without SQL:** `tbtree` stores keys lexicographically and exposes prefix-bounded readers (`Seek` + `Prefix`). Listing a directory in sorted order (`fs/sqlfs.ReadDir`) is a single prefix scan with zero `ORDER BY` sorting or query-planning overhead.
2. **Value-log separation (`vLog`):** `ImmuStore` keeps keys and metadata in `tbtree` while writing values sequentially to `val_*` logs. Reading or walking a large directory tree touches only compact index nodes rather than 64 KiB file chunks.
3. **Atomic filesystem mutations:** `store.NewTx` commits multiple key writes and logical tombstones (`KVMetadata.AsDeleted(true)`) in one atomic transaction—covering `WriteFile`, `Rename`, `Remove`, and `Truncate` cleanly.
4. **Zero-cost snapshots and file history:** Because `tbtree` indexes key revisions by `txid` (`index/history`), `st.Snapshot()` / `SnapshotSince(tx)` gives instantaneous read-only filesystem snapshots and per-file version history without copy-on-write tree cloning.

### 3.3 Concrete Key-Space Mapping (Equivalent to `fs/sqlfs`)

`fs/sqlfs` currently uses `meta`, `inode`, and `chunk` tables. Mapped directly onto `embedded/store` + `tbtree`:

| Key prefix | Key encoding | Value encoding | Maps to `vfs.Writable` op |
|---|---|---|---|
| `m/` | `m/version`, `m/label`, `m/chunk_size`, `m/next_ino` | Small binary/uint64 | `Mount`, `Identify`, inode allocation |
| `i/` | `i/<ino:uint64be>` | Fixed binary or CBOR: `{parent, name, dir, size, mtime}` | `Stat`, `getInode`, size/mtime updates |
| `d/` | `d/<parent_ino:uint64be>/<name>` | `<child_ino:uint64be>` | `lookup` (`child`), `ReadDir` (prefix scan on `d/<ino>/`), `Rename` (O(1) update of `d/` + `i/`, no subtree rewrite) |
| `c/` | `c/<ino:uint64be>/<chunk_idx:uint64be>` | Raw 64 KiB bytes in `vLog` (missing key = zeros) | `ReadAt`, `WriteAt`, `Truncate` (delete keys `idx >= keep`), sparse files |

### 3.4 Filesystem Caveats Even on `tbtree`

- **Log cleaning / garbage collection:** Overwriting a 64 KiB chunk appends a new `vLog` entry; deleting a file sets a tombstone (`AsDeleted(true)`). Reclaiming disk space requires copying still-live entries past `TruncateUptoTx` (effectively building a full log-structured filesystem segment cleaner).
- **`MaxTxEntries` limit:** Truncating or deleting a large file (e.g., 1 GiB = 16,384 chunks of 64 KiB) in one transaction exceeds typical default `MaxTxEntries` limits (e.g., 1,024) unless chunk deletions are batched or `MaxTxEntries` is raised at format time.
- **Cryptographic write amplification:** Every `Set` updates SHA-256 hashes and `ahtree` nodes, adding CPU and metadata I/O overhead on bulk sequential file copies compared to `fs/fat` or `fs/sqlfs`.

---

## 4. Translating SQLite SQL to `immudb`'s SQL Dialect

Even though `immudb` v1.11+ substantially expanded PostgreSQL/ANSI SQL coverage—adding `CREATE VIEW`/`DROP VIEW`, `WITH`/`WITH RECURSIVE` CTEs, window functions (`OVER`), `RETURNING`, `ON CONFLICT DO UPDATE`/`DO NOTHING`, `CASE`, `COALESCE`, `STRING_AGG`, `UNION`/`UNION ALL`, `JSONB` type alias, and `pg_catalog`/`information_schema`—significant incompatibilities remain against `godeep`'s SQLite usage.

### 4.1 Feature-by-Feature Translation Matrix

| SQLite construct in `godeep` | Where used | `immudb` SQL equivalent / status | Effort |
|---|---|---|---|
| `TEXT`, `BLOB` (unbounded), `WITHOUT ROWID` | `pkg/settings`, `fs/sqlfs` | `VARCHAR[N]` (or `VARCHAR` where supported), `BLOB`; **no `WITHOUT ROWID`**. Indexed `VARCHAR`/`BLOB` columns are capped at **256 bytes**—breaking `cache(ns, key)` for long HTTP URLs unless hashed | Low–Med |
| `INTEGER PRIMARY KEY` + `LastInsertRowID()` | `fs/sqlfs/sqlfs.go:93,394` | `INTEGER AUTO_INCREMENT PRIMARY KEY` + `INSERT ... RETURNING ino` (supported in v1.11+) | Low |
| `INSERT OR REPLACE` / `INSERT OR IGNORE` | `fs/sqlfs`, `pkg/settings` | `UPSERT INTO ...` (or `INSERT ... ON CONFLICT DO UPDATE`) and `INSERT ... ON CONFLICT DO NOTHING` | Low |
| `BEGIN IMMEDIATE` + `BusyTimeout` | `pkg/settings/settings.go:479,485`, `fs/sqlfs` | `BEGIN TRANSACTION`; `immudb` allows one active read-write SQL tx at a time and fails conflicting writers (`25P02`), requiring a Go retry loop | Low |
| `PRAGMA page_size`, `journal_mode`, `synchronous`, `locking_mode`, `wal_autocheckpoint`, `mmap_size`, `cache_size` | `fs/sqlfs/sqlfs.go:82,150-156` | No `PRAGMA` storage tuning; configured via `store.Options` in Go (`PRAGMA` is only partially used for engine metadata, not SQLite pragmas) | Low |
| `PRAGMA user_version` | `pkg/settings/settings.go:525,529` | Store schema version in a `meta` row | Low |
| `PRAGMA incremental_vacuum`, `wal_checkpoint(TRUNCATE)` | `fs/sqlfs/sqlfs.go:170` | **No per-table vacuum/reclaim.** Only global `TruncateUptoTx` | High (design) |
| `PRAGMA integrity_check` | `fs/sqlfs/sqlfs.go:777` | Cryptographic proof verification via `embedded/store` | Low |
| `?` / `?1` positional bindings & `ncruces/go-sqlite3` API | `pkg/settings`, `fs/sqlfs` | `@p1` / `$1` named/numbered params + `embedded/sql` API (`SQLExec`/`SQLQuery`) | Low |
| `GLOB 'pkg.*'`, `instr()`, `substr()`, `group_concat()` | `pkg/settings/settings.go:142,229,325,335` | `LIKE 'pkg.%'`, `STRPOS()`/`POSITION()`, `SUBSTR()`, `STRING_AGG()` (verify `DISTINCT` support inside `STRING_AGG`) | Low |
| `SELECT key, value, updated, max(r) ... GROUP BY key` (SQLite bare-column pick) | `pkg/settings/settings.go:567` (`resolveSQL`) | **Invalid in strict SQL.** Rewrite with a CTE + `ROW_NUMBER() OVER (PARTITION BY key ORDER BY r DESC)` | Medium |
| Tuple `IN`: `WHERE (ns, key) IN (SELECT DISTINCT ns, key ...)` | `pkg/settings/settings.go:370` (`target_settings` view) | Rewrite as `WHERE EXISTS (SELECT 1 FROM settings_for f WHERE f.ns = ... AND f.key = ...)` | Low–Med |
| `DELETE ... WHERE key IN (SELECT ... sum(size) OVER (... ROWS UNBOUNDED PRECEDING))` | `pkg/settings/cache.go:132` (`Cache.Prune`) | Compute eviction keys in Go and issue targeted `DELETE`s (still won't reclaim disk space immediately) | Medium |
| `CHECK (json_valid(value))` | `pkg/settings/settings.go:112,157,213,306` | `immudb` supports `CHECK` constraints and a `JSON` type, but not SQLite's `json_valid()` function; validate in Go or use `JSON` column type | Low |
| `json_extract(value, '$.field')`, `json_extract(value, '$')`, `json_each()`, `json_type()`, `json_quote()` | `pkg/settings/settings.go` (~15 views + migration 7) | **Not natively supported in `embedded/sql` views** (and JSON subfields cannot be indexed). Requires schema flattening or Go-side decoding | **High** |
| `CREATE INDEX IF NOT EXISTS` in append-only migrations | `pkg/settings/settings.go:163` | **Indexes can only be created on empty tables** (and are unnamed). Adding an index to a populated DB requires creating a new table and migrating rows | **High** |
| `sqlite_master` + `PRAGMA table_info(...)` | `apps/gotable/introspect/schema.go:51` | Rewrite using `TABLES()`, `COLUMNS(tbl)`, `INDEXES(tbl)`, or `information_schema` / `pg_catalog` | Medium |

### 4.2 Concrete Rewrite Example (`pkg/settings` `resolveSQL`)

In `pkg/settings/settings.go:567`, `resolveSQL` relies on a SQLite-only extension where `max(r)` selects the non-aggregated `value` and `updated` columns from the winning row:

```sql
-- SQLite (current)
SELECT key, value, updated, max(r) FROM (
    SELECT key, value, updated, 0 AS r FROM settings WHERE ns = ?1
    UNION ALL
    SELECT key, value, updated, CASE target WHEN ?2 THEN 2 ELSE 1 END AS r
    FROM settings_for WHERE ns = ?1 AND target IN (?2, ?3)
) GROUP BY key ORDER BY key;
```

In `immudb` (using v1.11+ CTEs and window functions):

```sql
-- immudb SQL (translated)
WITH ranked AS (
    SELECT key, value, updated,
           ROW_NUMBER() OVER (PARTITION BY key ORDER BY r DESC) AS rn
    FROM (
        SELECT key, value, updated, 0 AS r FROM settings WHERE ns = @ns
        UNION ALL
        SELECT key, value, updated, CASE target WHEN @full THEN 2 ELSE 1 END AS r
        FROM settings_for WHERE ns = @ns AND target IN (@full, @os)
    )
)
SELECT key, value, updated FROM ranked WHERE rn = 1 ORDER BY key;
```

### 4.3 The Real Migration Cost: JSON1 Views & Frozen-Core Compatibility

`pkg/settings` keeps **one frozen core** (`settings`, `settings_for`, `cache`) storing arbitrary JSON blobs and exposes ~17 human-readable views (`wifi_networks`, `bluetooth_bonds`, `env`, `config_files`, `packages`, `claude_auth`, `ui_targets`, `target_settings`, `focus_config`, etc.) using SQLite's `json_extract` and migration 7's `json_each` / `json_quote` / `json_type`.

Because `embedded/sql` does not execute SQLite JSON1 expressions inside views:
- **Option A (Flatten into typed tables):** Create dedicated tables (`wifi_networks`, `bluetooth_bonds`, etc.) with typed columns. This cleanly eliminates `json_extract`, but breaks `docs/os/Settings.md`'s frozen-core compatibility contract (`pkg/settings/compat_test.go`), forces migrations for every new package struct, and duplicates `settings_for` target resolution across tables.
- **Option B (Drop SQL views, project in Go):** Keep `settings` as raw JSON/text and decode in Go. That breaks `settings sql 'SELECT addr, name FROM bluetooth_bonds'` and `apps/gotable` browsing—one of the main reasons `godeep.db` uses SQL in the first place.

### 4.4 Effort Estimate by Package

| Package / area | SQL translation effort | Storage/architecture effort | Total assessment |
|---|---|---|---|
| `fs/sqlfs` | **Low (~1–2 days)**: ~15 simple CRUD queries; replace `LastInsertRowID` with `RETURNING`, `INSERT OR REPLACE` with `UPSERT` | **Very High**: multiplexing 7+ appendable logs on raw `block.Writer` + building live-data GC for `TruncateUptoTx` | Not worth it over `pkg/sqlraw`; if using `immudb`, skip SQL and use `tbtree` KV directly |
| `pkg/settings` | **High (1–2+ weeks)**: rewrite JSON1 views, `resolveSQL`, `Cache.Prune`, `target_settings`, `settings_by_target`, empty-table index constraint, and `cache(ns, key)` 256-byte index limit | **High**: single-writer host daemon or external lock, loss of `godeep.db` portability and native UI direct reads | High cost with net loss of interoperability and cache space reclamation |
| `apps/gotable` + `settings sql` | **Medium (~2–4 days)**: replace `sqlite_master` / `PRAGMA table_info` with `TABLES()` / `COLUMNS()` / `information_schema` | Tied to `pkg/settings` | Straightforward dialect work, blocked by store choice |

---

## 5. Conclusion

`codenotary/immudb` is a strong pure-Go embedded **immutable ledger**, not a drop-in replacement for SQLite as `godeep`'s general-purpose OS data store or writable filesystem backend. Its append-only storage model, lack of per-record space reclamation, absence of cross-process locking, multi-stream directory layout, and lack of JSON1 view functions conflict directly with `pkg/settings`, `fs/sqlfs`, `pkg/sqlraw`, and `godeep`'s multi-process host/native UI architecture.

If `godeep` later wants to evaluate `immudb` for a **narrow append-only niche** (such as an `apps/focus` tamper-evident audit log or kernel security log), run three concrete checks before committing:

1. **Cross-compile check:** Run `GOOS=godeep GOARCH=arm64 go build` against `github.com/codenotary/immudb/embedded/store` (Layer B) to surface `prometheus/client_golang`, `os.*`, and goroutine issues.
2. **`AppFactory` audit:** Verify whether any `embedded/store` or `multiapp` code path calls `os.MkdirAll`/`os.OpenFile` directly instead of routing through `WithAppFactory`.
3. **Real-disk test (per `docs/Testing.md`):** Test growth, `TruncateUptoTx`, and crash recovery on a real Parallels disk or Mac partition—never on an in-memory double.
