https://pkg.go.dev/modernc.org/sqlite

1. Raw Partition Block Layout
Because a raw NVMe partition has no filesystem directory, the custom VFS partitions the block device into fixed or superblock-defined byte ranges, all aligned to 16 KiB (Apple Silicon VM page + typical NVMe NAND page size).

Region	Offset / Size	Alignment	Purpose
VFS Superblock	0x0000 – 0x3FFF (16 KiB)	16 KiB	Stores magic bytes, schema version, main DB logical byte length, WAL logical byte length, and CRC32 checksum.
Main DB Region	0x4000 – (End - WAL Size)	16 KiB	Backing store for SQLite MAIN_DB pages. VFS translates SQLite offset N to device offset 0x4000 + N.
WAL Region	Last 128 MiB – 1 GiB of partition	16 KiB	Backing store for MAIN_WAL. Fixed upper bound; triggers SQLITE_FULL or forced checkpoint if exhausted.
SHM Region	None (In-Memory)	N/A	Eliminated via PRAGMA locking_mode = EXCLUSIVE. Single-process heap holds the WAL index.
2. SQLite & NVMe I/O Parameters
Parameter	Value	Rationale
Device Path (macOS)	/dev/rdiskXsY	Raw character device bypasses the OS unified buffer cache; requires sector-aligned reads/writes.
Device Path (Linux)	/dev/nvmeXnYpZ with O_DIRECT	Bypasses kernel page cache for predictable latency and direct DMA.
Logical Block Size	4096 bytes (4 KiB)	Standard NVMe LBA size; minimum atomic transfer unit for /dev/rdisk*.
SQLite page_size	16384 (16 KiB)	Matches Apple Silicon VM pages and NVMe flash pages; reduces BLOB overflow chains 4× vs. 4 KiB.
Journal Mode	WAL	Sequential append-only writes; allows concurrent readers alongside one writer.
Locking Mode	EXCLUSIVE	Removes -shm file requirement; eliminates multi-process file-locking complexity on raw devices.
Synchronous Mode	NORMAL or FULL	FULL flushes NVMe cache on every commit; NORMAL flushes only on WAL checkpoints.
Auto-Checkpoint	PRAGMA wal_autocheckpoint = 4000	Caps WAL growth (~64 MiB at 16 KiB pages) so it never overflows the fixed WAL region.
3. Custom Go VFS Interface Mapping
Using a Go VFS hook (e.g., ncruces/go-sqlite3/vfs), every SQLite file operation maps to block-aligned device calls.

SQLite VFS Method	Target Region	Implementation Behavior
xOpen	Superblock	Inspects flags (MAIN_DB vs. MAIN_WAL). Returns a handle bound to that region's base offset and max capacity.
xRead	Main DB / WAL	Rounds requested [offset, offset+len] outward to 4 KiB boundaries, executes pread, and slices out the exact requested bytes.
xWrite	Main DB	Direct pwrite at base + offset (SQLite writes full 16 KiB aligned pages to Main DB).
xWrite	WAL	Read-Modify-Write (RMW) or Write Buffer required. WAL frames have 24-byte headers, so writes are unaligned. Buffer in a 16 KiB aligned staging buffer in RAM and flush full 4 KiB/16 KiB blocks.
xFileSize	Superblock	Returns the logical byte length tracked in memory/superblock (raw block devices always report full partition size to fstat).
xTruncate	Superblock	Updates logical byte length in the superblock; optionally issues NVMe TRIM/deallocate on freed trailing blocks.
xSync	Device	Flushes staging buffer, persists updated superblock, and issues ioctl(DKIOCSYNCHRONIZECACHE) on macOS or fdatasync() on Linux to flush the NVMe volatile write cache.
xLock / xUnlock	In-Process	Managed via a Go sync.RWMutex (since EXCLUSIVE locking restricts access to one process).
4. Constraints & Failure-Mode Mitigations
Risk / Edge Case	Cause	Mitigation
Unaligned WAL Writes	SQLite prepends a 24-byte header to every WAL frame, breaking 4 KiB block alignment required by /dev/rdisk* and O_DIRECT.	Maintain an aligned in-memory tail buffer for the active WAL block; pad and write whole 4 KiB sectors on xWrite/xSync.
Torn Superblock Writes	Power loss while updating logical DB/WAL sizes in the superblock.	Use double-buffered superblocks (Slot A at 0x0000, Slot B at 0x4000) with a monotonic generation counter and CRC32; alternate writes and load the highest valid generation on boot.
Unmounted Partition Permissions	macOS restricts /dev/rdisk* to root and blocks writes if any volume on the disk is mounted.	Unmount the target partition (diskutil unmount /dev/diskXsY) before opening; run the Go daemon with appropriate privileges or a dedicated chowned device node.
SSD Wear / Write Amplification	Deleted SQLite pages remain mapped on the NVMe FTL because there is no filesystem issuing TRIM.	Periodically run PRAGMA incremental_vacuum and issue DKIOCUNMAP (macOS) / BLKDISCARD (Linux) for reclaimed trailing blocks.
No mmap Support	Raw character devices (/dev/rdisk*) do not support mmap().	Set PRAGMA mmap_size = 0; and allocate a larger SQLite page cache (PRAGMA cache_size = -131072; for 128 MiB in RAM) to compensate.

---

## Implementation in godeep (2026-12-02)

Built from the defaults above. Code: `pkg/sqlraw` (the raw-partition VFS), `fs/sqlfs` (the filesystem on it), `kernel/block` (`Mem`, `Flush`, `Discard`), `kernel/vfs` (auto-mount, `Identify`), `apps/sh/mkfs.go`.

