# Gomium

Gomium is godeep's pure-Go web browser. This document outlines its architecture, dependency landscape (`CGO_ENABLED=0`, `GOOS=godeep GOARCH=arm64`), and engine design: a plugin-free browser and universal document viewer.

The target environment has **no `cgo`**, **no `os/exec`**, and **no dynamic plugins**. Every decoder, layout engine, database, and script runtime must compile as pure Go and render directly into `godeep`'s `pkg/ca` layer tree and `kernel/gpu` surfaces, while respecting `context.Context` cancellation and capability-based I/O (`cap.Net`, `vfs.NS`).

---

## 1. Pure-Go Dependencies & Imports

Below is a curated dependency manifest for a pure-Go browser/viewer app. Packages marked **(in `go.mod`)** are already present in `godeep`.

```go
package gomium

import (
	// --- HTML, CSS, DOM, Text Shaping & Vector Graphics ---
	"golang.org/x/net/html"                     // HTML5 tokenizer & tree builder (in go.mod)
	"github.com/andybalholm/cascadia"           // CSS selector matching on x/net/html nodes
	"github.com/tdewolff/parse/v2/css"          // CSS3 lexer & parser
	"github.com/tdewolff/canvas"                // 2D vector paths, text, SVG/PDF drawing
	"github.com/go-text/typesetting/shaping"    // Pure-Go HarfBuzz-class text shaping & BiDi
	"github.com/srwiley/oksvg"                  // Pure-Go SVG 1.1 / Tiny renderer
	"github.com/srwiley/rasterx"                // Pure-Go anti-aliased vector rasterizer

	// --- Core Image Decoders (stdlib + x/image + pure-Go) ---
	_ "image/gif"                               // GIF (stdlib)
	_ "image/jpeg"                              // JPEG (stdlib)
	_ "image/png"                               // PNG (stdlib)
	_ "golang.org/x/image/bmp"                  // BMP (in go.mod)
	_ "golang.org/x/image/tiff"                 // TIFF (in go.mod)
	_ "golang.org/x/image/vp8"                  // VP8 still-frame (in go.mod)
	_ "golang.org/x/image/vp8l"                 // VP8L lossless (in go.mod)
	_ "golang.org/x/image/webp"                 // WebP (in go.mod)
	_ "github.com/gen2brain/avif"               // AVIF (pure-Go via wazero WASM; no cgo)
	_ "github.com/gen2brain/jpegxl"             // JPEG XL (pure-Go via wazero WASM; no cgo)
	_ "github.com/gen2brain/heic"               // HEIC/HEIF (pure-Go via wazero WASM; no cgo)
	_ "github.com/kettek/apng"                  // APNG animated PNG
	_ "github.com/sergeymakinen/go-ico"         // ICO / CUR
	_ "github.com/jackmordaunt/icns/v3"         // macOS ICNS
	_ "github.com/ftrvxmtrx/tga"                // TGA (Targa)
	_ "github.com/spakin/netpbm"                // PBM / PGM / PPM / PAM (Netpbm)
	_ "github.com/oov/psd"                      // Adobe PSD / PSB
	_ "github.com/jbuchbinder/gopnm"            // PNM family
	_ "github.com/mdouchement/hdr/codec/rgbe"   // Radiance HDR (.hdr / .pic)
	_ "github.com/suyashkumar/dicom"            // DICOM medical imaging (.dcm)
	_ "github.com/astrogo/fitsio"               // FITS astronomical images (.fits)
	_ "github.com/pierrec/lz4/v4"               // Compression helper for raw/container formats

	// --- Video & Audio Containers / Codecs (Pure Go) ---
	"github.com/abema/go-mp4"                   // ISO BMFF / MP4 / MOV / M4V demuxer
	"github.com/at-wat/ebml-go"                 // WebM / Matroska (MKV) EBML demuxer
	"github.com/asticode/go-astits"             // MPEG-TS demuxer
	"github.com/pion/rtp"                       // RTP / WebRTC media framing
	"github.com/hajimehoshi/go-mp3"             // Pure-Go MP3 audio decoder
	"github.com/jfreymuth/oggvorbis"            // Pure-Go Ogg Vorbis audio decoder
	"github.com/mewkiz/flac"                    // Pure-Go FLAC audio decoder
	"github.com/pion/opus"                      // Pure-Go Opus audio decoder
	"github.com/go-audio/wav"                   // Pure-Go WAV / RIFF PCM

	// --- PDF (Pure Go) ---
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"       // Pure-Go PDF parser, validator & object model
	// For full PDF page rasterization without cgo, pair pdfcpu's content stream
	// with tdewolff/canvas + go-text/typesetting, or run PDFium compiled to WASM
	// inside pure-Go github.com/tetratelabs/wazero.

	// --- SQLite3 (Pure Go, Zero cgo) ---
	_ "modernc.org/sqlite"                      // C-to-Go transpiled SQLite3 (ccgo, database/sql)
	// Alternative: "github.com/ncruces/go-sqlite3" (SQLite3, pure Go: wasm2go, no wazero; godeep uses it in pkg/sqlvfs)

	// --- Scripting Engines (Pure Go) ---
	"github.com/dop251/goja"                    // Pure-Go ECMAScript 5.1+ / partial ES6+ VM
	"mvdan.cc/sh/v3/interp"                     // Pure-Go POSIX/Bash shell (in go.mod)
	"go.starlark.net/starlark"                  // Pure-Go Python-dialect interpreter
	"github.com/tetratelabs/wazero"             // Pure-Go WebAssembly 1.0/2.0 runtime (zero cgo)
)
```

