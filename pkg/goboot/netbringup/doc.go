// Package netbringup brings Wi-Fi and TCP/IP up inside GoBoot so the
// netload listener (TCP :5650) can receive destation pushes into
// BOOTGODEEP1 / BOOTGODEEP2.
//
// Reuse (not new drivers):
//
//	SMC power GPIO → drivers/apple/pcie (T6000 bring-up from ADT via kboot)
//	→ drivers/broadcom/brcmfmac (BCM4387) → net/netstack DHCP → net.Listen
//
// Tailscale and sshd are intentionally out of scope for the first live
// path: LAN DHCP is enough for a destation on the same Wi-Fi. Firmware
// must already be embedded (make wififw) or the radio stays unbooted.
//
// Host-tested pieces: wifi.conf / networks.json parsing, FDT preparation
// from the built-in j316s DTB + ADT facts (MAC, antenna, cal, APCIE),
// firmware presence, and the stage/blocker plan. Live PCIe link, join,
// and DHCP need a real M1 boot of GoBoot.
package netbringup