**Using it.** `mkfs.sqlfs [-f] DISK [LABEL]` formats a disk or partition (`lsblk` names them); after that it's an ordinary volume: `ls DISK:`, `cp`, `write`, `mv`, `rm`, `mkdir`, SFTP/scp (`scp f root@godeep:/DISK/`). Any disk or partition with the superblock mounts on first use, like FAT and ext4. `mkfs.sqlfs -ram 64M NAME` makes one on a RAM disk mounted as `NAME:` (until `umount NAME` or reboot). `selftest SQLFS` formats, writes, remounts and checks one in the guest.

**What follows the design as written:** 16 KiB alignment of every region; double-buffered superblocks with a monotonic generation and CRC32, written alternately and loaded by highest valid generation; `page_size = 16384`, `journal_mode = WAL`, `locking_mode = EXCLUSIVE` (set first, so there is no `-shm`), `synchronous = FULL`, `wal_autocheckpoint = 4000`, `mmap_size = 0`, `cache_size = -131072`; reads rounded out to device blocks; aligned writes straight through; unaligned (WAL) writes staged in aligned block buffers and written whole on xSync; xFileSize and xTruncate from the superblock's logical lengths; xSync = staged blocks out → device cache flush → superblock → flush; in-process locks; TRIM of freed trailing blocks; `PRAGMA incremental_vacuum` (and `wal_checkpoint(TRUNCATE)`) on unmount.

**Where it differs, and why:**

| Design | godeep | Why |
|---|---|---|
| `modernc.org/sqlite` | `github.com/ncruces/go-sqlite3` (pure Go, wasm2go) | modernc's libc doesn't build for `GOOS=godeep`; ncruces does, unchanged, and has the Go VFS hook §3 names |
| Superblock at 0x0000–0x3FFF, main DB at 0x4000 | Slot A 0x0000, slot B 0x4000, main DB at **0x8000** | §4 puts slot B at 0x4000 too; the two can't share it |
| WAL region 128 MiB–1 GiB | 1/8 of the device clamped to 128 MiB–1 GiB; **1/4 under 512 MiB**; `wal_autocheckpoint` lowered to half the region if 4000 pages won't fit | small partitions, RAM disks and tests |
| `/dev/rdisk*`, `O_DIRECT`, `DKIOCSYNCHRONIZECACHE`, `DKIOCUNMAP`/`BLKDISCARD` | godeep's `block.Writer` (`ReadBlocks`/`WriteBlocks` of whole blocks), optional `block.Flusher` and `block.Discarder` | godeep is the kernel: no OS device nodes. **No driver implements Flush or Discard yet** (`drivers/nvme`, `drivers/apple/ans`); until they do, sync can't empty an SSD's volatile cache and nothing is TRIMmed |
| xLock via `sync.RWMutex` | SQLite's lock ladder kept in memory per device; one connection per device (a second open gets `SQLITE_BUSY`) | the same exclusivity, with SQLite's shared/reserved/exclusive steps |
| Superblock lengths are the truth | At mount, the database length is also read from the SQLite header's page count and the WAL length from its frames whose salts match the WAL header; the larger wins | a torn newest slot loads the older one, whose lengths lag by a sync; trusting it would cut off committed data (a database shorter than its header is corrupt to SQLite). Tested: `TestTornSuperblockAfterActivity` |
| Partial-block WAL writes | Read-modify-write of staged blocks, and the files report no `POWERSAFE_OVERWRITE`, so SQLite pads each WAL commit to a whole sector | the next commit never rewrites a block that holds committed frames |
| — | A device that can't be written mounts read-only with `immutable=1` (main database only; a clean unmount leaves nothing in the WAL) | the Mac's write fence, read-only media |
| — | Rollback journals (only before WAL is set, at format) and temp files live in memory | WAL mode never uses a rollback journal afterwards |

**The filesystem schema** (`fs/sqlfs`): `inode(ino, parent, name, dir, size, mtime)` with `UNIQUE(parent, name)` (ino 1 is the root), `chunk(ino, idx, data)` with 64 KiB chunks (four 16 KiB pages; a missing chunk reads as zeros, so files can be sparse), `meta(key, value)` for the label, chunk size and schema version. Every change is one transaction. The volume implements godeep's `vfs.Writable` (Open, ReadDir, Stat, ReadFile, WriteFile, Create, ReadAt, WriteAt, Truncate, Mkdir, Remove, Rename), so every shell command and SFTP work on it.

**Tested:** host tests (`go test -race -count=50`): layout, superblock round trip and slot alternation, torn-slot fallback, a random unaligned read/write model of the staging store, `testing/fstest`, remount, a full device, read-only mount, power loss through a device with a volatile write cache (every change that returned survives, `integrity_check` ok), and the shell commands. On Parallels: `selftest SQLFS`, and `mkfs.sqlfs -ram` + `mkdir`/`write`/`cat`/`ls`/`df` + scp of 2.5 MB in and out (identical).

**Not yet:**
- **On the Mac's SSD:** the write fence (`block.BasicDataFAT32("GODEEPDATA")`, `drivers/apple/ans`) allows writes only to the FAT32 GODEEPDATA partition, so `mkfs.sqlfs` on an SSD partition is refused. An sqlfs partition needs a fence rule for it first, e.g. its own GPT partition name. That's a decision about what godeep may write on this Mac's SSD, so it's left to you. The SSD also has to start first (`NativeMac.md` Phase 1).
- NVMe/ANS Flush and Dataset Management (deallocate), so the durability and TRIM paths reach real hardware.
- Periodic `incremental_vacuum` while mounted (today: at unmount).
