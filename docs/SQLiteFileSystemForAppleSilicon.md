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
