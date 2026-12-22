# Desktop tools

What macOS and Windows 11 both have beside the windows, in godeep. The keys are the Mac's. Everything kept is in `godeep.db` (`docs/os/Settings.md`).

| Tool | Keys | Command | Code (`apps/sh` unless said) |
|---|---|---|---|
| Files: volumes, folders, trash | Cmd+E | `files [PATH]` | `filesgio.go`, `fileops.go` |
| Trash, with put back | Cmd+Delete in Files | `trash` | `trash.go` |
| Search apps and files, sums | Cmd+Space, F4 | `search TEXT` | `search.go` |
| Audio shots: a recording of what the microphone hears, kept like a screenshot | | `audioshot` | `audioshot.go` |
| Screenshots: screen, part or window, menu | Shift+Cmd+3, 4, 5 | `screenshot` | `shot.go`; `kernel/wm/pick.go` |
| Notifications; the list is in the clock's menu | | `notify TITLE [BODY]` | `notify.go`; `kernel/wm/toast.go` |
| Mission Control: every window, live | Ctrl+Up, F3 | | `kernel/wm/overview.go` |
| Drag files and text between windows; Option copies | | | `kernel/wm/dnd.go` |
| Second monitor: extends to any side, or mirrors; resolution, rotation | | `displays` | `deskhouse.go`; `kernel/wm/outputs.go`; `kernel/gpu/rotate.go`; `drivers/apple/dcp/extend.go` |
| Size of everything, text size, brightness | F1, F2: brightness | `displays scale`, `displays text` | `deskprefs.go`, `settingshw.go` |
| Microphone: which one, level, mute, test, record | F5: its settings | `mic` | `miccmd.go`; `drivers/apple/aop/mic.go`; `drivers/usb/xhci/headsetmic.go` |
| Camera: records the camera and the microphone | Space or R: record and stop | `camera`, `camera record [SECONDS [FILE.mp4]]` | `camera.go`; `drivers/apple/isp`, `drivers/apple/ave`; `pkg/aac`, `pkg/mp4` |
| Player: films and music | YouTube's keys, below | `player FILE` | `player.go`, `video.go`, `filmui.go` |
| Battery: health, time left, 80 % charge limit, low power mode | | `battery` | `energy.go`; `drivers/apple/smc/battery.go`; `drivers/apple/cpufreq` |
| Screen off when idle or the lid closes; keeping it on | | `battery screen`, `battery lid`, `battery sleep`, `caffeinate` | `energy.go` |
| Settings: every choice in one window | Cmd+, | `prefs [PANE]` | `settingsgio.go`, `settingsappearance.go`, `settingsnet.go`, `settingsinput.go`, `settingshw.go` |
| Appearance: dark/light themes, accent color, wallpaper & fit, window chrome, bar & density | | `appearance` | `appearance.go`, `settingsappearance.go`; `kernel/wm/styles/godeep-light.gss` |
| Wi-Fi and Bluetooth menus in the bar: pick a network or device, on and off | | `wifi`, `bt`, `netset` | `radios.go` |
| Keyboard: layouts with accents, repeat, what Caps Lock is | Ctrl+Space: next layout, when there are several | `kbd` | `inputprefs.go`; `kernel/input/layout.go`, `tuning.go` |
| Trackpad and mouse: speeds, scroll direction, tap to click | | `mouse` | `inputprefs.go`; `kernel/wm` `SetPointer`; `drivers/apple/spihid/trackpad.go` |
| Time zone, first day of the week, the bar's clock | | `timezone`, `date format` | `clock.go` |
| Night color | | `night` | `deskprefs.go`; `pkg/compositor/filter.go` |
| Zoom | Opt+Cmd+=, Opt+Cmd+- | `zoom` | `deskprefs.go`; `pkg/compositor/filter.go` |
| Narrator; Ctrl silences it | Cmd+F5 | `narrator`, `speak TEXT` | `narrator.go`; `pkg/speech` |

**Seen on the Mac** (TestDesktop, 2026-12-16 23:40 to 2026-12-17 09:31): the terminal, notifications, search, Files with dragging and trash, the overview, screenshots and both desktop modes, with their pictures looked at. Night color, zoom and the narrator run without an error, but a person has to look and listen. Not tested: the second monitor as a desktop of its own, and dropping on another window.

The microphones' level: 100 % is Linux's default on this Mac, a boost of 35 dB after a 120 Hz high-pass; 400 % is 12 dB more.

