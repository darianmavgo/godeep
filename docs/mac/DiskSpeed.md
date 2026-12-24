# Faster SSD access: written, on hold

On hold since 2026-12-23, by decision: it resumes after Gomium reaches Chromium
parity. Until then the code is **not on main**. It is one commit, `0c8de586`,
under the local tag `trial-disk-speed` in the PC clone `godeep-ondevice`, with
its kernel in `bin/trial/disk-speed.img` there (sha256 `2742306a3062...`).

## Baseline (the Mac, `4ea7f036`, 2026-12-23)

`selftest TestFiles`, 33.2 s in all:

| What | Result |
|---|---|
| 64 MB file written | 5 MB/s |
| 64 MB file read | 95 MB/s |
| 1,500 random changes | 16.1 s |

## What the commit changes

- `drivers/apple/ans`: reads of up to 512 KB per command (less if the
  controller says so) and a 500 us wait before sleeping. Writes stay at 64 KB.
- `kernel/block`: whole chunks go past the cache in one piece; a write of whole
  chunks no longer reads them first. The cache is 16 MB, not 4.
- `fs/fat`: runs of clusters are read and written together, FAT entries in
  runs, and clusters about to be filled are not zeroed first.

## What the trial has to prove

None of it has run on the real SSD, and no PC can test it: only the arithmetic
has host tests. It changes how files are written on the volume with
`godeep.db`. A one-time start protects the kernel, not the data.

1. Make a fresh backup of `godeep.db` and the files on GODEEPDATA (the one from
   2026-12-23 is in the PC's `bin/deploy/backup-1223`), and check that it opens.
2. Rebase the commit on main, build, and start it once (`godeep/try_once`).
3. `selftest TestFiles` and `selftest TestSQLite` pass. `PRAGMA
   integrity_check` on `godeep.db` says ok, also after a restart to the
   installed kernel. From Omarchy, `fsck.vfat -n` on the unmounted volume finds
   nothing.
4. The speeds beat the baseline. If writing is still slow, find out why first:
   writes are still 64 KB each.
5. `build image` twice, the second after a one-line change: is that under 30 s?

Then the code goes on main, with rows in the progress table for
`drivers/apple/ans` and `fs/fat`.
