package main

import (
	"encoding/base64"
	"fmt"

	"godeep/assets/logo"
)

// TechLogo stores a technology or brand icon inside SQLite (tech_logos table)
// so OpenGL/WebGL, the SVG exporter, and the UI inspector share one source.
type TechLogo struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	ColorHex  string `json:"colorHex"`
	Kind      string `json:"kind"` // "png" or "svg"
	SVGMarkup string `json:"svgMarkup"`
	DataURI   string `json:"dataUri"`
}

func svgLogo(key, label, colorHex, inner string) TechLogo {
	markup := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24">%s</svg>`, inner)
	uri := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(markup))
	return TechLogo{
		Key:       key,
		Label:     label,
		ColorHex:  colorHex,
		Kind:      "svg",
		SVGMarkup: markup,
		DataURI:   uri,
	}
}

func canonicalLogos() []TechLogo {
	godeepURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(logo.PNG192)
	return []TechLogo{
		{
			Key:      "godeep",
			Label:    "GoDeep",
			ColorHex: "#3ddc94",
			Kind:     "png",
			DataURI:  godeepURI,
		},
		svgLogo("apple", "Apple Silicon", "#e2e8f0",
			`<path fill="#e2e8f0" d="M16.6 12.7c0-2.1 1.7-3.1 1.8-3.2-1-1.4-2.5-1.6-3-1.6-1.3-.1-2.5.8-3.1.8-.6 0-1.6-.8-2.7-.7-1.4 0-2.7.8-3.4 2-1.5 2.5-.4 6.2 1 8.2.7 1 1.5 2.1 2.6 2 1 0 1.4-.7 2.7-.7 1.3 0 1.6.7 2.7.7 1.1 0 1.8-1 2.5-2 .8-1.1 1.1-2.2 1.1-2.3-.1 0-2.2-.8-2.2-3.2z"/><path fill="#3ddc94" d="M14.5 6.3c.6-.7 1-1.7.9-2.7-.9 0-1.9.6-2.5 1.3-.5.6-1 1.6-.9 2.6 1 .1 2-.5 2.5-1.2z"/>`),
		svgLogo("arm", "ARM64 Multi-Core", "#0091bd",
			`<rect x="6" y="6" width="12" height="12" rx="2" fill="#0091bd"/><rect x="9" y="9" width="6" height="6" rx="1" fill="#0f172a"/><path stroke="#7dd3fc" stroke-width="1.6" d="M9 3v3M12 3v3M15 3v3M9 18v3M12 18v3M15 18v3M3 9h3M3 12h3M3 15h3M18 9h3M18 12h3M18 15h3"/>`),
		svgLogo("keyboard", "SPI-HID Input", "#38bdf8",
			`<rect x="2.5" y="6" width="19" height="12" rx="2.5" fill="#1e293b" stroke="#38bdf8" stroke-width="1.6"/><path fill="#38bdf8" d="M5 9h2v2H5zm3 0h2v2H8zm3 0h2v2h-2zm3 0h2v2h-2zm3 0h2v2h-2zM5 12h2v2H5zm3 0h8v2H8zm9 0h2v2h-2zM7 15h10v1.5H7z"/>`),
		svgLogo("nvme", "NVMe / ANS2 SSD", "#22c55e",
			`<rect x="3" y="7" width="18" height="10" rx="1.8" fill="#14532d" stroke="#22c55e" stroke-width="1.6"/><rect x="6" y="9.5" width="4" height="5" rx="0.6" fill="#4ade80"/><rect x="12" y="9.5" width="4" height="5" rx="0.6" fill="#4ade80"/><path stroke="#bbf7d0" stroke-width="1.5" d="M18 9v6"/>`),
		svgLogo("wifi", "Wi-Fi 6 (802.11ax)", "#38bdf8",
			`<path fill="none" stroke="#38bdf8" stroke-width="2" stroke-linecap="round" d="M3 9.5a13 13 0 0 1 18 0M6.2 13a8.5 8.5 0 0 1 11.6 0M9.5 16.5a4 4 0 0 1 5 0"/><circle cx="12" cy="19.5" r="1.6" fill="#38bdf8"/>`),
		svgLogo("usbc", "USB-C / DWC3", "#f59e0b",
			`<rect x="3" y="8" width="18" height="8" rx="4" fill="#1e293b" stroke="#f59e0b" stroke-width="1.8"/><rect x="7" y="11" width="10" height="2" rx="1" fill="#fbbf24"/>`),
		svgLogo("audio", "Apple Audio / I2S", "#ec4899",
			`<path fill="#ec4899" d="M4 9.5h4l5-4v13l-5-4H4z"/><path fill="none" stroke="#f472b6" stroke-width="1.8" stroke-linecap="round" d="M16 8.5a5 5 0 0 1 0 7M18.5 6a8.5 8.5 0 0 1 0 12"/>`),
		svgLogo("display", "Retina XDR / DCP", "#60a5fa",
			`<rect x="2.5" y="4" width="19" height="13" rx="2" fill="#1e3a8a" stroke="#60a5fa" stroke-width="1.7"/><path stroke="#93c5fd" stroke-width="1.8" stroke-linecap="round" d="M8 20h8M12 17v3"/>`),
		svgLogo("thunderbolt", "Thunderbolt 4 / USB4", "#38bdf8",
			`<circle cx="12" cy="12" r="9.5" fill="#0c4a6e" stroke="#38bdf8" stroke-width="1.6"/><path fill="#7dd3fc" d="M13.5 4.5L7.5 13h4l-1.5 6.5 6.5-8.5h-4z"/>`),
		svgLogo("camera", "ISP Camera", "#a855f7",
			`<rect x="3" y="6.5" width="18" height="13" rx="2.5" fill="#3b0764" stroke="#a855f7" stroke-width="1.6"/><circle cx="12" cy="13" r="4" fill="#0f172a" stroke="#d8b4fe" stroke-width="1.6"/><circle cx="12" cy="13" r="1.6" fill="#d8b4fe"/>`),
		svgLogo("gpu", "Apple AGX GPU", "#22d3ee",
			`<polygon points="12,3 20.5,7.8 20.5,16.2 12,21 3.5,16.2 3.5,7.8" fill="#083344" stroke="#22d3ee" stroke-width="1.7"/><polygon points="12,3 20.5,7.8 12,12.5 3.5,7.8" fill="#06b6d4" opacity="0.65"/><path stroke="#a5f3fc" stroke-width="1.3" d="M12 12.5V21"/>`),
		svgLogo("npu", "Apple Neural Engine", "#c084fc",
			`<circle cx="6" cy="7" r="2.2" fill="#c084fc"/><circle cx="6" cy="17" r="2.2" fill="#c084fc"/><circle cx="12" cy="12" r="2.6" fill="#e879f9"/><circle cx="18" cy="7" r="2.2" fill="#c084fc"/><circle cx="18" cy="17" r="2.2" fill="#c084fc"/><path stroke="#a855f7" stroke-width="1.5" d="M7.8 8.2l2.6 2.4M7.8 15.8l2.6-2.4M16.2 8.2l-2.6 2.4M16.2 15.8l-2.6-2.4"/>`),
		svgLogo("m1n1", "m1n1 Replacement Apex", "#facc15",
			`<path fill="#422006" stroke="#facc15" stroke-width="1.7" d="M12 3l8 3.2v5.5c0 4.7-3.4 8.2-8 9.8-4.6-1.6-8-5.1-8-9.8V6.2z"/><path fill="#fde047" d="M12 6.8l4.5 2v3.3c0 2.7-1.9 4.9-4.5 5.9-2.6-1-4.5-3.2-4.5-5.9V8.8z"/>`),
		svgLogo("network", "TCP/IP / Netstack", "#818cf8",
			`<circle cx="12" cy="12" r="9" fill="#1e1b4b" stroke="#818cf8" stroke-width="1.7"/><ellipse cx="12" cy="12" rx="4.2" ry="9" fill="none" stroke="#a5b4fc" stroke-width="1.3"/><path stroke="#a5b4fc" stroke-width="1.3" d="M3.5 9h17M3.5 15h17"/>`),
		svgLogo("tls", "TLS 1.3 Security", "#34d399",
			`<rect x="5" y="10" width="14" height="10" rx="2" fill="#064e3b" stroke="#34d399" stroke-width="1.7"/><path fill="none" stroke="#6ee7b7" stroke-width="1.8" d="M8 10V7.5a4 4 0 0 1 8 0V10"/><circle cx="12" cy="15" r="1.6" fill="#6ee7b7"/>`),
		svgLogo("https", "HTTPS / HTTP2", "#38bdf8",
			`<path fill="#0c4a6e" stroke="#38bdf8" stroke-width="1.7" d="M12 3l7.5 3v5.8c0 4.5-3.2 7.8-7.5 9.2-4.3-1.4-7.5-4.7-7.5-9.2V6z"/><path fill="none" stroke="#bae6fd" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="M8.8 12.2l2.1 2.1 4.4-4.5"/>`),
		svgLogo("ssh", "SSH v2 / SFTP", "#4ade80",
			`<rect x="3" y="4.5" width="18" height="15" rx="2.5" fill="#052e16" stroke="#4ade80" stroke-width="1.7"/><path fill="none" stroke="#86efac" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="M6.8 9.5l3 2.5-3 2.5M11.5 14.5h5"/>`),
		svgLogo("quic", "QUIC / HTTP3", "#a855f7",
			`<circle cx="12" cy="12" r="9" fill="#3b0764" stroke="#c084fc" stroke-width="1.7"/><path fill="#facc15" d="M13 5l-5 8h4l-1 6 5-8h-4z"/>`),
		svgLogo("bluetooth", "Bluetooth LE & Classic", "#2563eb",
			`<rect x="4" y="2.5" width="16" height="19" rx="7" fill="#1d4ed8"/><path fill="none" stroke="#ffffff" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="M8.5 8.5l6.5 6.2-3.3 3.1V6.2l3.3 3.1-6.5 6.2"/>`),
		svgLogo("plan9", "9P2000.L Protocol", "#fb923c",
			`<polygon points="12,3.5 19.5,7.8 19.5,16.2 12,20.5 4.5,16.2 4.5,7.8" fill="#431407" stroke="#fb923c" stroke-width="1.6"/><path stroke="#fdba74" stroke-width="1.5" d="M4.5 7.8L12 12l7.5-4.2M12 12v8.5"/>`),
		svgLogo("git", "Git Smart Protocol", "#f05032",
			`<rect x="4" y="4" width="16" height="16" rx="3.5" transform="rotate(45 12 12)" fill="#f05032"/><circle cx="12" cy="7.8" r="1.5" fill="#fff"/><circle cx="12" cy="15.8" r="1.5" fill="#fff"/><circle cx="15.5" cy="11.8" r="1.5" fill="#fff"/><path stroke="#fff" stroke-width="1.6" d="M12 9.3v5M12 9.8l3.5 2"/>`),
		svgLogo("wireguard", "Tailscale / WireGuard", "#64748b",
			`<circle cx="6.5" cy="6.5" r="1.8" fill="#94a3b8"/><circle cx="12" cy="6.5" r="1.8" fill="#94a3b8"/><circle cx="17.5" cy="6.5" r="1.8" fill="#94a3b8"/><circle cx="6.5" cy="12" r="1.8" fill="#f8fafc"/><circle cx="12" cy="12" r="1.8" fill="#f8fafc"/><circle cx="17.5" cy="12" r="1.8" fill="#f8fafc"/><circle cx="6.5" cy="17.5" r="1.8" fill="#94a3b8"/><circle cx="12" cy="17.5" r="1.8" fill="#f8fafc"/><circle cx="17.5" cy="17.5" r="1.8" fill="#94a3b8"/>`),
		svgLogo("websocket", "WebSocket Secure", "#2dd4bf",
			`<circle cx="12" cy="12" r="9" fill="#042f2e" stroke="#2dd4bf" stroke-width="1.6"/><path fill="none" stroke="#5eead4" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="M7 9.5h9l-2.5-2.5M17 14.5H8l2.5 2.5"/>`),
		svgLogo("s3", "S3 Object Storage", "#ea580c",
			`<path fill="#ea580c" d="M5 6l7-2.5L19 6l-1.5 12.5-5.5 2-5.5-2z"/><ellipse cx="12" cy="6" rx="7" ry="2.2" fill="#fdba74"/><path fill="none" stroke="#7c2d12" stroke-width="1.3" d="M6.2 11.5c2 1.2 9.6 1.2 11.6 0"/>`),
		svgLogo("webrtc", "WebRTC Stack", "#f43f5e",
			`<circle cx="9.2" cy="9.2" r="3.2" fill="none" stroke="#f43f5e" stroke-width="2"/><circle cx="14.8" cy="9.2" r="3.2" fill="none" stroke="#f59e0b" stroke-width="2"/><circle cx="12" cy="14.6" r="3.2" fill="none" stroke="#22c55e" stroke-width="2"/>`),
		svgLogo("text", "Plain Text / ANSI", "#94a3b8",
			`<rect x="4.5" y="3.5" width="15" height="17" rx="2" fill="#1e293b" stroke="#94a3b8" stroke-width="1.6"/><path stroke="#cbd5e1" stroke-width="1.6" stroke-linecap="round" d="M7.5 8h9M7.5 12h9M7.5 16h5.5"/>`),
		svgLogo("json", "JSON / GDL / GSS", "#eab308",
			`<rect x="3" y="4" width="18" height="16" rx="2.5" fill="#1e293b" stroke="#eab308" stroke-width="1.6"/><path fill="none" stroke="#fde047" stroke-width="1.8" stroke-linecap="round" d="M9.5 8c-1.5 0-1.5 1.2-1.5 2.5S7 12 6.5 12c.5 0 1.5.2 1.5 1.5S8 16 9.5 16M14.5 8c1.5 0 1.5 1.2 1.5 2.5s1 1.5 1.5 1.5c-.5 0-1.5.2-1.5 1.5s0 2.5-1.5 2.5"/>`),
		svgLogo("golang", "Go / Markdown", "#00add8",
			`<circle cx="12" cy="12" r="9.5" fill="#00add8"/><text x="12" y="15.3" text-anchor="middle" fill="#ffffff" font-family="ui-sans-serif,Arial,sans-serif" font-size="9.5" font-weight="800">GO</text>`),
		svgLogo("sqlite", "SQLite3", "#38bdf8",
			`<ellipse cx="12" cy="6.5" rx="7" ry="2.8" fill="#0284c7" stroke="#bae6fd" stroke-width="1.4"/><path fill="#0369a1" stroke="#bae6fd" stroke-width="1.4" d="M5 6.5v11c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8v-11"/><path fill="none" stroke="#7dd3fc" stroke-width="1.3" d="M5 12c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8"/>`),
		svgLogo("image", "Raster Images", "#38bdf8",
			`<rect x="3.5" y="4.5" width="17" height="15" rx="2" fill="#0f172a" stroke="#38bdf8" stroke-width="1.6"/><circle cx="8.5" cy="9.2" r="1.7" fill="#facc15"/><path fill="#22c55e" d="M5 17.5l4.5-5 3.2 3.2 2.8-2.8 3.5 4.6z"/>`),
		svgLogo("font", "TTF/OTF & Emoji", "#f472b6",
			`<rect x="3" y="4" width="18" height="16" rx="2.5" fill="#31102f" stroke="#f472b6" stroke-width="1.5"/><text x="12" y="15.5" text-anchor="middle" fill="#fbcfe8" font-family="Georgia,serif" font-size="11" font-weight="700">Aa</text>`),
		svgLogo("html5", "HTML5", "#e34f26",
			`<path fill="#e34f26" d="M4 3h16l-1.5 16.2L12 21l-6.5-1.8z"/><path fill="#fff" d="M12 6.5H7.6l.3 3.4H12v2.2H9.6l.2 2.1L12 15l2.2-.8.3-2.5H12V9.9h4.6l.3-3.4z"/>`),
		svgLogo("svg", "SVG Vector", "#ffb13b",
			`<circle cx="12" cy="12" r="9" fill="#422006" stroke="#ffb13b" stroke-width="1.6"/><path stroke="#fde047" stroke-width="1.8" stroke-linecap="round" d="M12 5.5v13M5.5 12h13M7.4 7.4l9.2 9.2M16.6 7.4l-9.2 9.2"/><circle cx="12" cy="12" r="2.6" fill="#ffb13b"/>`),
		svgLogo("pdf", "PDF Document", "#ef4444",
			`<rect x="4" y="3" width="16" height="18" rx="2" fill="#991b1b" stroke="#f87171" stroke-width="1.5"/><text x="12" y="15" text-anchor="middle" fill="#ffffff" font-family="ui-sans-serif,Arial,sans-serif" font-size="7.2" font-weight="800">PDF</text>`),
		svgLogo("css3", "CSS3 Layout", "#264de4",
			`<path fill="#264de4" d="M4 3h16l-1.5 16.2L12 21l-6.5-1.8z"/><path fill="#fff" d="M7.5 7h9l-.3 2.3H9.7l.2 2.1h6.1l-.5 5.1-3.5 1.1-3.5-1.1-.2-2.4h2.2l.1 1.1 1.4.4 1.4-.4.2-1.8H7.9z"/>`),
		svgLogo("wasm", "WebAssembly + JS", "#654ff0",
			`<path fill="#654ff0" d="M4 4h5.3a2.7 2.7 0 0 0 5.4 0H20v16H4z"/><text x="12" y="16" text-anchor="middle" fill="#ffffff" font-family="ui-sans-serif,Arial,sans-serif" font-size="7.5" font-weight="800">WA</text>`),
		svgLogo("video", "MP4 / WebM Video", "#fb7185",
			`<rect x="3" y="5" width="18" height="14" rx="2.5" fill="#4c0519" stroke="#fb7185" stroke-width="1.6"/><polygon points="10,8.5 16.5,12 10,15.5" fill="#fda4af"/>`),
		svgLogo("opengl", "OpenGL / WebGL", "#06b6d4",
			`<polygon points="12,3 20,7.5 20,16.5 12,21 4,16.5 4,7.5" fill="#0e7490" stroke="#67e8f9" stroke-width="1.6"/><text x="12" y="14.5" text-anchor="middle" fill="#ecfeff" font-family="ui-sans-serif,Arial,sans-serif" font-size="7" font-weight="800">GL</text>`),
		svgLogo("gmeet", "Google Meet", "#34a853",
			`<rect x="3" y="6" width="12.5" height="12" rx="2.5" fill="#00ac47"/><path fill="#00832d" d="M15.5 10l5.5-3.5v11L15.5 14z"/><rect x="5" y="8" width="4" height="4" rx="0.8" fill="#ffba00"/><rect x="5" y="12" width="4" height="4" rx="0.8" fill="#0066da"/><rect x="9" y="8" width="4.5" height="4" rx="0.8" fill="#ea4335"/>`),
		svgLogo("banned", "Excluded Insecure", "#f05261",
			`<circle cx="12" cy="12" r="9" fill="#450a0a" stroke="#f05261" stroke-width="2"/><path stroke="#f05261" stroke-width="2.2" stroke-linecap="round" d="M6.5 6.5l11 11"/>`),
	}
}