> **Note on `GOOS=godeep` portability**: Pure-Go libraries that only use standard Go packages (`io`, `bytes`, `math`, `image`, `encoding/binary`) compile directly for `GOOS=godeep`. Packages like `modernc.org/sqlite` (which uses `modernc.org/libc` OS shims) or `wazero` (interpreter mode, since JIT requires executable mmap) need a thin `godeep` VFS/memory shim backed by `vfs.NS` and `dma`/`kernel` allocators instead of POSIX syscalls.

---

## 2. Top 50 Image Formats Without Plugins

To cover the top 50 image formats in pure Go without native plugins, group them into **three tiers**:
1. **Native Pure Go** (stdlib, `golang.org/x/image`, or idiomatic Go decoders).
2. **Pure-Go via `wazero` (WASM) / `ccgo` (C-to-Go)**: Complex C codecs (AV1/AVIF, HEVC/HEIF, JPEG XL, OpenEXR, Camera RAW) compiled to WebAssembly or transpiled to Go so they run with `CGO_ENABLED=0` and full memory safety.
3. **Thin Container Wrappers**: Formats that wrap JPEG, PNG, TIFF, or WebP inside a simple header (e.g., ICO, ICNS, DNG, EXIF thumbnails, CBZ).

| # | Format | Extensions | Pure-Go Strategy / Package |
|---|---|---|---|
| 1 | PNG | `.png` | stdlib `image/png` |
| 2 | JPEG | `.jpg`, `.jpeg` | stdlib `image/jpeg` |
| 3 | GIF (static & animated) | `.gif` | stdlib `image/gif` |
| 4 | WebP (lossy & lossless) | `.webp` | `golang.org/x/image/webp` (`vp8`, `vp8l`) |
| 5 | SVG | `.svg`, `.svgz` | `github.com/srwiley/oksvg` + `rasterx` |
| 6 | BMP | `.bmp` | `golang.org/x/image/bmp` |
| 7 | TIFF | `.tif`, `.tiff` | `golang.org/x/image/tiff` |
| 8 | AVIF | `.avif` | `github.com/gen2brain/avif` (`wazero` libavif/dav1d) |
| 9 | HEIC / HEIF | `.heic`, `.heif` | `github.com/gen2brain/heic` (`wazero` libheif) |
| 10 | JPEG XL | `.jxl` | `github.com/gen2brain/jpegxl` (`wazero` libjxl) |
| 11 | ICO / CUR | `.ico`, `.cur` | `github.com/sergeymakinen/go-ico` |
| 12 | APNG | `.apng`, `.png` | `github.com/kettek/apng` |
| 13 | ICNS (macOS icons) | `.icns` | `github.com/jackmordaunt/icns/v3` |
| 14 | PSD / PSB (Photoshop) | `.psd`, `.psb` | `github.com/oov/psd` |
| 15 | JPEG 2000 | `.jp2`, `.j2k` | Pure-Go OpenJPEG via `wazero` / `ccgo` |
| 16 | TGA (Truevision Targa) | `.tga` | `github.com/ftrvxmtrx/tga` |
| 17 | PPM | `.ppm` | `github.com/spakin/netpbm` |
| 18 | PGM | `.pgm` | `github.com/spakin/netpbm` |
| 19 | PBM | `.pbm` | `github.com/spakin/netpbm` |
| 20 | PAM | `.pam` | `github.com/spakin/netpbm` |
| 21 | QOI (Quite OK Image) | `.qoi` | `github.com/xfmoulet/qoi` (trivial ~150 LOC pure Go) |
| 22 | OpenEXR | `.exr` | `wazero` / `ccgo` OpenEXR or pure-Go scanline decoder |
| 23 | Radiance HDR | `.hdr`, `.pic` | `github.com/mdouchement/hdr/codec/rgbe` |
| 24 | DDS (DirectDraw Surface) | `.dds` | Pure-Go BC1–BC7/DXT block decoder (~400 LOC) |
| 25 | KTX / KTX2 (Khronos) | `.ktx`, `.ktx2` | Pure-Go container + BasisU/ASTC via `wazero` |
| 26 | PCX | `.pcx` | Pure-Go RLE decoder (~150 LOC) |
| 27 | XBM (X11 Bitmap) | `.xbm` | Pure-Go C-array bitmap parser (~100 LOC) |
| 28 | XPM (X11 Pixmap) | `.xpm` | Pure-Go ASCII palette parser (~200 LOC) |
| 29 | WBMP (Wireless BMP) | `.wbmp` | Pure-Go 1-bit decoder (~80 LOC) |
| 30 | SGI / RGB | `.sgi`, `.rgb` | Pure-Go RLE/uncompressed decoder (~200 LOC) |
| 31 | Sun Raster | `.ras`, `.sun` | Pure-Go header + RLE decoder (~150 LOC) |
| 32 | Farbfeld | `.ff` | Pure-Go 16-bit RGBA (`~60 LOC`) |
| 33 | BPG (Better Portable Graphics) | `.bpg` | `wazero` libbpg |
| 34 | FLIF | `.flif` | `wazero` libflif |
| 35 | DNG (Adobe Digital Negative) | `.dng` | TIFF/IFD parser + Bayer demosaic (or `wazero` LibRaw) |
| 36 | CR2 / CR3 (Canon RAW) | `.cr2`, `.cr3` | `wazero` LibRaw (or embedded JPEG preview via `go-mp4`/TIFF) |
| 37 | NEF (Nikon RAW) | `.nef` | `wazero` LibRaw (or embedded TIFF/JPEG preview) |
| 38 | ARW (Sony RAW) | `.arw` | `wazero` LibRaw (or embedded TIFF/JPEG preview) |
| 39 | ORF (Olympus RAW) | `.orf` | `wazero` LibRaw |
| 40 | RW2 (Panasonic RAW) | `.rw2` | `wazero` LibRaw |
| 41 | RAF (Fujifilm RAW) | `.raf` | `wazero` LibRaw |
| 42 | DICOM (Medical) | `.dcm` | `github.com/suyashkumar/dicom` |
| 43 | FITS (Astronomy) | `.fits`, `.fit` | `github.com/astrogo/fitsio` |
| 44 | EPS / PostScript | `.eps`, `.ps` | Pure-Go subset interpreter -> `tdewolff/canvas` |
| 45 | AI (Adobe Illustrator) | `.ai` | PDF-compatible stream via `pdfcpu` |
| 46 | WMF / EMF (Windows Metafile) | `.wmf`, `.emf` | Pure-Go GDI record player -> `tdewolff/canvas` |
| 47 | XCF (GIMP) | `.xcf` | Pure-Go tile/layer reader (~500 LOC) |
| 48 | JBIG2 | `.jb2`, `.jbig2` | `github.com/unidoc/unipdf` / pure-Go JBIG2 (also needed for PDF) |
| 49 | DjVu | `.djvu` | `wazero` DjVuLibre |
| 50 | ANI (Animated Cursor) | `.ani` | RIFF container wrapping `go-ico` frames |

