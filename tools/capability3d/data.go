package main

// Axis describes one of the three dimensions of the GoDeep capability cube.
type Axis struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	ZeroLabel   string `json:"zeroLabel"`
	ApexLabel   string `json:"apexLabel"`
	Description string `json:"description"`
}

// Milestone represents a node in the 3D capability space (X, Y, Z in [0..100],
// or Y < 0 for excluded insecure protocol markers returned by v_opengl_nodes).
type Milestone struct {
	ID         string  `json:"id"`
	Axis       string  `json:"axis"` // "X", "Y", "Z", "XYZ", or "EXCLUDED"
	SortOrder  int     `json:"sortOrder"`
	Pct        float64 `json:"pct"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Z          float64 `json:"z"`
	Name       string  `json:"name"`
	ShortLabel string  `json:"shortLabel"`
	Category   string  `json:"category"`
	Status     string  `json:"status"` // native_verified, implemented, partial, planned, excluded_insecure
	Package    string  `json:"package"`
	SpecOrMIME string  `json:"specOrMime"`
	Evidence   string  `json:"evidence"`
	Notes      string  `json:"notes"`
	LogoKey    string  `json:"logoKey"`
	R          float32 `json:"r"`
	G          float32 `json:"g"`
	B          float32 `json:"b"`
}

// Dependency represents a directed edge between two milestones.
type Dependency struct {
	ID       int64   `json:"id"`
	FromID   string  `json:"fromId"`
	ToID     string  `json:"toId"`
	Relation string  `json:"relation"` // requires, enables, progression
	FromAxis string  `json:"fromAxis"`
	ToAxis   string  `json:"toAxis"`
	X1       float64 `json:"x1"`
	Y1       float64 `json:"y1"`
	Z1       float64 `json:"z1"`
	X2       float64 `json:"x2"`
	Y2       float64 `json:"y2"`
	Z2       float64 `json:"z2"`
}

// ExcludedProtocol documents an insecure protocol deliberately omitted from Y.
type ExcludedProtocol struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Risk        string `json:"risk"`
	Replacement string `json:"replacement"`
	LogoKey     string `json:"logoKey"`
	SortOrder   int    `json:"sortOrder"`
}

// AxisSummary holds aggregated counts and percentages queried from v_axis_summary.
type AxisSummary struct {
	Axis             string  `json:"axis"`
	TotalCount       int     `json:"totalCount"`
	VerifiedCount    int     `json:"verifiedCount"`
	ImplementedCount int     `json:"implementedCount"`
	PartialCount     int     `json:"partialCount"`
	PlannedCount     int     `json:"plannedCount"`
	VerifiedPct      float64 `json:"verifiedPct"`
	BuiltPct         float64 `json:"builtPct"`
}

// FrontierBox represents a 3D bounding box [0..X] x [0..Y] x [0..Z].
type FrontierBox struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

// SQLSnippets exposes the schema and SQL views that feed OpenGL/WebGL/SVG.
type SQLSnippets struct {
	Schema      string `json:"schema"`
	NodesQuery  string `json:"nodesQuery"`
	EdgesQuery  string `json:"edgesQuery"`
	SummaryView string `json:"summaryView"`
}

// ModelData is the complete capability graph loaded from SQLite.
type ModelData struct {
	DatabasePath      string             `json:"databasePath"`
	GeneratedAt       string             `json:"generatedAt"`
	Axes              []Axis             `json:"axes"`
	Summaries         []AxisSummary      `json:"summaries"`
	Milestones        []Milestone        `json:"milestones"`
	Edges             []Dependency       `json:"edges"`
	ExcludedProtocols []ExcludedProtocol `json:"excludedProtocols"`
	Logos             []TechLogo         `json:"logos"`
	VerifiedFrontier  FrontierBox        `json:"verifiedFrontier"`
	BuiltHorizon      FrontierBox        `json:"builtHorizon"`
	SQLSnippets       SQLSnippets        `json:"sqlSnippets"`
}

func canonicalAxes() []Axis {
	return []Axis{
		{
			Code:        "X",
			Name:        "MIME Types & Rendering (Go / GoDeep)",
			ZeroLabel:   "Plain text (text/plain)",
			ApexLabel:   "Live Google Meet streaming (WebRTC + Opus + VP9/AV1 + JS/DOM + Camera/Mic)",
			Description: "All file types and MIME types Go/GoDeep can decode, interpret, and display/render from simple UTF-8 text up to real-time bidirectional browser video conferencing.",
		},
		{
			Code:        "Y",
			Name:        "Secure Protocols (Send & Receive)",
			ZeroLabel:   "Raw link frames",
			ApexLabel:   "Full modern secure stack (SSH, QUIC, Bluetooth, S3, HTTPS, HTTP/3, WireGuard, WebRTC) — zero insecure protocols (no Telnet, FTP, TFTP, RSH, SMBv1, SSL/TLS<1.2, WEP)",
			Description: "Network and transport protocols GoDeep can send and receive. Deliberately excludes cleartext and broken legacy protocols.",
		},
		{
			Code:        "Z",
			Name:        "Apple Silicon Native Depth (Dependency Order)",
			ZeroLabel:   "Hosted / Parallels VM only",
			ApexLabel:   "Complete native Mac takeover: m1n1 hypervisor replaced, GPU (AGX), NPU (ANE) & all coprocessor APIs implemented",
			Description: "Hardware bring-up depth on Apple M1 Pro (t6000 / J316sAP) ordered strictly by hardware dependency from EL2/MMU boot through RTKit coprocessors, GPU/NPU APIs, and replacing m1n1.",
		},
	}
}

func canonicalMilestones() []Milestone {
	return []Milestone{
		// --- Z Axis: Apple Silicon Native Depth (strict hardware dependency order) ---
		{
			ID: "z01_el2_mmu", Axis: "Z", SortOrder: 1, Pct: 4, X: 0, Y: 0, Z: 4, LogoKey: "apple",
			Name: "iBoot/m1n1 Handoff, EL2->EL1 VHE Drop & 4-Level MMU", ShortLabel: "EL2->EL1 + MMU (1TB)",
			Category: "Boot & MMU", Status: "native_verified", Package: "board/applem1, kernel/pgtable",
			SpecOrMIME: "ARM64 EL2 VHE / 48-bit VA", Evidence: "Native boot 2026-11-25 (IMG_2341.JPG)",
			Notes: "Self-relocation, VHE-aware HCR_EL2.E2H=1 drop to EL1, allocation-free 4-level page tables mapping DRAM at 0x100_0000_0000.",
		},
		{
			ID: "z02_pmgr_gpio_wdt", Axis: "Z", SortOrder: 2, Pct: 9, X: 0, Y: 0, Z: 9, LogoKey: "apple",
			Name: "PMGR Power Gates, GPIO, Watchdog & WFE Idle", ShortLabel: "PMGR + GPIO + WDT",
			Category: "Core SoC", Status: "native_verified", Package: "drivers/apple/{pmgr,gpio,wdt}, board/applem1",
			SpecOrMIME: "t6000 PMGR / WDT / WFE", Evidence: "Native boot 2026-11-26 (IMG_2342.JPG)",
			Notes: "Power domain dependency gating, pin muxing, 30s hardware watchdog (reboot), and generic timer event-stream WFE idle.",
		},
		{
			ID: "z03_spihid_spmi", Axis: "Z", SortOrder: 3, Pct: 14, X: 0, Y: 0, Z: 14, LogoKey: "keyboard",
			Name: "SPI-HID Keyboard, Multitouch Trackpad & SPMI/PWM", ShortLabel: "SPI-HID + SPMI/PWM",
			Category: "Built-in Input", Status: "native_verified", Package: "drivers/apple/{spi,spihid,spmi,fpwm}",
			SpecOrMIME: "Apple SPI HID / SPMI", Evidence: "Native boot 2026-11-26 (121/121 CRC-ok)",
			Notes: "Internal keyboard and multitouch trackpad over SPI3 + ready GPIO, SPMI PMIC bus, and FPWM keyboard backlight.",
		},
		{
			ID: "z04_smp_10core", Axis: "Z", SortOrder: 4, Pct: 20, X: 0, Y: 0, Z: 20, LogoKey: "arm",
			Name: "10-Core SMP (8 Firestorm + 2 Icestorm)", ShortLabel: "10-Core SMP",
			Category: "SMP Scheduler", Status: "native_verified", Package: "board/applem1/smp*.go, runtime",
			SpecOrMIME: "Spin-table + TPIDR_EL1", Evidence: "Native boot 2026-12-05 (10/10 cores, TestSMP pass)",
			Notes: "All 10 cores active with GOMAXPROCS=10, per-core IRQ stacks, Normal-WB spin table, and crash-loop policy guard.",
		},
		{
			ID: "z05_aic2_irq", Axis: "Z", SortOrder: 5, Pct: 26, X: 0, Y: 0, Z: 26, LogoKey: "arm",
			Name: "AIC2 Real EL1 IRQ/FIQ, Timer FIQ & WFI Idle", ShortLabel: "AIC2 Real IRQ/FIQ",
			Category: "Interrupts", Status: "partial", Package: "drivers/apple/aic, kernel/irq",
			SpecOrMIME: "Apple Interrupt Controller v2", Evidence: "Polled 1 ms event loop built; real EL1 IRQ/FIQ pending",
			Notes: "Replacing 1 ms polling with true EL1 IRQ/FIQ exceptions, timer FIQ, per-core IPIs, and low-wake WFI idle.",
		},
		{
			ID: "z06_dart_sart_rtkit", Axis: "Z", SortOrder: 6, Pct: 32, X: 0, Y: 0, Z: 32, LogoKey: "apple",
			Name: "DART IOMMU, SART & ASC RTKit Mailbox", ShortLabel: "DART + SART + RTKit",
			Category: "IOMMU & Coproc Base", Status: "native_verified", Package: "drivers/apple/{dart,sart,asc}, kernel/rtkit",
			SpecOrMIME: "DART t6000 / RTKit v11-12", Evidence: "Native boot 2026-12-07 (nvme0, smc, sio, dcp0 up)",
			Notes: "16 KB-aligned DART IOMMU translation, SART address filter, and ASC mailbox protocol unlocking all Apple coprocessors.",
		},
		{
			ID: "z07_smc", Axis: "Z", SortOrder: 7, Pct: 38, X: 0, Y: 0, Z: 38, LogoKey: "apple",
			Name: "SMC Coprocessor (Battery, Thermals, Lid, Power GPIO)", ShortLabel: "SMC Power & Sensors",
			Category: "Power Management", Status: "native_verified", Package: "drivers/apple/smc",
			SpecOrMIME: "Apple SMC over RTKit", Evidence: "Native boot 2026-12-05 (battery, temps, lid, Wi-Fi GPIO)",
			Notes: "Reads key sensors, battery/charger, lid state, and drives Wi-Fi power GPIO; full halt power-off verification remaining.",
		},
		{
			ID: "z08_ans2_nvme", Axis: "Z", SortOrder: 8, Pct: 44, X: 0, Y: 0, Z: 44, LogoKey: "nvme",
			Name: "ANS2 NVMe SSD, GODEEPDATA FAT32 & SQLFS", ShortLabel: "ANS2 SSD + Storage",
			Category: "Storage", Status: "native_verified", Package: "drivers/apple/ans, drivers/nvme, fs/sqlfs",
			SpecOrMIME: "Apple Fabric ANS2 / NVMMU", Evidence: "Native boot 2026-12-05 (nvme0p5 mounted, TestSQLite pass)",
			Notes: "500 GB APPLE SSD AP0512R read/write fenced strictly to GODEEPDATA partition, plus raw SQLite filesystem (sqlfs).",
		},
		{
			ID: "z09_pcie_wifi_bt", Axis: "Z", SortOrder: 9, Pct: 50, X: 0, Y: 0, Z: 50, LogoKey: "wifi",
			Name: "PCIe Root Complex -> BCM4387 Wi-Fi & Bluetooth", ShortLabel: "PCIe + Wi-Fi + BT",
			Category: "Wireless & PCIe", Status: "native_verified", Package: "drivers/apple/pcie, drivers/broadcom/{brcmfmac,btbcm}",
			SpecOrMIME: "Apple PCIe / Broadcom 4387", Evidence: "Native boot 2026-12-05 (DHCP Wi-Fi + BT encrypted mouse)",
			Notes: "PCIe root complex with RID->SID DARTs, BCM4387 Wi-Fi 6 WPA2 DHCP, and Bluetooth HCI with encrypted HID mouse.",
		},
		{
			ID: "z10_usbc_dwc3", Axis: "Z", SortOrder: 10, Pct: 56, X: 0, Y: 0, Z: 56, LogoKey: "usbc",
			Name: "USB-C PD (I2C/CD3217) & DWC3 Host/Gadget CDC-NCM", ShortLabel: "USB-C PD + DWC3",
			Category: "USB-C", Status: "partial", Package: "drivers/apple/{i2c,cd321x,dwc3}, drivers/usb/xhci",
			SpecOrMIME: "DWC3 DRD / TI CD3217", Evidence: "Waiting-for-cable verified 11-26; USB3 ATC PHY & gadget untested",
			Notes: "PASemi I2C, CD321x PD status, USB2 xHCI host (HID/hubs/storage/ECM), and CDC-NCM gadget link code built.",
		},
		{
			ID: "z11_sio_audio", Axis: "Z", SortOrder: 11, Pct: 62, X: 0, Y: 0, Z: 62, LogoKey: "audio",
			Name: "SIO Coprocessor & Audio (MCA, ADMAC, TAS2764, CS42L84, AOP)", ShortLabel: "SIO + Audio Stack",
			Category: "Audio & Smart I/O", Status: "partial", Package: "drivers/apple/{sio,mca,admac,audio}",
			SpecOrMIME: "RTKit SIO v9 / I2S / TDM", Evidence: "SIO RTKit v9 ready 2026-12-07; DMA/speaker playback untested",
			Notes: "Smart I/O coprocessor online with shared DMA buffer; MCA, ADMAC, 6x TAS2764 amps, CS42L84 jack, AOP mics pending.",
		},
		{
			ID: "z12_dcp_iomfb", Axis: "Z", SortOrder: 12, Pct: 68, X: 0, Y: 0, Z: 68, LogoKey: "display",
			Name: "DCP Display Coprocessor (IOMFB 13.5, VSync, Brightness)", ShortLabel: "DCP + IOMFB Display",
			Category: "Display Coprocessor", Status: "partial", Package: "drivers/apple/dcp, pkg/compositor",
			SpecOrMIME: "DCP RTKit + IOMFB 13.5", Evidence: "DCP RTKit up 12-07; IOMFB transport written 12-08 (untested)",
			Notes: "Replaces m1n1 simplefb with hardware display planes, VSync channel, mode setting, and panel brightness control.",
		},
		{
			ID: "z13_acio_dp855", Axis: "Z", SortOrder: 13, Pct: 74, X: 0, Y: 0, Z: 74, LogoKey: "thunderbolt",
			Name: "Thunderbolt 4 / USB4 (ACIO) & External Display (DP855)", ShortLabel: "Thunderbolt/USB4 + HDMI",
			Category: "External I/O", Status: "partial", Package: "drivers/apple/{acio,dp855}, drivers/usb4",
			SpecOrMIME: "USB4 NHI / Parade DP855", Evidence: "Host-tested packets & DROMs; no real TB4/HDMI hardware run yet",
			Notes: "M3 RTKit, NHI control ring, root router enumeration, and DP-over-USB4 / HDMI bridge; connection-manager tunnels pending.",
		},
		{
			ID: "z14_media_isp", Axis: "Z", SortOrder: 14, Pct: 80, X: 0, Y: 0, Z: 80, LogoKey: "camera",
			Name: "Hardware Video Engines (AVD/AVE/JPEG) & ISP Camera", ShortLabel: "AVD/AVE Media + ISP",
			Category: "Media & Camera", Status: "partial", Package: "drivers/apple/{media,isp}",
			SpecOrMIME: "AVD/AVE/JPEG / Apple ISP", Evidence: "Scaffolding built; firmware capture/decode jobs not yet run",
			Notes: "Hardware video encode/decode, scaler, JPEG engine, and FaceTime HD ISP camera firmware boot & frame rings.",
		},
		{
			ID: "z15_agx_gpu", Axis: "Z", SortOrder: 15, Pct: 86, X: 0, Y: 0, Z: 86, LogoKey: "gpu",
			Name: "Apple AGX GPU (UAT, Firmware Init, Compute & 3D Render APIs)", ShortLabel: "AGX 16-Core GPU APIs",
			Category: "GPU", Status: "native_verified", Package: "drivers/apple/agx, drivers/apple/agx/fw",
			SpecOrMIME: "AGX G13S / UAT / Metal-class", Evidence: "2026-12-14 12:09 Mac (IMG_2487.MOV): agx test PASS (nop 1.482ms, seq32 256 words verified 1.332ms, stamp 0x400)",
			Notes: "16-core G13S GPU firmware boot, UAT page tables, kernel channels, EventManager, ComputeQueue, G13 ISA compute shaders verified on real silicon; Stage 5 tiler/3D render next.",
		},
		{
			ID: "z16_ane_npu", Axis: "Z", SortOrder: 16, Pct: 93, X: 0, Y: 0, Z: 93, LogoKey: "npu",
			Name: "Apple Neural Engine (ANE / NPU) Compute & Graph API", ShortLabel: "ANE (NPU) APIs",
			Category: "Neural Engine", Status: "partial", Package: "drivers/apple/ane",
			SpecOrMIME: "Apple ANE Task Queue", Evidence: "Task Queue & DART descriptor scaffolding built; untested on Mac",
			Notes: "Direct NPU task submission, DART-mapped weight/tensor descriptors, and Go inference graph API.",
		},
		{
			ID: "z17_replace_m1n1", Axis: "Z", SortOrder: 17, Pct: 100, X: 0, Y: 0, Z: 100, LogoKey: "m1n1",
			Name: "Full m1n1 Hypervisor Replacement (Native iBoot Stage-1, EL2 VHE, ADT, kexec)", ShortLabel: "Replace m1n1 100%",
			Category: "Hypervisor / Firmware Apex", Status: "partial", Package: "cmd/goboot, pkg/goboot/*, board/goboot",
			SpecOrMIME: "GoBoot Stage 1+2 / EL2 VHE / ADT", Evidence: "2026-12-13 GoBoot stage 1+2 confirmed native (zero m1n1 in boot chain); proxy & hypervisor pending",
			Notes: "GoBoot replaces m1n1 stage 1 & stage 2 for native Mac boot (with GPU/DCP/SIO/ISP/ACIO handoffs); remaining gaps are USB CDC-ACM proxy and EL2 hypervisor guest entry.",
		},

		// --- Y Axis: Secure Send & Receive Protocols (no insecure protocols) ---
		{
			ID: "y01_arp_ip_icmp", Axis: "Y", SortOrder: 1, Pct: 5, X: 0, Y: 5, Z: 0, LogoKey: "network",
			Name: "ARP / IPv4 / ICMP", ShortLabel: "ARP / IPv4 / ICMP",
			Category: "Link & Network", Status: "native_verified", Package: "net/netstack",
			SpecOrMIME: "RFC 826 / 791 / 792", Evidence: "Parallels + Mac native boot 2026-12-05",
			Notes: "gVisor TCP/IP link & network layer with ICMP ping capability.",
		},
		{
			ID: "y02_dhcp_sntp", Axis: "Y", SortOrder: 2, Pct: 10, X: 0, Y: 10, Z: 0, LogoKey: "network",
			Name: "DHCPv4 & SNTP/NTP", ShortLabel: "DHCP + NTP",
			Category: "Bootstrap & Time", Status: "native_verified", Package: "net/netstack/{dhcp,sntp}.go",
			SpecOrMIME: "RFC 2131 / 4330", Evidence: "Mac native boot 2026-12-05 (192.168.4.44/22 + clock sync)",
			Notes: "DHCP lease acquisition + half-lease renewal and SNTP wall-clock synchronization.",
		},
		{
			ID: "y03_tcp_udp", Axis: "Y", SortOrder: 3, Pct: 16, X: 0, Y: 16, Z: 0, LogoKey: "network",
			Name: "TCP & UDP (gVisor Netstack)", ShortLabel: "TCP & UDP",
			Category: "Transport", Status: "native_verified", Package: "net/netstack, kernel/cap",
			SpecOrMIME: "RFC 9293 / 768", Evidence: "Parallels + Mac native boot 2026-12-05",
			Notes: "Capability-gated Listen/Dial sockets via cap.Net and gonet.",
		},
		{
			ID: "y04_dns_doh_dot", Axis: "Y", SortOrder: 4, Pct: 22, X: 0, Y: 22, Z: 0, LogoKey: "network",
			Name: "DNS -> Encrypted DNS (DoH / DoT)", ShortLabel: "DNS / DoH / DoT",
			Category: "Name Resolution", Status: "implemented", Package: "net/netstack/dns.go, apps/focus",
			SpecOrMIME: "RFC 1035 / 8484 / 7858", Evidence: "Host + Parallels; Focus DNS policy engine tested",
			Notes: "UDP/TCP DNS resolver with capability gating; moving toward DoH/DoT encrypted defaults.",
		},
		{
			ID: "y05_tls13", Axis: "Y", SortOrder: 5, Pct: 28, X: 0, Y: 28, Z: 0, LogoKey: "tls",
			Name: "TLS 1.3 & X.509 (Mozilla Root Bundle, mTLS)", ShortLabel: "TLS 1.3 / mTLS",
			Category: "Transport Security", Status: "implemented", Package: "crypto/tls, x/crypto/x509roots/fallback",
			SpecOrMIME: "RFC 8446", Evidence: "Embedded Mozilla roots + GoOutside mTLS tested",
			Notes: "Modern TLS 1.2/1.3 only with ARM64 AES/SHA/PMULL hardware crypto; SSLv2/3 and TLS 1.0/1.1 excluded.",
		},
		{
			ID: "y06_https", Axis: "Y", SortOrder: 6, Pct: 34, X: 0, Y: 34, Z: 0, LogoKey: "https",
			Name: "HTTPS (HTTP/1.1 & HTTP/2 over TLS)", ShortLabel: "HTTPS (H1/H2)",
			Category: "Web & API", Status: "implemented", Package: "net/http, apps/sh/{curl,httpd}.go, apps/gomium",
			SpecOrMIME: "RFC 9110 / 9113", Evidence: "curl, httpd, and Gomium HTTP fetch pass host & Parallels checks",
			Notes: "Full HTTP/1.1 and HTTP/2 client/server with TLS verification.",
		},
		{
			ID: "y07_ssh_sftp", Axis: "Y", SortOrder: 7, Pct: 40, X: 0, Y: 40, Z: 0, LogoKey: "ssh",
			Name: "SSH v2 & SFTP v3", ShortLabel: "SSH + SFTP",
			Category: "Remote Shell & Files", Status: "native_verified", Package: "apps/sshd, apps/sh/sshcmd.go",
			SpecOrMIME: "RFC 4251-4254 / SFTP v3", Evidence: "sshd listening on :22 on Mac 12-05; SSH + SFTP verified on Parallels",
			Notes: "Public-key Ed25519 SSH server/client, SFTP v3 server, and IPC forwarding; replaces insecure Telnet/RSH/FTP.",
		},
		{
			ID: "y08_quic_gooutside", Axis: "Y", SortOrder: 8, Pct: 47, X: 0, Y: 47, Z: 0, LogoKey: "quic",
			Name: "QUIC (RFC 9000) & GoOutside / GoShare", ShortLabel: "QUIC + GoOutside",
			Category: "Multiplexed UDP / P2P", Status: "native_verified", Package: "pkg/gooutside, github.com/quic-go/quic-go",
			SpecOrMIME: "RFC 9000 / ALPN godeep-gooutside/1", Evidence: "GoOutside UDP :5640 up on Mac 12-05; remote desktop/share on Parallels",
			Notes: "Single TLS 1.3 QUIC connection for exec, dmesg, screen streaming, clipboard, file push, and GoShare AirDrop-style transfer.",
		},
		{
			ID: "y09_bluetooth", Axis: "Y", SortOrder: 9, Pct: 53, X: 0, Y: 53, Z: 0, LogoKey: "bluetooth",
			Name: "Bluetooth LE & BR/EDR (HCI, L2CAP, SMP SC, GATT, HIDP)", ShortLabel: "Bluetooth LE & Classic",
			Category: "Wireless PAN", Status: "native_verified", Package: "net/bluetooth, drivers/broadcom/btbcm",
			SpecOrMIME: "Bluetooth Core 5.x / SMP P-256", Evidence: "Native boot 2026-12-05 (MX Master 3S encrypted HID connected)",
			Notes: "Pure-Go LE + BR/EDR host with LE Secure Connections (P-256 + AES-CMAC), SSP, GATT, and HIDP.",
		},
		{
			ID: "y10_9p2000l", Axis: "Y", SortOrder: 10, Pct: 59, X: 0, Y: 59, Z: 0, LogoKey: "plan9",
			Name: "9P2000.L Filesystem Protocol", ShortLabel: "9P2000.L",
			Category: "Distributed Filesystem", Status: "implemented", Package: "fs/ninep, drivers/virtio/p9, tools/ninepd",
			SpecOrMIME: "Plan 9 9P2000.L", Evidence: "Parallels host: share + mount9p over cap.Net",
			Notes: "Read/write 9P2000.L client and server over virtio or TCP without insecure SMBv1.",
		},
		{
			ID: "y11_git_https_ssh", Axis: "Y", SortOrder: 11, Pct: 65, X: 0, Y: 65, Z: 0, LogoKey: "git",
			Name: "Git Smart Protocol (HTTPS / SSH)", ShortLabel: "Git (HTTPS/SSH)",
			Category: "Code Transport", Status: "implemented", Package: "apps/sh/gitcmd.go, go-git/v5",
			SpecOrMIME: "Git Packfile / Smart HTTP/SSH", Evidence: "Pure-Go go-git clone/fetch/pull/push on hosted build",
			Notes: "Authenticated repository sync over HTTPS/SSH; bare-metal VFS wiring pending.",
		},
		{
			ID: "y12_wireguard_tailscale", Axis: "Y", SortOrder: 12, Pct: 71, X: 0, Y: 71, Z: 0, LogoKey: "wireguard",
			Name: "WireGuard & Tailscale Mesh", ShortLabel: "WireGuard / Tailscale",
			Category: "Encrypted Mesh VPN", Status: "partial", Package: "net/tailscale, tailscale.com, wireguard-go",
			SpecOrMIME: "Noise_IKpsk2 / Tailscale", Evidence: "Hosted tsnet works; godeep bare-metal backend returns ErrUnsupported",
			Notes: "Zero-trust mesh networking; needs GOOS=godeep netstack backend integration.",
		},
		{
			ID: "y13_websocket_wss", Axis: "Y", SortOrder: 13, Pct: 77, X: 0, Y: 77, Z: 0, LogoKey: "websocket",
			Name: "WebSocket Secure (WSS, RFC 6455)", ShortLabel: "WebSocket (WSS)",
			Category: "Realtime Messaging", Status: "partial", Package: "github.com/coder/websocket",
			SpecOrMIME: "RFC 6455 over TLS 1.3", Evidence: "Library in go.mod; Gomium browser API wiring pending",
			Notes: "Full-duplex encrypted framing over HTTPS for interactive web apps.",
		},
		{
			ID: "y14_http3_grpc", Axis: "Y", SortOrder: 14, Pct: 83, X: 0, Y: 83, Z: 0, LogoKey: "quic",
			Name: "HTTP/3 & gRPC (Protobuf over H2/H3)", ShortLabel: "HTTP/3 & gRPC",
			Category: "Modern Web & RPC", Status: "planned", Package: "github.com/quic-go/quic-go/http3",
			SpecOrMIME: "RFC 9114 / gRPC", Evidence: "quic-go already in go.mod; HTTP/3 transport not wired in curl/gomium",
			Notes: "0-RTT / QPACK HTTP/3 and typed RPC services over QUIC and HTTP/2.",
		},
		{
			ID: "y15_s3_sigv4", Axis: "Y", SortOrder: 15, Pct: 89, X: 0, Y: 89, Z: 0, LogoKey: "s3",
			Name: "S3 Object Storage API (AWS SigV4 over HTTPS)", ShortLabel: "S3 (SigV4 HTTPS)",
			Category: "Cloud Object Storage", Status: "planned", Package: "planned (net/http + HMAC-SHA256)",
			SpecOrMIME: "S3 REST / AWS4-HMAC-SHA256", Evidence: "Not yet implemented; HTTPS & SHA-256 primitives exist",
			Notes: "Send/receive cloud object blobs and VFS S3 mount with SigV4 request signing.",
		},
		{
			ID: "y16_mdns_jmap_dav", Axis: "Y", SortOrder: 16, Pct: 94, X: 0, Y: 94, Z: 0, LogoKey: "network",
			Name: "mDNS/DNS-SD, CalDAV/CardDAV & JMAP/SMTP+TLS", ShortLabel: "mDNS + JMAP/SMTP+TLS",
			Category: "Discovery & Messaging", Status: "planned", Package: "planned",
			SpecOrMIME: "RFC 6762 / 8620 / 8314", Evidence: "Not yet implemented (GoOutside uses custom LAN probe)",
			Notes: "Encrypted mail/calendar/contact sync and local service discovery without cleartext POP3/IMAP.",
		},
		{
			ID: "y17_webrtc", Axis: "Y", SortOrder: 17, Pct: 100, X: 0, Y: 100, Z: 0, LogoKey: "webrtc",
			Name: "WebRTC (ICE/STUN/TURN, DTLS-SRTP, SCTP DataChannels)", ShortLabel: "WebRTC (Meet Stack)",
			Category: "Realtime A/V Apex", Status: "planned", Package: "planned (pure-Go ICE/DTLS/SRTP/RTP)",
			SpecOrMIME: "RFC 8445 / 5764 / 8831", Evidence: "Not yet implemented; prerequisite for 100% X-axis Google Meet",
			Notes: "Encrypted peer-to-peer / SFU media & data streaming with DTLS-SRTP and congestion control.",
		},

		// --- X Axis: MIME Types & Rendering (low=plain text -> high=Google Meet streaming) ---
		{
			ID: "x01_plain_text", Axis: "X", SortOrder: 1, Pct: 4, X: 4, Y: 0, Z: 0, LogoKey: "text",
			Name: "Plain Text & ANSI Terminal", ShortLabel: "Plain Text / ANSI",
			Category: "Text & Console", Status: "native_verified", Package: "drivers/simplefb, kernel/vt, apps/less",
			SpecOrMIME: "text/plain, text/x-ansi", Evidence: "Native boot 2026-11-25 & 12-01 (2000-line scrollback + VT100)",
			Notes: "UTF-8 console text, 16/256/24-bit ANSI SGR sequences, scrollback, and pager.",
		},
		{
			ID: "x02_structured_text", Axis: "X", SortOrder: 2, Pct: 10, X: 10, Y: 0, Z: 0, LogoKey: "json",
			Name: "JSON, CSV, TSV, YAML, GDL & GSS Stylesheets", ShortLabel: "JSON / CSV / GDL / GSS",
			Category: "Structured Data & UI", Status: "implemented", Package: "encoding/json, pkg/gdl, kernel/style",
			SpecOrMIME: "application/json, text/csv, text/x-gdl", Evidence: "Host + Parallels unit tests and desktop bar rendering",
			Notes: "Structured configs, declarative UI layout documents (.gdl), and GoDeep stylesheets (.gss).",
		},
		{
			ID: "x03_markdown_code", Axis: "X", SortOrder: 3, Pct: 16, X: 16, Y: 0, Z: 0, LogoKey: "golang",
			Name: "Markdown & Syntax-Highlighted Source Code", ShortLabel: "Markdown & Code",
			Category: "Documents & Editor", Status: "implemented", Package: "apps/edit, apps/gomium",
			SpecOrMIME: "text/markdown, text/x-go", Evidence: "edit + Gomium Markdown tables/headings tested",
			Notes: "Full terminal syntax-highlighted editing and formatted Markdown tables/links in Gomium.",
		},
		{
			ID: "x04_sqlite3", Axis: "X", SortOrder: 4, Pct: 22, X: 22, Y: 0, Z: 0, LogoKey: "sqlite",
			Name: "SQLite3 Databases (Tables, Views & Queries)", ShortLabel: "SQLite3 Inspector",
			Category: "Databases", Status: "native_verified", Package: "pkg/sqlvfs, apps/gomium, apps/gotable",
			SpecOrMIME: "application/vnd.sqlite3", Evidence: "TestSQLite passed on Mac SSD 12-05; Gomium/GoTable render DBs",
			Notes: "Pure-Go SQLite3 reader/renderer inspecting schemas, views, and live table rows.",
		},
		{
			ID: "x05_core_raster", Axis: "X", SortOrder: 5, Pct: 28, X: 28, Y: 0, Z: 0, LogoKey: "image",
			Name: "Core Raster Images: PNG, JPEG, Animated GIF", ShortLabel: "PNG / JPEG / GIF",
			Category: "Raster Images", Status: "implemented", Package: "image/{png,jpeg,gif}, apps/sh/media.go, apps/gomium",
			SpecOrMIME: "image/png, image/jpeg, image/gif", Evidence: "view builtin + Gomium render PNG/JPEG/GIF on gpu.Display",
			Notes: "Stdlib pure-Go image decoding with frame-paced animated GIF playback.",
		},
		{
			ID: "x06_ext_raster", Axis: "X", SortOrder: 6, Pct: 34, X: 34, Y: 0, Z: 0, LogoKey: "image",
			Name: "Extended Raster: BMP, TIFF, WebP (VP8/VP8L)", ShortLabel: "BMP / TIFF / WebP",
			Category: "Raster Images", Status: "implemented", Package: "golang.org/x/image/{bmp,tiff,webp}, apps/gomium",
			SpecOrMIME: "image/bmp, image/tiff, image/webp", Evidence: "Compiled and wired into Gomium image decoder",
			Notes: "Lossy VP8 and lossless VP8L WebP plus BMP and TIFF decoding in pure Go.",
		},
		{
			ID: "x07_fonts_emoji", Axis: "X", SortOrder: 7, Pct: 40, X: 40, Y: 0, Z: 0, LogoKey: "font",
			Name: "TrueType/OpenType Fonts & Color UTF-8 Emoji", ShortLabel: "TTF/OTF + Color Emoji",
			Category: "Typography", Status: "native_verified", Package: "kernel/font, go-text/typesetting",
			SpecOrMIME: "font/ttf, font/otf", Evidence: "Native desktop 2026-12-01 (Go Mono/Regular + emoji.go)",
			Notes: "Anti-aliased glyph cache and built-in color UTF-8 emoji rendering.",
		},
		{
			ID: "x08_html5_basic", Axis: "X", SortOrder: 8, Pct: 46, X: 46, Y: 0, Z: 0, LogoKey: "html5",
			Name: "HTML5 (Flattened Text, Tables & Inline Images)", ShortLabel: "HTML5 Basic (Gomium)",
			Category: "Web Documents", Status: "implemented", Package: "apps/gomium/gomium.go, golang.org/x/net/html",
			SpecOrMIME: "text/html, application/xhtml+xml", Evidence: "Gomium unit tests + HTTP cache + desktop display",
			Notes: "WHATWG HTML5 parser rendering headings, links, code blocks, tables, and inline images.",
		},
		{
			ID: "x09_svg_vector", Axis: "X", SortOrder: 9, Pct: 52, X: 52, Y: 0, Z: 0, LogoKey: "svg",
			Name: "SVG & 2D Vector Graphics", ShortLabel: "SVG / 2D Vector",
			Category: "Vector Graphics", Status: "partial", Package: "kernel/gpu/draw.go, golang.org/x/image/vector",
			SpecOrMIME: "image/svg+xml", Evidence: "Anti-aliased path/circle rasterizer exists; oksvg/canvas not wired",
			Notes: "Pure-Go vector paths and gradients exist in kernel/gpu; full SVG DOM/path decoder planned.",
		},
		{
			ID: "x10_pdf", Axis: "X", SortOrder: 10, Pct: 58, X: 58, Y: 0, Z: 0, LogoKey: "pdf",
			Name: "PDF Documents (Parse -> Full Page Raster)", ShortLabel: "PDF Viewer",
			Category: "Paginated Docs", Status: "partial", Package: "apps/gomium/gomium.go",
			SpecOrMIME: "application/pdf", Evidence: "Gomium detects PDF version & streams; full content-stream raster pending",
			Notes: "Header/metadata extraction today; full pdfcpu + canvas content-stream rasterizer next.",
		},
		{
			ID: "x11_audio_codecs", Axis: "X", SortOrder: 11, Pct: 64, X: 64, Y: 0, Z: 0, LogoKey: "audio",
			Name: "Audio: WAV Waveform -> MP3, Opus, FLAC, Ogg", ShortLabel: "WAV -> Opus/MP3/FLAC",
			Category: "Audio Media", Status: "partial", Package: "apps/sh/media.go",
			SpecOrMIME: "audio/wav, audio/opus, audio/mpeg, audio/flac", Evidence: "WAV RIFF waveform visualizer works; compressed codecs & DAC out pending",
			Notes: "Pure-Go waveform viewer built; Opus/MP3/FLAC/Vorbis decoders feed ADMAC/MCA audio output.",
		},
		{
			ID: "x12_nextgen_images", Axis: "X", SortOrder: 12, Pct: 70, X: 70, Y: 0, Z: 0, LogoKey: "image",
			Name: "Next-Gen Images: AVIF, HEIC, JPEG XL, PSD, ICO/ICNS", ShortLabel: "AVIF / HEIC / JXL",
			Category: "Modern Images", Status: "planned", Package: "planned (pure-Go + wazero WASM codecs)",
			SpecOrMIME: "image/avif, image/heic, image/jxl", Evidence: "Cataloged in docs/os/gomium.md; decoders not yet added to go.mod",
			Notes: "Zero-cgo modern image formats via pure Go or wazero interpreter.",
		},
		{
			ID: "x13_css_layout", Axis: "X", SortOrder: 13, Pct: 76, X: 76, Y: 0, Z: 0, LogoKey: "css3",
			Name: "Full CSS2.1/CSS3 + Flexbox/Grid Layout (WPT/Acid2)", ShortLabel: "CSS2.1/3 Layout Engine",
			Category: "Browser Layout", Status: "partial", Package: "apps/gomium/engine",
			SpecOrMIME: "text/css, text/html", Evidence: "Tokenizer/selectors/cascade/block layout written; inline/paint/WPT pending",
			Notes: "Pure-Go Gomium engine targeting >=90% CSS2 WPT reftests + Acid2 + pkg/ca layer painting.",
		},
		{
			ID: "x14_wasm_js", Axis: "X", SortOrder: 14, Pct: 82, X: 82, Y: 0, Z: 0, LogoKey: "wasm",
			Name: "WebAssembly & ES2020+ JavaScript + Web APIs", ShortLabel: "WASM + ES2020 JS + DOM",
			Category: "Scripting & Web APIs", Status: "planned", Package: "planned (goja / wazero + DOM)",
			SpecOrMIME: "application/wasm, application/javascript", Evidence: "Designed in docs/os/gomium.md; runtime not yet integrated",
			Notes: "Cooperative-cancel JS VM + WebAssembly interpreter + Fetch/Canvas/MediaDevices Web APIs.",
		},
		{
			ID: "x15_video_decode", Axis: "X", SortOrder: 15, Pct: 88, X: 88, Y: 0, Z: 0, LogoKey: "video",
			Name: "Video Containers & Codecs: MP4/WebM (H.264, VP9, AV1)", ShortLabel: "MP4/WebM (H264/VP9/AV1)",
			Category: "Video Playback", Status: "planned", Package: "planned (go-mp4/ebml + dav1d/openh264 wasm + AVD)",
			SpecOrMIME: "video/mp4, video/webm", Evidence: "Not yet implemented; Apple AVD media scaffolding exists",
			Notes: "Demuxing and YUV->RGBA frame presentation into pkg/ca layers & DCP/AGX planes.",
		},
		{
			ID: "x16_3d_webgl_webgpu", Axis: "X", SortOrder: 16, Pct: 94, X: 94, Y: 0, Z: 0, LogoKey: "opengl",
			Name: "3D Models & Shaders: glTF, OpenGL ES, WebGL/WebGPU", ShortLabel: "glTF / WebGL / WebGPU",
			Category: "3D Rendering", Status: "planned", Package: "planned (drivers/apple/agx + pkg/ca)",
			SpecOrMIME: "model/gltf+json, model/gltf-binary", Evidence: "AGX GPU firmware up only; 3D shader/canvas pipeline pending",
			Notes: "Hardware-accelerated 3D scenes & WebGL/WebGPU canvas backed by Apple AGX.",
		},
		{
			ID: "x17_google_meet", Axis: "X", SortOrder: 17, Pct: 100, X: 100, Y: 0, Z: 0, LogoKey: "gmeet",
			Name: "Live Google Meet Streaming (WebRTC + Opus + VP9/AV1 + Live DOM/Canvas + Camera/Mic)", ShortLabel: "Google Meet (100% X)",
			Category: "Interactive Web Apex", Status: "planned", Package: "planned (Gomium + WebRTC + ISP + Audio + AGX)",
			SpecOrMIME: "application/x-webrtc-meet", Evidence: "Apex target combining full browser DOM/JS, WebRTC, A/V codecs, ISP & Audio",
			Notes: "Real-time multi-party encrypted video/audio call inside Gomium on native Apple Silicon.",
		},

		// --- XYZ Composite Trajectory Checkpoints ---
		{
			ID: "v01_boot1", Axis: "XYZ", SortOrder: 1, Pct: 4, X: 4, Y: 0, Z: 8, LogoKey: "godeep",
			Name: "2026-11-25 First Native Mac Boot", ShortLabel: "11-25 First Boot",
			Category: "Trajectory", Status: "native_verified", Package: "board/applem1, drivers/simplefb",
			SpecOrMIME: "text/plain on simplefb", Evidence: "screens/IMG_2341.JPG",
			Notes: "m1n1 -> EL2->EL1, 4-level MMU at 1 TB, shell text on 3456x2234 XDR display.",
		},
		{
			ID: "v02_boot2", Axis: "XYZ", SortOrder: 2, Pct: 7, X: 6, Y: 0, Z: 15, LogoKey: "godeep",
			Name: "2026-11-26 Native Keyboard & Trackpad", ShortLabel: "11-26 Input + WFE",
			Category: "Trajectory", Status: "native_verified", Package: "drivers/apple/{spihid,wdt,spmi}",
			SpecOrMIME: "SPI-HID + WFE", Evidence: "screens/IMG_2342.JPG",
			Notes: "Internal keyboard, multitouch trackpad, watchdog, SPMI, and WFE idle verified on Mac.",
		},
		{
			ID: "v03_desktop", Axis: "XYZ", SortOrder: 3, Pct: 19, X: 25, Y: 10, Z: 22, LogoKey: "godeep",
			Name: "2026-12-01 Native Desktop & Fonts", ShortLabel: "12-01 Desktop",
			Category: "Trajectory", Status: "native_verified", Package: "kernel/wm, kernel/font, pkg/ca",
			SpecOrMIME: "TTF + Emoji + PNG + VT100", Evidence: "screens/IMG_2372..2381",
			Notes: "Omarchy Tokyo Night desktop, terminal windows, and TrueType fonts running natively.",
		},
		{
			ID: "v04_smp_net_ssd", Axis: "XYZ", SortOrder: 4, Pct: 46, X: 38, Y: 52, Z: 48, LogoKey: "godeep",
			Name: "2026-12-05 10 Cores + SSD + Wi-Fi + BT + SSH/QUIC", ShortLabel: "12-05 10-Core+Net+SSD",
			Category: "Trajectory", Status: "native_verified", Package: "board/applem1, ans, brcmfmac, btbcm, sshd, gooutside",
			SpecOrMIME: "SQLite3 + FAT32 + Wi-Fi/BT/SSH/QUIC", Evidence: "GODEEPDATA:/godeep/log.txt (12-05 12:37)",
			Notes: "Breakthrough native boot: 10/10 cores, nvme0p5 mounted, TestSQLite pass, Wi-Fi DHCP, BT mouse, sshd & GoOutside.",
		},
		{
			ID: "v05_current_frontier", Axis: "XYZ", SortOrder: 5, Pct: 53, X: 46, Y: 58, Z: 54, LogoKey: "godeep",
			Name: "2026-12-08 Current Verified Frontier (RTKit SIO/DCP/AGX Up)", ShortLabel: "12-08 Frontier (Now)",
			Category: "Trajectory", Status: "native_verified", Package: "sio, dcp, agx, gomium, sqlfs",
			SpecOrMIME: "HTML5/PNG/PDF-detect + Secure QUIC/SSH/BT", Evidence: "12-07 20:24 boot (sio, dcp0, agx RTKit up) + 12-08 IOMFB",
			Notes: "Current position of GoDeep: core native hardware + secure networking + Gomium base viewer.",
		},
		{
			ID: "v06_daily_driver", Axis: "XYZ", SortOrder: 6, Pct: 80, X: 78, Y: 85, Z: 76, LogoKey: "godeep",
			Name: "Target: Daily-Driver Mac OS (DCP + Audio + AIC2 + S3 + H3 + Full CSS/JS)", ShortLabel: "Target Daily Driver",
			Category: "Trajectory", Status: "planned", Package: "aic, dcp, audio, dwc3, net, gomium/engine",
			SpecOrMIME: "Full CSS/PDF/Audio + H3/S3/WireGuard", Evidence: "Defined in NativeMac.md section 3",
			Notes: "Usable daily-driver OS on MacBook Pro with hardware display, speakers, USB-C, AIC2 IRQs, and full web/S3.",
		},
		{
			ID: "v07_singularity", Axis: "XYZ", SortOrder: 7, Pct: 100, X: 100, Y: 100, Z: 100, LogoKey: "godeep",
			Name: "100% Apex: m1n1 Replaced + GPU/NPU + All Secure Protocols + Google Meet", ShortLabel: "100% Apex",
			Category: "Trajectory", Status: "planned", Package: "Full GoDeep Native Stack",
			SpecOrMIME: "All MIMEs incl. Google Meet", Evidence: "End-state goal across X, Y, Z",
			Notes: "Zero dependency on m1n1, full GPU/NPU/coprocessor APIs, complete secure protocol suite, and live Google Meet.",
		},
	}
}

func canonicalDependencies() []Dependency {
	return []Dependency{
		// Z-axis strict dependency DAG (from -> to)
		{FromID: "z01_el2_mmu", ToID: "z02_pmgr_gpio_wdt", Relation: "requires"},
		{FromID: "z02_pmgr_gpio_wdt", ToID: "z03_spihid_spmi", Relation: "requires"},
		{FromID: "z01_el2_mmu", ToID: "z04_smp_10core", Relation: "requires"},
		{FromID: "z04_smp_10core", ToID: "z05_aic2_irq", Relation: "requires"},
		{FromID: "z01_el2_mmu", ToID: "z06_dart_sart_rtkit", Relation: "requires"},
		{FromID: "z02_pmgr_gpio_wdt", ToID: "z06_dart_sart_rtkit", Relation: "requires"},
		{FromID: "z06_dart_sart_rtkit", ToID: "z07_smc", Relation: "requires"},
		{FromID: "z06_dart_sart_rtkit", ToID: "z08_ans2_nvme", Relation: "requires"},
		{FromID: "z07_smc", ToID: "z09_pcie_wifi_bt", Relation: "requires"},
		{FromID: "z06_dart_sart_rtkit", ToID: "z09_pcie_wifi_bt", Relation: "requires"},
		{FromID: "z06_dart_sart_rtkit", ToID: "z10_usbc_dwc3", Relation: "requires"},
		{FromID: "z02_pmgr_gpio_wdt", ToID: "z10_usbc_dwc3", Relation: "requires"},
		{FromID: "z06_dart_sart_rtkit", ToID: "z11_sio_audio", Relation: "requires"},
		{FromID: "z06_dart_sart_rtkit", ToID: "z12_dcp_iomfb", Relation: "requires"},
		{FromID: "z10_usbc_dwc3", ToID: "z13_acio_dp855", Relation: "requires"},
		{FromID: "z12_dcp_iomfb", ToID: "z13_acio_dp855", Relation: "requires"},
		{FromID: "z06_dart_sart_rtkit", ToID: "z14_media_isp", Relation: "requires"},
		{FromID: "z06_dart_sart_rtkit", ToID: "z15_agx_gpu", Relation: "requires"},
		{FromID: "z12_dcp_iomfb", ToID: "z15_agx_gpu", Relation: "requires"},
		{FromID: "z06_dart_sart_rtkit", ToID: "z16_ane_npu", Relation: "requires"},
		{FromID: "z05_aic2_irq", ToID: "z17_replace_m1n1", Relation: "requires"},
		{FromID: "z08_ans2_nvme", ToID: "z17_replace_m1n1", Relation: "requires"},
		{FromID: "z12_dcp_iomfb", ToID: "z17_replace_m1n1", Relation: "requires"},
		{FromID: "z15_agx_gpu", ToID: "z17_replace_m1n1", Relation: "requires"},
		{FromID: "z16_ane_npu", ToID: "z17_replace_m1n1", Relation: "requires"},

		// Y-axis protocol layering
		{FromID: "y01_arp_ip_icmp", ToID: "y02_dhcp_sntp", Relation: "requires"},
		{FromID: "y01_arp_ip_icmp", ToID: "y03_tcp_udp", Relation: "requires"},
		{FromID: "y03_tcp_udp", ToID: "y04_dns_doh_dot", Relation: "requires"},
		{FromID: "y03_tcp_udp", ToID: "y05_tls13", Relation: "requires"},
		{FromID: "y05_tls13", ToID: "y06_https", Relation: "requires"},
		{FromID: "y03_tcp_udp", ToID: "y07_ssh_sftp", Relation: "requires"},
		{FromID: "y05_tls13", ToID: "y08_quic_gooutside", Relation: "requires"},
		{FromID: "y06_https", ToID: "y11_git_https_ssh", Relation: "requires"},
		{FromID: "y07_ssh_sftp", ToID: "y11_git_https_ssh", Relation: "requires"},
		{FromID: "y03_tcp_udp", ToID: "y12_wireguard_tailscale", Relation: "requires"},
		{FromID: "y05_tls13", ToID: "y13_websocket_wss", Relation: "requires"},
		{FromID: "y08_quic_gooutside", ToID: "y14_http3_grpc", Relation: "requires"},
		{FromID: "y06_https", ToID: "y15_s3_sigv4", Relation: "requires"},
		{FromID: "y05_tls13", ToID: "y16_mdns_jmap_dav", Relation: "requires"},
		{FromID: "y05_tls13", ToID: "y17_webrtc", Relation: "requires"},
		{FromID: "y08_quic_gooutside", ToID: "y17_webrtc", Relation: "requires"},

		// X-axis rendering pipeline
		{FromID: "x01_plain_text", ToID: "x02_structured_text", Relation: "requires"},
		{FromID: "x01_plain_text", ToID: "x03_markdown_code", Relation: "requires"},
		{FromID: "x02_structured_text", ToID: "x04_sqlite3", Relation: "requires"},
		{FromID: "x05_core_raster", ToID: "x06_ext_raster", Relation: "requires"},
		{FromID: "x01_plain_text", ToID: "x07_fonts_emoji", Relation: "requires"},
		{FromID: "x07_fonts_emoji", ToID: "x08_html5_basic", Relation: "requires"},
		{FromID: "x05_core_raster", ToID: "x08_html5_basic", Relation: "requires"},
		{FromID: "x08_html5_basic", ToID: "x09_svg_vector", Relation: "requires"},
		{FromID: "x09_svg_vector", ToID: "x10_pdf", Relation: "requires"},
		{FromID: "x06_ext_raster", ToID: "x12_nextgen_images", Relation: "requires"},
		{FromID: "x08_html5_basic", ToID: "x13_css_layout", Relation: "requires"},
		{FromID: "x13_css_layout", ToID: "x14_wasm_js", Relation: "requires"},
		{FromID: "x11_audio_codecs", ToID: "x15_video_decode", Relation: "requires"},
		{FromID: "x12_nextgen_images", ToID: "x15_video_decode", Relation: "requires"},
		{FromID: "x14_wasm_js", ToID: "x16_3d_webgl_webgpu", Relation: "requires"},
		{FromID: "x14_wasm_js", ToID: "x17_google_meet", Relation: "requires"},
		{FromID: "x15_video_decode", ToID: "x17_google_meet", Relation: "requires"},
		{FromID: "x16_3d_webgl_webgpu", ToID: "x17_google_meet", Relation: "requires"},

		// Cross-axis hardware <-> protocol <-> MIME enablement links
		{FromID: "z09_pcie_wifi_bt", ToID: "y09_bluetooth", Relation: "enables"},
		{FromID: "z09_pcie_wifi_bt", ToID: "y08_quic_gooutside", Relation: "enables"},
		{FromID: "z08_ans2_nvme", ToID: "x04_sqlite3", Relation: "enables"},
		{FromID: "y06_https", ToID: "x08_html5_basic", Relation: "enables"},
		{FromID: "z11_sio_audio", ToID: "x11_audio_codecs", Relation: "enables"},
		{FromID: "z14_media_isp", ToID: "x15_video_decode", Relation: "enables"},
		{FromID: "z15_agx_gpu", ToID: "x16_3d_webgl_webgpu", Relation: "enables"},
		{FromID: "z11_sio_audio", ToID: "x17_google_meet", Relation: "enables"},
		{FromID: "z12_dcp_iomfb", ToID: "x17_google_meet", Relation: "enables"},
		{FromID: "z14_media_isp", ToID: "x17_google_meet", Relation: "enables"},
		{FromID: "y17_webrtc", ToID: "x17_google_meet", Relation: "enables"},

		// Chronological 3D trajectory progression
		{FromID: "v01_boot1", ToID: "v02_boot2", Relation: "progression"},
		{FromID: "v02_boot2", ToID: "v03_desktop", Relation: "progression"},
		{FromID: "v03_desktop", ToID: "v04_smp_net_ssd", Relation: "progression"},
		{FromID: "v04_smp_net_ssd", ToID: "v05_current_frontier", Relation: "progression"},
		{FromID: "v05_current_frontier", ToID: "v06_daily_driver", Relation: "progression"},
		{FromID: "v06_daily_driver", ToID: "v07_singularity", Relation: "progression"},
	}
}

func canonicalExcludedProtocols() []ExcludedProtocol {
	return []ExcludedProtocol{
		{ID: "ex_telnet", Name: "Telnet", Category: "Remote Shell", Risk: "Cleartext credentials & keystrokes (TCP 23)", Replacement: "SSH v2 (apps/sshd)", LogoKey: "banned", SortOrder: 1},
		{ID: "ex_ftp", Name: "FTP", Category: "File Transfer", Risk: "Cleartext auth & unencrypted data channels (TCP 20/21)", Replacement: "SFTP v3 / GoShare QUIC", LogoKey: "banned", SortOrder: 2},
		{ID: "ex_tftp", Name: "TFTP", Category: "Boot / File Transfer", Risk: "Unauthenticated, unencrypted UDP file transfer (UDP 69)", Replacement: "GoOutside StreamPut / SFTP", LogoKey: "banned", SortOrder: 3},
		{ID: "ex_rsh", Name: "RSH / Rlogin / Rexec", Category: "Remote Execution", Risk: "Host-trust spoofing & cleartext session (TCP 512-514)", Replacement: "SSH v2 + GoOutside StreamExec", LogoKey: "banned", SortOrder: 4},
		{ID: "ex_legacy_tls", Name: "SSLv2 / SSLv3 / TLS 1.0 / TLS 1.1", Category: "Transport Crypto", Risk: "Broken ciphers, POODLE/BEAST, deprecated by RFC 8996", Replacement: "TLS 1.3 (min TLS 1.2) + QUIC", LogoKey: "banned", SortOrder: 5},
		{ID: "ex_smbv1", Name: "SMBv1 / CIFS", Category: "Network File Sharing", Risk: "Legacy unencrypted/vulnerable dialect (EternalBlue class)", Replacement: "9P2000.L / SFTP / S3 SigV4", LogoKey: "banned", SortOrder: 6},
		{ID: "ex_wep_tkip", Name: "WEP & WPA1-TKIP", Category: "Wireless Link", Risk: "Trivially crackable RC4 keystream recovery", Replacement: "WPA2-AES/CCMP & WPA3-SAE", LogoKey: "banned", SortOrder: 7},
		{ID: "ex_cleartext_mail", Name: "Cleartext POP3 / IMAP / LDAP / HTTP Basic", Category: "Messaging & Directory", Risk: "Unencrypted plaintext passwords and payloads", Replacement: "JMAP+TLS / IMAPS / LDAPS / HTTPS", LogoKey: "banned", SortOrder: 8},
	}
}
