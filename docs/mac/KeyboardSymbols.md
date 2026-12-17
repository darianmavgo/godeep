# The Mac keyboard's symbols in Unicode and in godeep's fonts

Which symbols printed on this Mac's keyboard (MacBook Pro 14", M1 Pro, US layout) have a Unicode code point, so they can be written as UTF-8, and which of godeep's two terminal fonts can draw them. Checked 2026-12-09 on Omarchy, with `GlyphAdvance` from `golang.org/x/image/font/opentype` on:

- **JetBrains Mono**: `JetBrainsMonoNerdFont-Regular.ttf`, built in since 2026-12-17 (`font.Mono`, `kernel/font/jetbrains/`), and stored with Omarchy's styles in godeep.db (`font.MonoFrom`)
- **Go Mono**: the built-in font before that, now behind JetBrains Mono for glyphs it lacks ( `golang.org/x/image/font/gofont/gomono`)

**Summary:**
- Letters, digits and punctuation are ASCII, which UTF-8 contains unchanged.
- Every other symbol on the keyboard has a code point **except the Mission Control icon (F3)**.
- The function-row code points are the closest Unicode matches: Apple's icons are its own artwork, not these characters.
- The Touch ID button has no symbol.

Which keys show which symbol is from memory of Apple's layout (modifier keys print a word and a symbol; esc, delete, return and tab may print only the word). Check against the keycaps.

| Key | Symbol | Code point | JetBrains Mono (built in) | Go Mono (behind it) |
|---|---|---|---|---|
| command | ⌘ | U+2318 | ✓ | — |
| option | ⌥ | U+2325 | ✓ | — |
| control | ⌃ | U+2303 | ✓ | — |
| shift | ⇧ | U+21E7 | ✓ | — |
| caps lock | ⇪ | U+21EA | ✓ | — |
| esc / delete / return / tab | ⎋ ⌫ ↩ ⇥ | U+238B U+232B U+21A9 U+21E5 | ✓ | — |
| arrows | ◀ ▶ ▲ ▼ | U+25C0 U+25B6 U+25B2 U+25BC | ✓ | ▲ ▼ only |
| fn / globe | 🌐 | U+1F310 | — | — |
| F1 / F2 brightness | 🔅 🔆 | U+1F505 U+1F506 | — | — |
| F3 Mission Control | (none) | — | — | — |
| F4 Spotlight | 🔍 | U+1F50D | — | — |
| F5 dictation | 🎤 | U+1F3A4 | — | — |
| F6 Do Not Disturb | ☾ | U+263E | — | — |
| F7 / F8 / F9 media | ⏪ ⏯ ⏩ | U+23EA U+23EF U+23E9 | — | — |
| F10 / F11 / F12 volume | 🔇 🔉 🔊 | U+1F507 U+1F509 U+1F50A | — | — |

## What it means for godeep

- **Any style**: all 13 modifier, editing and arrow symbols draw, so text such as the Super+K cheat sheet can print `⌘⇧Q`.
- **The globe and the function-row icons** are in neither font. Those in the emoji ranges (`font.IsEmoji`) draw as godeep's color badges (`kernel/font/emoji.go`). Proper icons need a sprite each in `emojiSprites`, or a symbol font stored in godeep.db.