---

## 3. Video, PDF, SQLite3, and HTML Rendering in Pure Go

### Video & Audio
- **Containers (Demuxing)**: MP4/MOV (`abema/go-mp4`), WebM/MKV (`at-wat/ebml-go`), MPEG-TS (`asticode/go-astits`), AVI/WAV (RIFF), and Ogg are all straightforward in pure Go.
- **Audio Codecs**: MP3, Vorbis, FLAC, Opus, and PCM/WAV all have idiomatic pure-Go decoders.
- **Video Codecs**: Pure-Go VP8 exists (`golang.org/x/image/vp8`), and MPEG-1/MJPEG are easy to write in Go. For **H.264 (AVC), H.265 (HEVC), VP9, and AV1**, writing a spec-compliant, SIMD-fast decoder from scratch in Go is a multi-year effort; the pragmatic pure-Go path is compiling `dav1d` (AV1), `openh264` / `FFmpeg` (H.264/VP9) to WebAssembly and running them inside `tetratelabs/wazero` (pure Go, zero cgo), then blitting decoded YUV→RGBA frames into `dma.PixelBuffer` / `pkg/ca` layers.

### PDF
- **Parsing & Object Model**: `github.com/pdfcpu/pdfcpu` handles PDF 1.0–2.0 xref tables, streams, encryption, and Flate/LZW/ASCII85 filters in pure Go.
- **Rendering**: A PDF page is a stack-based graphics content stream (`BT/ET`, `Tf`, `Tj`, `m/l/c/S/f`, `cm`, `Do`). Rendering it in pure Go requires:
  1. Interpreting the content stream into vector paths (`tdewolff/canvas` + `rasterx`),
  2. Shaping & rasterizing embedded TrueType/OpenType/CFF fonts (`go-text/typesetting` + `kernel/font`),
  3. Decoding embedded XObject images (JPEG, JPEG2000, JBIG2, Flate),
  4. Compositing onto a `pkg/ca` layer.
