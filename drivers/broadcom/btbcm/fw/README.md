# BCM4387 Bluetooth firmware

Apple's firmware is never committed: everything here except this README is
gitignored. btbcm looks for `brcmbt4387<stepping>-<board-type>[-<vendor>].bin`
and `.ptb` (this Mac: `brcmbt4387c2-apple,madagascar-u`). Without it,
`btbcm` stops with "no firmware". Ways to fill it:

- `make firmware`: from godeep.db (the `cache` table, namespace `firmware`;
  GODEEPDATA's first, then this host's). `make kernel` does this itself.
- `make firmware-bt` on macOS (alias `make btfw`): from `/usr/share/firmware/bluetooth`, renamed as
  Asahi's installer does (island, stepping and vendor from the Wi-Fi
  `variant.txt`). `make kernel` does this on macOS when godeep.db has none.
- `tools/omarchy/btfw.sh` on Omarchy: from Asahi's `/lib/firmware/brcm`.

Whatever is here when the kernel builds is saved into godeep.db.
