module godeep

go 1.27.3

require (
	github.com/google/pprof v0.0.0-20261118010117-084b33a85f63
	github.com/micro-editor/micro/v2 v2.0.0-00010101000000-000000000000
	github.com/ncruces/go-sqlite3 v0.38.2
	github.com/pkg/sftp v1.13.13
	github.com/quic-go/quic-go v0.66.0
	golang.org/x/crypto v0.59.0
	golang.org/x/crypto/x509roots/fallback v0.0.0-20261123192653-4dc4fb521066
	golang.org/x/image v0.48.0
	golang.org/x/net v0.63.0
	gvisor.dev/gvisor v0.0.0-20261126070802-b1c44a434dad
	mvdan.cc/sh/v3 v3.14.1
)

require (
	gioui.org v0.10.3 // indirect
	gioui.org/shader v1.0.9 // indirect
	github.com/blang/semver v3.5.1+incompatible // indirect
	github.com/creack/pty v1.1.24 // indirect
	github.com/dustin/go-humanize v1.0.0 // indirect
	github.com/gdamore/encoding v1.0.0 // indirect
	github.com/go-errors/errors v1.0.1 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/google/btree v1.1.2 // indirect
	github.com/kballard/go-shellquote v0.0.0-20180428030007-95032a82bc51 // indirect
	github.com/kr/fs v0.1.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.0.3 // indirect
	github.com/mattn/go-runewidth v0.0.16 // indirect
	github.com/micro-editor/json5 v1.0.1-micro // indirect
	github.com/micro-editor/tcell/v2 v2.0.13 // indirect
	github.com/micro-editor/terminal v0.0.0-20250324214352-e587e959c6b5 // indirect
	github.com/mitchellh/go-homedir v1.1.0 // indirect
	github.com/ncruces/go-sqlite3-wasm/v6 v6.7.35401 // indirect
	github.com/ncruces/julianday v1.0.0 // indirect
	github.com/rivo/uniseg v0.2.0 // indirect
	github.com/sergi/go-diff v1.1.0 // indirect
	github.com/yuin/gopher-lua v1.1.1 // indirect
	github.com/zyedidia/clipper v0.1.1 // indirect
	github.com/zyedidia/glob v0.0.0-20170209203856-dd4023a66dc3 // indirect
	github.com/zyedidia/poller v1.0.1 // indirect
	golang.org/x/exp v0.0.0-20250711185948-6ae5c78190dc // indirect
	golang.org/x/exp/shiny v0.0.0-20250408133849-7e4ce0ab07d0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/term v0.48.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/time v0.15.0 // indirect
	gopkg.in/yaml.v2 v2.2.8 // indirect
	layeh.com/gopher-luar v1.0.11 // indirect
)

replace (
	github.com/kballard/go-shellquote => github.com/micro-editor/go-shellquote v0.0.0-20250101105543-feb6c39314f5
	github.com/micro-editor/micro/v2 => ./third_party/micro
	github.com/micro-editor/tcell/v2 => ./third_party/tcell
	layeh.com/gopher-luar v1.0.11 => github.com/layeh/gopher-luar v1.0.11
)