- For 100% fidelity on complex PDFs (transparency groups, shading patterns, AcroForms), PDFium compiled to WASM on `wazero` provides a zero-cgo fallback.

### SQLite3
- **Option A (`modernc.org/sqlite`)**: Automatically transpiles SQLite's C amalgamation to pure Go via `ccgo`. Exposes `database/sql`, supports FTS5, JSON1, R-Tree, and WAL. On `GOOS=godeep`, replace its `modernc.org/libc` file/lock primitives with `vfs.NS` calls.
- **Option B (`ncruces/go-sqlite3`)**: Runs official SQLite3 compiled to WASM inside `wazero` with a Go VFS bridge. Very easy to sandbox per browser origin (WebSQL / OPFS / IndexedDB backing store).

### HTML & CSS
1. **Parse HTML**: `golang.org/x/net/html` (already in `go.mod`) implements the full WHATWG HTML5 parsing algorithm.
2. **Parse & Match CSS**: `tdewolff/parse/v2/css` + `andybalholm/cascadia` compute the style cascade and specificity.
3. **Layout Tree**: Implement Block, Inline, Flexbox, and Grid box layout in pure Go, using `go-text/typesetting` for line breaking and glyph metrics.
4. **Paint & Composite**: Emit display lists directly into `godeep`'s `pkg/ca` retained layer tree (each `position: fixed`, `transform`, `opacity`, or `<video>`/`<canvas>` element becomes a `ca.Layer`), letting `pkg/compositor` scan out to `kernel/gpu` or Apple DCP planes.

---

## 4. One Engine for Multiple Script Dialects (JavaScript, SQLite, Shell, Python)

Can a single pure-Go engine execute **JavaScript**, **SQL (SQLite)**, **Shell**, and **Python-like** scripts? **Yes—if you separate the *dialect frontends* from a shared *bytecode VM, value model, and capability runtime*.**

### Why JS and SQLite Fit Together Better Than Expected
SQLite itself is already a bytecode virtual machine: its SQL compiler parses SQL, runs a query planner, and emits opcodes for the **VDBE (Virtual Database Engine)**—a register-based VM with registers, jumps, cursors, and scalar functions. JavaScript engines (V8 Ignition, SpiderMonkey, Goja) are also bytecode VMs operating on dynamic values.

### Unified Architecture

```
  ┌─────────────┐  ┌─────────────┐  ┌─────────────┐  ┌─────────────┐
  │ JS Frontend │  │ SQL Frontend│  │ Sh Frontend │  │ Py Frontend │
  │ (ES Parser) │  │(SQL+Planner)│  │(mvdan/sh)   │  │ (Starlark)  │
  └──────┬──────┘  └──────┬──────┘  └──────┬──────┘  └──────┬──────┘
         │                │                │                │
         ▼                ▼                ▼                ▼
  ┌────────────────────────────────────────────────────────────────┐
  │                 Shared Intermediate Representation             │
  │      (SSA / Register Bytecode + Relational Cursor Opcodes)     │
  └───────────────────────────────┬────────────────────────────────┘
                                  ▼
  ┌────────────────────────────────────────────────────────────────┐
  │                   Unified Pure-Go Bytecode VM                  │
  │  • Tagged Value (Null, Undefined, Bool, Int64, Float64,        │
  │    String, Bytes, Object/Map, Array, Closure, Cursor)          │
  │  • Cooperative Preemption (ctx.Done() check every N opcodes)   │
  │  • Capability Host ABI (vfs.NS, cap.Net, DOM, B-Tree Pager)    │
  └────────────────────────────────────────────────────────────────┘
```

