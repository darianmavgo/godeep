The BCM4387 firmware for this Mac is not in git. `make wififw` copies it
from macOS into this directory (`firmware.bin`, `nvram.txt`, `clm.blob`,
`txcap.blob`). The driver embeds whatever is here at build time and still
builds when the directory holds only this file.
