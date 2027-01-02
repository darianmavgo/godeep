# Security audit log

What a security audit has to look at. Work on Gomium's parity with Chromium 162
doesn't stop for it: whoever does one of these things adds a row, and the audit
comes after perfect parity.

A row is due for

- **unsafe**: a file that imports Go's `unsafe` package
- **old package**: a security package that is outdated, unmaintained or has a known vulnerability
- **old cipher**: an old protocol, cipher or hash
- **copied weakness**: something that is weak because Chromium 162 does it that way

State is **open**, **checked** (looked at, and fine as it is) or **fixed**; say
the date and the commit with the last two. Rows aren't deleted. The commit is
the one that brought the thing in, the first of them for a group.

This file is public. A hole that can be attacked today doesn't go here: tell
Darian. No secrets, and nothing about anybody's machines or accounts.

`go run ./cmd/godeep nofakes` (in `make test` and the pre-commit hook) warns of
each Go file that imports `unsafe` and isn't in a "Where" column below. There
`dir/` stands for the files in a directory and `dir/...` for those below it too.
It doesn't look into the Go fork, or into packages of others.

## The browser and what it uses

| Date | Where | Commit | Kind | Why it's needed | What could go wrong | State |
|---|---|---|---|---|---|---|
| 2026-12-24 | `kernel/dma/atomic.go` (`word`, `word64`), `kernel/dma/ram.go` | 75d62aa4 | unsafe | single 32 and 64 bit accesses to memory shared with a device; the browser gets it only through the file systems under godeep.db | an offset past the end or not aligned | open |
| 2026-12-24 | `board/computer/computer_windows.go` | with this row | unsafe | asks Windows how much memory there is (GlobalMemoryStatusEx), as Chromium does | a wrong size of the struct; nothing from a page gets there | open |
| 2026-12-24 | `board/osvault/osvault_windows.go` | with this row | unsafe | has Windows encrypt the key of the saved passwords for the person who is signed in (DPAPI), and copies the answer out of Windows' memory | a wrong length; nothing from a page gets there | open |
| 2026-12-24 | `board/osvault/osvault_other.go`, `pkg/settings/weblogins.go` | with this row | copied weakness | on Windows any program of the same person can have DPAPI open the key, as with Chromium without Chrome's own service. On GoDeep nothing binds a key to the machine: the Secure Enclave of the M1 has no driver, so the key lies in godeep.db beside the passwords. The same goes for godeep on macOS and Linux, where the Keychain and the Secret Service aren't asked yet | who can read godeep.db (or a copy of it) on GoDeep can read the passwords. Copies made before this row have the old key, on Windows too | open |
| 2026-12-24 | `apps/gomium/gomiumgio/passwordspage.go`, `pkg/web/content/logins.go` | with this row | copied weakness | a filled-in password is kept from the page's scripts until the person clicks or types in that very document, as in Chromium; then the page has it, as every page that it is typed into. chrome://password-manager shows and copies a password without asking the system who sits there, as Chromium does on Linux but not on Windows and a Mac | whoever sits at the open browser can look at the saved passwords; a page that somebody has put a script into gets the password after a click | open |
| 2026-12-24 | `apps/gomium/gomiumgio/autosignin.go`, `pkg/web/content/credentials.go` | with this row | copied weakness | a page that asks with navigator.credentials gets the password of its own origin without a click, as in Chromium: only over https or from this computer, only the top page and frames of its origin, only once the person has said OK to it, and not after they signed out or deleted cookies. The setting "Sign in automatically" turns it off | a script that somebody has put into such a page has the password at once | open |
| 2026-12-24 | `apps/gomium/gomiumgio/passwordsform.go` | with this row | copied weakness | an export is a plain text file in Downloads, as in Chromium. On macOS and Linux only its owner may read it; on Windows it has the rights of the folder, and GoDeep's volumes have none. It isn't asked who sits there. A program that drives the browser can't export or import | who can read the file has all passwords | open |
| 2026-12-27 | `board/clock/clock_windows.go` | with this row | unsafe | passes Windows the address of a 64 bit number for its performance counter, for the times in the developer tools; time.Now goes in steps of up to 2 ms | little: the number is on this function's own stack, and nothing else is written | open |
| 2026-12-27 | `board/keyboard/keyboard_windows.go` | with this row | unsafe | asks Windows whether a key types a character with AltGr on the keyboard in use (ToUnicodeEx), so that Ctrl+Alt is a shortcut otherwise | a wrong length of the two arrays on the stack; nothing from a page gets there | open |
| 2026-12-28 | `board/inherited/inherited_windows.go` | with this row | unsafe | reads the handles that the program which started this one passed it in STARTUPINFO, for --remote-debugging-pipe | a wrong offset in that block: its length and count are checked first; it comes from the program that started this one, never from a page | open |
| 2026-12-28 | `pkg/web/devtools/attach/attach.go`, `cmd/gomium/attach.go` | with this row | copied weakness | with --remote-debugging-port any program on this computer has the browser in its hands, cookies and all, as in Chromium: no password. Only with the switch, only on 127.0.0.1, never for the normal profile, and pages are kept out by the checks of Host and Origin | another person on the same computer can connect to it too; --remote-allow-origins=* lets every page in | open |
| 2026-12-24 | `board/speakers/speakers_windows.go` | with this row | unsafe | plays sound on Windows: calls methods of COM objects (WASAPI) by their place in the interface, and writes samples into Windows' buffer | a wrong place or number of arguments, or writing past the buffer; its length is the samples asked for times the device's own frame size. A page decides only the samples, which are limited to -1..1 | open |
| 2026-12-24 | `third_party/gioui/internal/byteslice/byteslice.go`, `third_party/gioui/internal/scene/scene.go` | 1c29eab7 | unsafe | Gio (the window's drawing) sees its numbers as bytes without copying | reading past a slice if a length is wrong | open |
| 2026-12-24 | `third_party/gioui/app/...`, `third_party/gioui/gpu/...`, `third_party/gioui/internal/...` | 1c29eab7 | unsafe | Gio's calls to the window system and the graphics driver of each OS | sizes and lifetimes of what C code holds on to; the pictures come from pages, the calls don't | open |
| 2026-12-24 | `third_party/wazero/...` | 13d581a5 | unsafe | wazero compiles the WebAssembly of pages, and hot loops of scripts, to machine code. A patched copy since 2026-12-24 (its README.godeep.md) | a mistake in its compiler, or in the instruction added for ending endless programs, reaches memory outside of a module | open |
| 2026-12-24 | wazero v1.12.0 (compiler, memory, file calls), used by `pkg/web/js` and `pkg/web/v8/native` | 13d581a5 | unsafe | runs WebAssembly, and the hot parts of scripts, as machine code that it makes itself | **look here first**: the code comes from pages. A fault in the compiler lets a page out of its memory, and godeep has one address space | open |
| 2026-12-24 | go-sqlite3 (ncruces) v0.38.2 and its wasm package | 588557e3 | unsafe | SQLite for godeep.db | page data (cookies, storage, history) goes through it | open |
| 2026-12-24 | modernc.org sqlite v1.64.0, libc v1.83.0, memory v1.13.1 | a8653c32 | unsafe | SQLite translated from C, with C's memory rules; the browser links it through `pkg/sqlvfs` | C's kind of memory faults, which Go doesn't catch | open |
| 2026-12-24 | gav1d v0.4.1 (`av1`) | 57fb6820 | unsafe | AV1 films and AVIF pictures at a usable speed | decodes files from pages: a bad file could read or write past a buffer. Second to look at | open |
| 2026-12-24 | klauspost/compress v1.20.2 (`internal/le`) | ad499416 | unsafe | fast reads of numbers when unpacking zstd | unpacks what servers send | open |
| 2026-12-24 | quic-go v0.61.0 (sockets, `handshake`, `jsontext`) | 10346db6 | unsafe | HTTP/3: socket options of the OS | handles packets from the network | open |
| 2026-12-24 | pion rtcp v1.2.21, srtp v3.1.3 | 4a44b05c | unsafe | WebRTC packets | handles packets from other people | open |
| 2026-12-24 | golang.org/x crypto (`alias`), net (`socket`, `ipv4`, `ipv6`), sys v0.50.0 (`cpu`, `unix`, `windows`) | 13d581a5 | unsafe | calls to the OS, and the check that buffers don't overlap | maintained by the Go project; keep up to date | open |
| 2026-12-24 | bigfft, go-isatty | a8653c32 | unsafe | big numbers, and "is this a terminal"; both come with other packages | bigfft is from 2023 and has no releases | open |
| 2026-12-24 | Go 1.27.4 and golang.org/x/net v0.63.0: [GO-2026-7051](https://pkg.go.dev/vuln/GO-2026-7051), [GO-2026-7049](https://pkg.go.dev/vuln/GO-2026-7049), [GO-2026-7038](https://pkg.go.dev/vuln/GO-2026-7038), [GO-2026-7052](https://pkg.go.dev/vuln/GO-2026-7052) | 13d581a5 | old package | the versions in go.mod | govulncheck finds the browser's code calling these: a host name or JSON that takes much CPU or memory, and connections through an HTTPS proxy put under the wrong name. Go 1.27.5 and x/net v0.64.0 fix them. (7052 is about servers that forward; the browser isn't one) | open |
| 2026-12-24 | golang.org/x/crypto v0.59.0 and its `x509roots/fallback`, quic-go v0.61.0 | 13d581a5 | old package | the versions in go.mod | no known vulnerability, but v0.62.0 and v0.67.0 are out, and the list of trusted roots is a month old | open |
| 2026-12-24 | `pkg/web/fetch/fetch.go`, `pkg/web/ws/ws.go` (TLS settings) | 4a44b05c | old cipher | Go's defaults: TLS 1.2 still allowed, in it also AES-CBC with SHA-1 | only if a server has nothing better; nothing below TLS 1.2, no RC4, no 3DES, no RSA key exchange | open |
| 2026-12-24 | pion webrtc v4.2.30, dtls v3.1.16 | 4a44b05c | old cipher | WebRTC's standard has every browser offer SRTP with HMAC-SHA1, and pion offers AES-CBC with SHA-1 | used if the other side has nothing better | open |
| 2026-12-24 | `pkg/web/ws/ws.go` (`ComputeAcceptKey`) | 4a44b05c | old cipher | SHA-1 is what the WebSocket standard asks for | none known: it isn't there to keep anything secret | open |
| 2026-12-24 | `pkg/web/js/crypto.go` (digest, HMAC, RSA with SHA-1) | 4a44b05c | old cipher | scripts may ask for SHA-1 (WebCrypto standard) | the page's choice; the browser itself doesn't rely on it | open |
| 2026-12-24 | `pkg/web/cookies/cookies.go`, `cookies.lax_post_seconds` in `pkg/web/mode/modes.txt` | cb62271a | copied weakness | Chromium sends a cookie that names no SameSite with another site's POST for its first 120 seconds | another site can post in the user's name in those two minutes | open |
| 2026-12-24 | `pkg/web/tls/...` | with this row | copied weakness | a copy of Go 1.27.5's `crypto/tls` that can start a connection as Chromium 162 does (`pkg/web/tls/README.md` says what is changed). Only Gomium uses it | **it doesn't get Go's fixes by itself**: every release of Go has to be looked through for changes of `crypto/tls` and brought over. A mistake in the changed parts (compressed certificates, application settings, a second hello) would hit every https page. Certificates, names and versions are checked by Go's code, and tested | open |
| 2026-12-24 | `third_party/quic-go/...` | with this row | copied weakness | a copy of quic-go v0.61.0 (`third_party/quic-go/README.godeep.md` says what is changed): Gomium brings its own TLS hello and header order to it. GoOutside uses the copy as well, with `crypto/tls` as before | **it doesn't get quic-go's fixes by itself**: a new version has to be brought over by hand. It carries every HTTP/3 page and GoOutside. Its own tests pass with the changes | open |
| 2026-12-24 | `pkg/web/fetch/http3race.go` (early data) | with this row | copied weakness | HTTP/3 sends GET, HEAD, OPTIONS and TRACE with the handshake at a server that was asked before (0-RTT), cookies included, as Chromium 162 | who listens can send such a request to the server again, and its secrecy depends on the session's key alone (RFC 9001, 9.2). No request that changes something goes that way, and answer 425 has it sent again. Row `http3.early_data` turns it off | open |
| 2026-12-24 | `third_party/quic-go/http3/table` | with this row | own code | QPACK with its table for HTTP/3, written here after RFC 9204, as no Go package has it | reads headers and table entries of any server. The table is at most 65536 bytes, 100 streams may wait, and headers keep their limit; wrong numbers end the connection. Fuzzed and tested against Chromium's decoder | open |
| 2026-12-24 | `third_party/quic-go/sys_conn_oob.go`, `third_party/quic-go/sys_conn_helper_linux.go` | with this row | unsafe | as in quic-go: reads the control messages that the system gives with a UDP packet, not on Windows | the same code ran before as a module; the sizes come from the system. Not used by Gomium, whose sockets have one peer | open |
| 2026-12-24 | `pkg/web/tls/hello.go`, `tls.ciphers` in `pkg/web/mode/modes.txt` | with this row | old cipher | Chromium 162 offers the four RSA suites without forward secrecy (009c, 009d, 002f, 0035) and two ECDHE ones with CBC and SHA-1 (c013, c014) | old servers can choose them; the CBC ones are open to timing attacks in theory (Go has countermeasures only for SHA-1, which these are) | open |
| 2026-12-24 | `pkg/web/wire/intermediates.pem` | with this row | copied weakness | the 15 intermediate certificates of Chromium 162's root store, which a server may leave out when it is told of them | they get old: a server that relies on one that has ended isn't reached. They are never trusted without a root | open |
| 2026-12-24 | `pkg/web/js/prelude/26_sanitizer.js`, `pkg/web/js/prelude/47_sethtml.js`, `pkg/web/content/sethtml.go` | with this row | own code | setHTML, streamHTML and the other methods that put markup in a page without its scripts and handlers, written here after the HTML standard and Chromium 162 | sites give them text of strangers: something that the parser and the cleaning see differently would let a script through. `TestSafeHTMLIsCleaned` tries every method | open |
| 2026-12-25 | `pkg/web/js/prelude/15_trusted.js`, `pkg/web/js/prelude/20_dom.js`, `pkg/web/v8/v8.go` (`CodeFilter`), `pkg/web/content/csp.go` | with this row | own code | Trusted Types, written here after the standard and Chromium 162: with `require-trusted-types-for 'script'` a page takes only trusted objects where a text becomes markup or a script | sites rely on it against injected scripts: a place that doesn't ask lets one in. An attribute with an odd key (another namespace, or capitals; `newKey`) is not asked about, as in Chromium, and so nothing may act by its bare name: `TestOddAttributesDoNothing`. `TestTrustedTypes` tries every place; each new method that takes markup, code or a script's address must ask `T` too. | open |
| 2026-12-25 | `pkg/web/content/address.go`, `pkg/web/v8/bridge.go` (`Asks`) | with this row | own code | a `javascript:` address that one frame gives another is checked by the rules of both, and by the giving page's Trusted Types, as in Chromium 162 | `Asks` finds the page whose script runs on the way into another page; a new way between pages has to go through `far.over`, or the address counts as the frame's own. `TestAddressForFrame` | open |

## The rest of godeep

Only so that the check knows these; the audit of the browser doesn't need them.

| Date | Where | Commit | Kind | Why it's needed | What could go wrong | State |
|---|---|---|---|---|---|---|
| 2026-12-24 | `apps/sh/hostkeys.go` (`matchHost`) | with this row | old cipher | OpenSSH writes host names in known_hosts as HMAC-SHA1 | nothing: it only hides names | open |
| 2026-12-24 | `arch/arm64/...`, `board/applem1/`, `board/goboot/`, `board/virt/` | dd2ff543 | unsafe | the kernel's own: page tables, device registers, starting cores | anything; it is the lowest layer | open |
| 2026-12-24 | `board/hosted/`, `cmd/godeep-ios/`, `kernel/mmio/devmem_linux.go`, `kernel/mmio/window_godeep.go` | dd2ff543 | unsafe | calls to the host's OS, and device registers | wrong sizes or addresses | open |
| 2026-12-24 | `tools/godeep-overlay/` | 7c6c1001 | unsafe | godeep's part of modernc's libc and memory, under SQLite | as for modernc above | open |
| 2026-12-24 | `pkg/hostipc/hostipc.pb.go` | ce457331 | unsafe | generated by protoc | none known | open |
| 2026-12-24 | `tools/capability3d/`, `tools/v8conf/` | b2fd5e65 | unsafe | tools for development, not in the browser | wrong sizes in calls to Windows | open |
| 2026-12-24 | `tools/webref/version_windows.go` | 4bde08d3 | unsafe | asks Windows for the version of chrome.exe, for tools that compare with it; not in the browser | a wrong size in a call to Windows | open |
| 2026-12-24 | `cmd/gomium/choose_windows.go`, `cmd/gomium/choose_windows_test.go` | 3ffcfebf | unsafe | opens Windows' dialog to choose the files of a form; the answer is a buffer of 65536 letters | a wrong size or field in OPENFILENAMEW; the ends of names in the filter come from the page (`askFor` takes out separators) | open |
| 2026-12-27 | `cmd/gomium/folder_windows.go`, `cmd/gomium/choose_windows_test.go` | - | unsafe | opens Windows' dialog to choose a folder for the developer tools (IFileOpenDialog, called through its table of methods) | a wrong place in that table or a wrong number of arguments; the path is read up to its end mark | open |
| 2027-01-01 | `cmd/gomium/window_windows.go` | with this row | unsafe | loads Gomium's own embedded `assets/logo/gomium.ico` frames into Win32 `HICON` via `CreateIconFromResourceEx` and sets `WM_SETICON` on Gomium's window | wrong slice length passed to Win32; bytes come strictly from the compiled-in `assets/logo/gomium.ico` asset | open |
| 2026-12-31 | `pkg/winshell/` | with this row | unsafe | Windows 11 shell upgrades: Win32/DWM window & monitor enumeration, non-blocking WH_KEYBOARD_LL hook, Toolhelp32/EcoQoS/wevtapi diagnostics, NTFS MFT IoPriorityHint, COM Core Audio volume, gamma-ramp Night Light, clipboard | wrong struct size, COM vtable slot, or buffer length on host Win32 syscalls; no untrusted web input reaches these calls | open |
| 2026-12-24 | `goos-godeep-goarch-arm64/...` | dd2ff543 | unsafe | the fork of Go: its runtime and standard library use it throughout, godeep's own files are `src/runtime/*_godeep*` | as for the kernel | open |

## Planned, for Darian to decide

**GoOutside's clients check the server.** The server has the same key at
every start (from godeep.db). When every machine runs a build that does, clients
can remember a server's key on first use, in godeep.db, and refuse another one,
with a command to forget it, as the shell's `ssh` does. A machine that starts an
older build shows a new key each time, so over USB-C the client would go on with a
warning; over Wi-Fi and Tailscale it would refuse.