### What It Actually Takes to Build

1. **Unified `Value` Representation**:
   - Must represent **both** SQL's 5 storage classes (`NULL`, `INTEGER` 64-bit signed, `REAL` float64, `TEXT` UTF-8, `BLOB` bytes) and JS's types (`undefined`, `null`, `boolean`, `number` float64, `bigint`, `string`, `symbol`, `object`/`function`).
   - Preserving `Int64` alongside `Float64` avoids corrupting 64-bit SQLite rowids/integers when passing through JS (which normally only has 53-bit safe integers in `Number`).

2. **Two Execution Modes Over One VM**:
   - **Imperative ops**: arithmetic, closures, property lookup (hidden classes / inline caches for JS), exceptions, async promises/microtask queue.
   - **Relational ops (VDBE-style)**: `OpenRead`, `OpenWrite`, `SeekGE`, `Next`, `Column`, `MakeRecord`, `Insert`, `SorterOpen`, operating on a shared B-Tree + WAL pager backed by `vfs.NS`.

3. **Zero-Copy Cross-Dialect Interop**:
   - **SQL inside JS**: A SQL query compiles directly into the same bytecode stream or returns a VM `Cursor` that implements JS's `Symbol.iterator`—no JSON/IPC serialization.
   - **JS inside SQL**: Any JS function can be registered as a SQL scalar or aggregate function (`CREATE FUNCTION`) with zero FFI overhead because both share the same `Value` stack.
   - **Virtual Tables**: A JS array, DOM subtree, or `godeep` `proc:`/`sys:` VFS directory can be queried with `SELECT ... FROM dom_nodes WHERE tag = 'a'`.

4. **Cooperative Cancellation & Sandboxing (`godeep` Rules)**:
   - Because `godeep` uses cooperative cancellation (`context.Context`) and has no MMU process isolation, the VM **must** check `ctx.Done()` and a memory/instruction budget on every backward jump and allocation. One runaway JS loop or Cartesian-join SQL query must never starve the OS.

