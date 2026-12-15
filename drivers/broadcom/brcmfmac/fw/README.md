The BCM4387 firmware for this Mac is not in git. `make firmware-wifi` (alias `make wififw`) copies it
from macOS into this directory (`firmware.bin`, `nvram.txt`, `clm.blob`,
`txcap.blob`). The driver embeds whatever is here at build time and still
builds when the directory holds only this file.

godeep.db keeps a copy too (the `cache` table, namespace `firmware`, keyed
by the file's path here): `make firmware` restores missing files from
GODEEPDATA's godeep.db (then this host's) and saves the ones here, and
`make kernel` does the same before it checks for them.