In Files: Return renames, Cmd+O or Cmd+Down opens, Cmd+Up goes up, Cmd+[ back, Space looks inside, Shift+Cmd+N makes a folder, Cmd+C and Cmd+V copy files.

Shift+Cmd+3 to 5 used to move a window to workspaces 3 to 5. Ctrl+Cmd+1 to 0 does that now for all ten. The system panel is Cmd alone, or Cmd+`.

One goroutine, the housekeeper (`deskhouse.go`), applies the choices in `desktop.prefs`, shows notices and follows the clock, the battery and the monitor. Commands only write to the database, so a change made over ssh works too.

The HDMI port mirrors the panel until the desktop takes it. `Present` on the extended monitor only copies the damage; the port's own goroutine swaps it in, so a slow monitor never holds up the panel.

## Films

Where there was a choice, it is YouTube's.

- **The file**: MP4 with the index in front and no edit lists, H.264 High with a key picture every half second, BT.709, AAC-LC at 48 kHz, mono, 128 kbit/s. They go to `/Volumes/GODEEPDATA/Movies`. The encoder has constant quality only, so the bit rate follows the picture (YouTube asks for 8 Mbit/s at 1080p30).
- **Noise**: `pkg/denoise` averages what doesn't move over up to 16 pictures before the encoder sees it, with the film's own noise as the measure of movement. The preview shows the camera as it is.
- **Bit rate**: the recorder encodes `Thrifty` (Start word 0xffa4 = 0x100): about 7 Mbit/s for 1080p30 at QP 28, measured on 2 s of camera film. Without it the encoder spends about 30 Mbit/s on motion vectors whatever the QP. See `drivers/apple/ave` in `docs/mac/NativeMac.md`.
- **Recording**: 3, 2, 1, then it records. The preview is a mirror, the film isn't. A recording is at most 10 minutes: it is in memory until it is written. Without a working microphone it is kept without sound, and says so.
- **Sound and picture**: pictures carry the sensor's time, evened out; the sound's blocks tell the time by the one that came the least late. An AAC decoder is one frame behind, so the sound starts one frame in, and a film begins with 21 ms of silence.
- **The camera is off when nobody uses it**: a second after the last picture its firmware is suspended and its power cut; the next user boots it again.
- **Player**: the controls come with the pointer and go after 3 seconds. A click plays or pauses, a double click is full screen, the bar can be dragged. At its end a film stays, to be played again. Keys: Space or K play, J and L 10 s, Left and Right 5 s, Up and Down volume, M mute, F full screen, 0 to 9 tenths, Home, End, Shift+N and Shift+P next and previous, Esc leaves full screen or closes, Q closes.

`TestRecord` (`selftest_record.go`) does all of it on the Mac with a tone from the speakers, and keeps numbers only, no picture.

State on the Mac:

- **Works:** playing H.264 at 1080p60 in a window, paced by the sound (TestVideo, 2026-12-16 16:17 and again 2026-12-17 09:31: 239 of 240 pictures shown). The camera's stream, and booting it again after it was off (2026-12-17 09:31).
- **Fails:** TestRecord. It filmed and wrote 5.0 s (150 pictures), then its tone went to the HDMI port, the first device that can play, which had no monitor. Its checks of the sound, playback and seeking didn't run.
- **Recorded by hand** (2026-12-17 09:34, during the self-test): a 5 s film that ffmpeg decodes on the host without an error, H.264 High and AAC, and that played to its end on the Mac. Its sound was nearly silent (average -70 dB): the microphones weren't boosted. They are now, by 35 dB as under Linux (`MicBoost` in `drivers/apple/aop/mic.go`): not tested on the Mac yet, needs a native boot.
- **Too big:** that film was 80.6 MB, 128 Mbit/s where about 8 were expected, and took 18.7 s to make. Cause not known.
- **Not seen:** the player's controls.

## Keyboard and pointer

The keyboard decoder (`kernel/input`) turns keys into text in the chosen layout and puts that text in the event, so terminals and Gio apps type the same. A held key sends `KeyRepeat` events. Drivers take an `input.Tuning` (layouts, repeat, Caps Lock, tap to click) from the housekeeper, which hands it out again every second so a keyboard plugged in later has it too. Command shortcuts stay where they are on a US keyboard.

Scrolling is standard: the wheel, or two fingers, away from you moves the page up, as on Windows and Linux. Settings > Trackpad & Mouse > Scroll direction (or `mouse direction natural`) makes the page follow the fingers as on a Mac, which was the default from 2026-12-17 to 2026-12-22.

## Sleep

godeep's sleep is light: the picture is black, the backlight at its least (2 nits), the keyboard light off and the processors in low power mode. Programs, the network and ssh go on. A key, the trackpad or opening the lid brings it all back, without a password: godeep has no lock screen, on purpose. The screen dims 20 s before it goes off. The panel isn't powered down and memory doesn't go to self-refresh, so a closed MacBook still uses battery.

Idle times only count where godeep drives a backlight, so a virtual machine's window never goes black by itself. `battery sleep` works everywhere. With a second monitor showing the desktop, closing the lid does nothing.

The charge limit is kept by the SMC, as under Asahi; godeep writes it only once the person has chosen one.

Known problem: 1.5 s after Settings opens, every pane but Wi-Fi and Bluetooth still shows empty values (volume 0 %, no microphone, 1 January 0001). Seen in the pictures of the 2026-12-17 09:31 boot; TestSettings doesn't check the values. At the largest scale the bar's clock runs off the right edge.

Tested on the Mac on 2026-12-17 (TestSettings): dimming, sleep and waking, the charge limit being set, the power modes, the built-in microphones' level and mute. Not tested: waking by a real key, the lid, charging stopping at 80 %, a headset's microphone, and the monitor's side, rotation and resolution (no monitor was plugged in).

## Networks

The Wi-Fi menu lists what's in range. A click joins a saved or an open network; a locked one opens Settings at its password. A network is saved once it was joined. Afterwards the keeper (`radios.go`) joins the strongest saved network whenever there is none, unless the person left it (`WiFiSnap.Left`), every 30 s and then more rarely, up to 5 min. Wi-Fi or Bluetooth turned off stays off across boots (`desktop.prefs`, key `radios`).

Each Wi-Fi network has its own address and DNS servers in `net.setup` (`netset`, the Network pane). The network stack (`net/netstack/setup.go`) keeps a fixed address over any lease, and the DHCP follower (`kernel/net.go`) asks again at once when another network is joined.

In the Bluetooth menu a click connects or disconnects. A device the person disconnected isn't connected again by itself until they connect it.

Tested on the Mac on 2026-12-17 (TestWiFi, TestBluetooth): the scans, both radios off and on, joining (also over another network and after a wrong password), DHCP, a fixed address, other name servers. Not tested: clicking the menus, renaming a Bluetooth device.

Tests: `go test ./apps/sh` (Files, Search and Screenshots through Gio's event router; `DESKAPPS_PNG=DIR` writes their pictures), and `selftest TestDesktop` on a real display.