5. **The Hard Parts (Where Dialects Resist Unification)**:
   - **Semantics of emptiness & truthiness**: SQL uses three-valued logic (`NULL = NULL` is `UNKNOWN`), JS has `null` vs `undefined` and loose `==` coercion, Shell treats everything as strings/exit codes, Python has strict types with `None`. The VM needs dialect-specific comparison/coercion opcodes rather than one universal `EQ`.
   - **Query Optimization vs. Dynamic Dispatch**: SQL's performance comes from a **cost-based query planner** (index selection, join reordering, predicate pushdown) before execution. JS's performance comes from **inline caches** and speculative specialization at runtime. These stay separate in the frontend/optimizer even if they share the backend VM.
   - **Memory Management**: JS/Python need garbage collection (Go's GC works well for a pure-Go VM), whereas a SQLite page cache wants deterministic, bounded-size byte slabs (`[]byte` pools) to avoid GC pauses during large scans.

---

## 5. Language & Dialect Comparison

The table below compares **Shell scripting**, **Python**, **JavaScript (ES 2026)**, **JavaScript (~90% Web Compatibility Baseline)**, and **SQL (SQLite3)**.

> **What is "the most recent JS version that runs ~90% of websites"?**
> In practice, **ES2020–ES2022** is the real-world compatibility floor for ~90%+ of production websites. Almost all modern frameworks (React, Vue, Next.js, Vite, esbuild) transpile/target ES2017–ES2020 (`async`/`await`, `Promise`, classes, `let`/`const`, modules, optional chaining `?.`, nullish coalescing `??`, `BigInt`, `globalThis`), and ~95%+ of live browser traffic supports ES2022 (`Array.prototype.at`, `Object.hasOwn`, class fields, top-level `await`). Critically, **Web APIs (DOM, Fetch, Events, Storage, Canvas)**—not bleeding-edge ES2026 syntax—account for the vast majority of website compatibility requirements.

| Dimension | Shell Scripting (POSIX / Bash) | Python (3.13+ / Starlark) | JavaScript (ES 2026) | JavaScript (~90% Web Baseline: ES2020–ES2022) | SQL (SQLite3 / ISO SQL) |
|---|---|---|---|---|---|
| **Primary Paradigm** | Imperative, pipeline & command orchestration | Multi-paradigm (imperative, OOP, functional) | Multi-paradigm, event-driven, prototype OOP | Multi-paradigm, event-driven, prototype OOP | Declarative, relational set-algebra |
| **Type System** | Untyped (strings & exit codes; arrays in Bash) | Dynamic, strong (optional static type hints) | Dynamic, weak (coercions), `BigInt`, `Symbol` | Dynamic, weak (coercions), `BigInt`, `Symbol` | Manifest/dynamic affinity (SQLite) or static (ISO SQL); 5 storage classes |
| **Null / Missing Semantics** | Empty string `""` / unset variable | Single `None` | `null` and `undefined` | `null` and `undefined` | `NULL` with 3-valued logic (`TRUE`/`FALSE`/`UNKNOWN`) |
| **Concurrency Model** | Subprocesses, pipelines (`\|`), background jobs | Threads (GIL / free-threaded 3.13+), `asyncio` | Single-threaded event loop, `Promise`, `async`/`await`, Web Workers | Single-threaded event loop, `Promise`, `async`/`await`, Web Workers | ACID transactions, WAL readers/writer, MVCC (server DBs) |
| **Key Language Features** | Pipelines, globbing, redirection, job control, process substitution | Indentation blocks, comprehensions, decorators, rich stdlib | Iterator helpers, `Temporal` (date/time), explicit resource mgmt (`using`), `Error.isError`, `Float16Array`, `Set` methods, `Atomics.pause` | `async`/`await`, ESM `import`/`export`, classes & private fields, `?.`, `??`, `Promise.allSettled`, `BigInt`, `Array.at`, `Object.hasOwn` | `SELECT`/`JOIN`, CTEs (`WITH RECURSIVE`), window functions, triggers, views, FTS5, JSON1 |
| **Error Handling** | Exit status (`$?`), `set -e`, `trap` | Exceptions (`try`/`except`/`finally`) | Exceptions (`try`/`catch`), Promise rejections | Exceptions (`try`/`catch`), Promise rejections | Transaction `ROLLBACK`, constraint errors, `ON CONFLICT` |
| **Memory & State** | Short-lived process env; state in files/pipes | Garbage-collected heap (refcount + cycle GC) | Garbage-collected heap (generational/concurrent GC) | Garbage-collected heap (generational/concurrent GC) | Bounded page cache + durable B-Tree on disk/VFS |
| **Pure-Go Implementation Maturity** | **Excellent**: `mvdan.cc/sh/v3` (already in `godeep`) | **Partial**: `go.starlark.net` (subset), `go-python/gpython` (partial 3.4) | **Low**: No complete pure-Go ES2026 engine yet (`goja` is ~ES5.1 + partial ES6+) | **Medium**: `goja` covers ES5.1–ES6 partially; QuickJS-NG on `wazero` covers ES2023+ in pure Go | **Excellent**: `modernc.org/sqlite` (`ccgo`) and `ncruces/go-sqlite3` (`wazero`) |
| **Implementation Effort in Go (from scratch)** | Medium (~20–40k LOC) | Large (~100k+ LOC + stdlib) | Very Large (~200k+ LOC + Intl/Temporal + Web APIs) | Large (~120k+ LOC for JS core + ~150k+ LOC for DOM/Web APIs) | Large (~150k+ LOC for full planner + B-Tree + WAL) |
| **Role in Gomium** | Automation, dev tools, `sh` integration | Extensions, data/ML notebooks, scripting | Future-proof web apps & modern JS standards | Running ~90% of today's real-world web | Local storage, history, bookmarks, IndexedDB/OPFS backing, structured DOM/VFS queries |

## Machine code for scripts (`jsjit`)

`pkg/web/v8/native` compiles hot loops that only work on numbers to machine code, through wazero and the board's executable pool. It is on by default since it passed `jsjit test` on the Mac (2026-12-23). The switch is in godeep.db (`pkg.godeep/pkg/web/v8`, key `tiers`) and counts for pages opened after a change:

```
jsjit test        # results and speed with and without it, on this machine; ends in PASS or FAIL
jsjit on | off    # for every page opened from then on
jsjit default     # forget the choice
jsjit             # what holds now
```

WebAssembly of pages has a check that lets it be ended, as Go can't preempt it (docs/gomium/TabSeparation.md, third_party/wazero/README.godeep.md). `wasmstop off` turns only that off, for pages opened from then on, `wasmstop on` turns it on again, and `wasmstop test` tries it on this machine.
