# 004: Virtual Terminal Engine (`vt/`)

## Objective

Implement the virtual terminal multiplexer pane subpackage (`vt/`) on top of **`charm.land/cvt` (`v1.1.0`)**, **`github.com/charmbracelet/ultraviolet`**, and **`github.com/charmbracelet/x/ansi`**, with **zero `tcell`, `go-runewidth`, or `rivo/uniseg` dependencies** and every `.go` file `<= 800` LOC.

`vt/` bridges raw PTY byte streams (`ship.Stream` from `003-hc-client`) and `ultraviolet` cell surfaces (`uv.Screen`, `uv.Buffer`, `uv.Window` for `005-tui-shell`), cleanly separating automatic emulator query replies (`FrameAutomaticInput` kind `6`) from human keyboard/mouse/paste input (`FrameData` kind `0`) while providing flicker-free resize-collapse guards, `REP` UTF-8 box-drawing filtering, Copy-Mode search/link detection, and outer-host Kitty Graphics Protocol virtualization (`U=1` Unicode placeholders + direct `a=p` placements + confined local `/dev/shm` `t=s`).

This specification builds on **[001-core-domain/spec.md](../001-core-domain/spec.md)** and follows **[project-layout.md](../project-layout.md)**. For the dual-path rendering, graphics virtualization, and human-vs-automatic input routing topology, see **[diagram.html](./diagram.html)**.

---

## Scope, Dependencies & Files to Create

### Module Dependencies (`go.mod`)

`004-vt-engine` introduces the first external Charm dependencies in `go.mod` (matching `charm.land/cvt v1.1.0`'s verified module graph):

- `charm.land/cvt v1.1.0` — Concurrency-safe virtual terminal emulator (`SafeEmulator`) with native primary-screen soft-wrap reflow, ring scrollback, DEC Mode 2026 `syncScr`, `OSC 10/11/12` + `?2031h` color queries, `?2048h` in-band resize, `OSC 8` links, and `OSC 133` prompt marks.
- `github.com/charmbracelet/ultraviolet v0.0.0-20261216112014-4a8c41abade1` — `uv.Cell`, `uv.Screen`, `uv.Buffer`, `uv.Window`, `uv.Rectangle`, `uv.CursorShape`, `uv.KeyEvent` (`KeyPressEvent`, `KeyReleaseEvent`), `uv.MouseEvent`, and `uv.PasteEvent`.
- `github.com/charmbracelet/x/ansi v0.12.1` — `ansi.FirstGraphemeCluster(..., ansi.GraphemeWidth)`, `ansi.BasicColor`/`IndexedColor`/`RGBColor`, and mode/sequence helpers.
- `golang.org/x/sys v0.51.0` — Used on `darwin` (`vt/kitty_shm_darwin.go`) for `shm_open`/`shm_unlink` + read-only `mmap` PNG header inspection.

### Files to Create / Update

```text
/home/jmmaranan/workspace/ship/
├── go.mod & go.sum             (add charm.land/cvt v1.1.0, ultraviolet, x/ansi, golang.org/x/sys)
├── taskfile.yaml               (extend layout:check to enforce ./vt inward import DAG)
└── vt/
    ├── pane.go                 (PaneVT over *cvt.Emulator, Options, Display/Palette defaults, Write, Resize, Close)
    ├── chunk.go                (APC/ESC-aware chunk splitter, cross-Write UTF-8/retroactive grapheme join, alt autowrap)
    ├── esc_scan.go             (streaming escape/CSI/OSC/APC state scanner across chunk and Write boundaries)
    ├── paint_reply.go          (eager non-blocking reply pipe queue/dispatcher + streaming replacement-paint scanner)
    ├── freeze.go               (Mode 2026-aware post-resize collapse guard, attach-hold, FlushSync, Unfreeze)
    ├── sb_guard.go             (post-resize CSI 3J scrollback guard, sub-history anchor splice, lossless temp-emu rebuild)
    ├── rep.go                  (zero-alloc-fast-path CSI Pn b REP multi-byte UTF-8 & grapheme cluster filter)
    ├── modes.go                (lock-free atomic input-mode mirror for Kitty keyboard, modifyOtherKeys, mouse, paste, focus)
    ├── input.go                (pure-[]byte EncodeKey incl. PUA 57399+, EncodeMouse, C1-safe EncodePaste, EncodeFocus)
    ├── blit.go                 (ViewportView, 0-alloc Blit into uv.Screen, wide-cell clip, soft-wrap copy, text export)
    ├── links.go                (OSC 8, URL, and file:line[:col] scanner, WordBoundsAt/LineBoundsAt, soft-wrap Search)
    ├── kitty_diacritics.go     (U+10EEEE detector + 297-entry Kitty row/col/MSB combining diacritic codecs)
    ├── kitty_gfx.go            (GraphicsSink, HostGraphicBatch, GraphicsSnapshot, 4096B chunked host APC builders)
    ├── kitty_apc.go            (APC G parser, m=1..m=0 staging, a=t default, I=/o=z/x=/y=, d=lowercase vs uppercase)
    ├── kitty_direct.go         (direct-placement cursor advance, linefeed/margin/scroll tracking, Mode 2026 sync snapshot)
    ├── kitty_shm_common.go     (shared POSIX shm basename validator, base64 decoder, 24-byte PNG IHDR parser)
    ├── kitty_shm_linux.go      (os.OpenRoot("/dev/shm") O_NOFOLLOW|O_NONBLOCK UID-verified t=s passthrough)
    ├── kitty_shm_darwin.go     (macOS libSystem shm_open/shm_unlink + page-aligned mmap PNG IHDR peek)
    ├── kitty_shm_darwin.s      (macOS arm64/amd64 cgo_import_dynamic libSystem trampolines)
    ├── kitty_shm_other.go      (fallback stub for non-Linux/macOS targets)
    ├── pane_test.go            (lifecycle, unattached/stalled DrainReplies safety, replacement paints, REP, OSC 10/11/12)
    ├── freeze_scroll_test.go   (Mode 2026 collapse guard, post-resize CSI 3J guard, text-anchored resize offset, ring scroll)
    ├── input_test.go           (uv.KeyPress/Release across Kitty flags + PUA keys, modifyOtherKeys, mouse, C1 paste guard)
    ├── input_parity_test.go    (900-case cvt reference key-encoding parity matrix)
    ├── blit_links_test.go      (0-alloc Blit, wide-cell clip, U=1 HostID remap, soft-wrap copy & search, wide-char links)
    ├── kitty_gfx_test.go       (U=1 virtual, direct scroll/margin/cursor/sync, 4096B chunks, d=a vs d=A, rehydrate, t=s)
    ├── round2_test.go          (Pass 2 regression assertions B1-B7 and nits)
    ├── round3_test.go          (Pass 3 regression assertions C1-C5, multi-step drag, shell+agent splice, 4095B/1B frames)
    ├── property_test.go        (cut-at-any-byte + 1B stream invariance, 300-random-drag 0-loss, Write contract, 10k speed)
    ├── fuzz_drag_test.go       (500-stream 2-way/3-way/1B cut fuzzer + 1,000 mixed-redraw wrapped drags 0-line-loss)
    ├── sb_guard_v1_test.go     (full primary-screen v1 resize_guard_test.go parity suite incl. 3J+2J, H+0J, box borders)
    └── coverage_test.go        (additional protocol and public API branch coverage)
```

### Package & Complexity Guardrails

1. **Inward-only import DAG (`task layout:check`):**
   - `github.com/jmmaranan/ship/vt` (and its tests) may import **only** Go stdlib packages, `github.com/jmmaranan/ship`, `charm.land/cvt`, `github.com/charmbracelet/ultraviolet` (and `ultraviolet/*`), `github.com/charmbracelet/x/ansi` (and `x/ansi/*`), and `golang.org/x/sys/unix`.
   - Zero imports of `hc/`, `mock/`, `tcell`, `go-runewidth`, or `rivo/uniseg`.
2. **Linter & complexity discipline (`.golangci.yml`):**
   - Every `.go` file `<= 800` LOC (`task layout:check`).
   - Decompose state machines (`rep.go`, `kitty_gfx.go`, `input.go`, `links.go`) into small table-driven or per-action helpers so every function satisfies `funlen`, `gocyclo <= 15`, `gocognit <= 20`, and `nestif <= 4` without blanket `nolint` directives.

---

## 1. `PaneVT` Lifecycle, Display Defaults & Automatic Replies (`vt/pane.go`)

```go
package vt

import (
	"image/color"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

const (
	DefaultCols            = 80
	DefaultRows            = 24
	DefaultScrollbackLines = 10000
	DefaultCellPxW uint32  = 8
	DefaultCellPxH uint32  = 16
)

// Options configures a new PaneVT instance.
type Options struct {
	Cols            int
	Rows            int
	ScrollbackLines int
	KittyGraphics   bool
	CellPxW         uint32
	CellPxH         uint32
	GraphicsSink    GraphicsSink
	Palette         *ship.Palette
	Display         *ship.Display
	Now             func() time.Time // Optional deterministic clock for tests
}

type PaneVT struct { /* unexported fields guarded by mu + lock-free atomics */ }

func New(opts Options) *PaneVT
func DisplayFromPalette(p ship.Palette, cellPxW, cellPxH uint32) ship.Display
```

### Core Lifecycle & Stream Separation Rules

1. **Strict Separation of Automatic Replies vs. Human Input (Non-Blocking Queue):**
   - `PaneVT` embeds `*cvt.Emulator` directly under `PaneVT.mu` (avoiding `SafeEmulator`'s redundant mutex and per-cell heap clones). Because `cvt.Emulator` writes automatic terminal query responses (`DA1`, `DSR`, `DECRQSS`, `XTGETTCAP`, `OSC 10/11/12 ; ?`, `CSI ? u`, `CSI ? 4 m`, `?2031h`, `?2048h`, XTWINOPS `14t/16t/18t`) to an unbuffered `io.Pipe` while `p.mu` is held, `vt.New` immediately starts an internal pipe-reader goroutine that drains `emu.Read(...)` into a bounded in-memory reply queue so `Write`/`Resize` never block even before `DrainReplies` is attached or when a consumer stalls.
   - **`(p *PaneVT) DrainReplies(onReply func([]byte))`** starts at most one decoupled dispatcher goroutine that pops queued replies and invokes `onReply` with zero locks held (wired by `tui/` to `ship.Stream.SendAutomaticInput` — wire kind `6`).
   - **Never call `emu.SendKey`, `emu.SendMouse`, `emu.Paste`, `emu.SendText`, `emu.Focus`, or `emu.Blur`:** Human input MUST be encoded via `PaneVT.EncodeKey`, `EncodeMouse`, `EncodePaste`, and `EncodeFocus` (`vt/input.go`), returning `[]byte` directly for `ship.Stream.SendInput` (wire kind `0`).
   - Kitty Graphics (`APC G`) batches (`GraphicsSink.SendGraphics`) and client acknowledgments (`SetGraphicsReplyHandler`) are queued during `emu.Write` and flushed in FIFO order **after** releasing `p.mu`. `GraphicsSink.AllocHostID` runs synchronously under `p.mu` and must not call back into `PaneVT`; `WithViewportRead` callbacks hold `p.mu.RLock` and must read `ViewportView` rather than calling back into `PaneVT`.
2. **Safe Teardown (`(p *PaneVT) Close() error`):**
   - Idempotent (`nil` on second call). Marks closed, clears user reply callbacks, and calls `emu.Close()` **before** acquiring `p.mu.Lock()` so any in-flight `e.pw` pipe write unblocks immediately; waits only for the internal pipe-reader goroutine (never blocking on a stalled or self-closing `onReply`), releases owned host Kitty graphics IDs outside `p.mu`, clears scrollback and frozen snapshots, and resets atomic mode flags.
3. **Palette & Display Synchronization (`ApplyPalette`, `ApplyDisplay`, `SetCellPixels`):**
   - Configures `SetDefaultForegroundColor`, `SetDefaultBackgroundColor`, `SetDefaultCursorColor`, and `SetCellSize(int(cellPxW), int(cellPxH))` on the underlying `cvt.Emulator` so `OSC 10/11/12 ; ?` queries never return empty/black defaults when a theme is loaded, and live Omarchy theme switches automatically emit `?2031h` dark/light notifications when subscribed.
4. **Chunked `Write(data []byte)` & `herdr-core` Replacement-Paint Bracketing:**
   - Streaming scanner across arbitrary `Write` chunk boundaries detects `herdr-core` `paint_state` replacement paints (`\x18\x1b[!p` ... `\x1b[?9001h|l`, bounded by a `4 MiB` safety cap) and strips ConPTY win32-input-mode toggles (`\x1b[?9001h`, `\x1b[?9001l`). On replacement-paint start (`\x18\x1b[!p`), injects `ESC c` (`RIS`) immediately after `\x18` and preserves `ScrollOffset` so `CSI 2 J` inside the repaint never pushes duplicate screen copies into scrollback, both main/alt Kitty keyboard stacks and DEC modes reset cleanly, and any half-staged graphics upload is discarded.
   - Splits large writes into ASCII-boundary / escape-safe sub-chunks (never splitting `U+10EEEE` + combining diacritics or multi-rune grapheme clusters across `emu.Write` calls), tracks main-screen full-ring scrollback evictions to shift active selections accurately, runs `repFilter` (`vt/rep.go`), updates `contentGen` and `renderGen` (when unfrozen and outside an open Mode 2026 sync frame), and flushes queued graphics batches/replies after unlocking.
5. **Text-Anchored `Resize(cols, rows int)` & `ResizeWithFreeze(cols, rows int)`:**
   - `cvt v1.1.0`'s `Emulator.Resize(w, h)` performs native primary-screen + scrollback soft-wrap reflow, resetting `ScrollOffset` to `0`. `PaneVT.Resize` preserves a scrolled-up user's reading anchor across width rewraps by measuring text offset from the bottom before reflow and walking back to the matching text row afterward, clears stale mouse selections when grid dimensions change, and resets offset to `0` on the alternate screen.

---

## 2. Viewport Freeze & Post-Resize Collapse Guard (`vt/freeze.go`)

Coding agents built on Ink/React (`agy`, `claude`, `gemini`) frequently clear or collapse a dense 30+ row transcript down to a 1–2 row prompt upon `SIGWINCH` (often wrapped in an immediate DEC Mode 2026 `?2026h`..`?2026l` frame) and debounce `300–1100ms` before writing the re-wrapped transcript. Relying on `cvt`'s Mode 2026 `syncScr` alone flashes blank as soon as that intermediate `?2026l` lands.

`PaneVT` layers an explicit viewport freeze snapshot (`freezeCells []uv.Cell`, cursor state, and `*GraphicsSnapshot`) over `cvt`'s `syncScr`:

- `FreezeViewport() bool` — Snapshots the current non-empty visible grid (`IsFrozen() == true`).
- `FreezeForResize() bool` & `FreezeForPendingResize(targetCols, targetRows int) bool` — Snapshots the visible grid before a local grid resize or outbound `Stream.Resize` RPC; defers collapse evaluation while DEC Mode 2026 (`?2026h`) synchronized output is still open (evaluating once `?2026l` closes or `cvt.SyncTimeout` expires); holds the snapshot across in-flight old-size frames (`pendingResizeMaxWait = 250ms`) and across post-resize blank or dense-to-tiny (`>= 10` text rows collapsing to `<= max(8, height/5)` and `<= 1/5` of prior rows within `postResizeWindow = 1500ms`) intermediate redraws (`IsCollapseHolding() == true`). Also arms a post-resize primary-screen scrollback guard inside `postResizeWindow` that preserves reflowed scrollback across destructive post-SIGWINCH clears (`CSI 3 J`, `CSI 3 J + CSI 2 J`, and full-screen `CUP home + CSI 0 J`) while deduplicating overlapping viewport tails and full-history re-emissions without losing unique lines. On primary-screen `ResizeWithFreeze`, immediately refreshes the snapshot with the newly reflowed grid so width changes feel instantaneous (`0ms`) while keeping collapse protection armed.
- `BeginAttachHold()` — Holds a newly attached pane blank while initial `AttachRequest.History` bytes replay into scrollback so the user never sees rapid top-to-bottom scrolling on tab open.
- `FlushSync() bool` & `UnfreezeViewport() bool` — Safety timeout and explicit release hooks for `tui/`'s frame timer, releasing any active hold and advancing `RenderGen()`.

---

## 3. Multi-Byte UTF-8 `REP` Filter (`vt/rep.go`)

`charm.land/cvt v1.1.0` (`utf8.go:270`) updates `e.lastChar` only when `len(content) == 1` (single-byte ASCII), causing `CSI Pn b` (`REP`) after a 3-byte UTF-8 box-drawing rune such as `'─'` (`U+2500`) to repeat a stale ASCII character instead of `'─'`.

- `repFilter` scans byte chunks in streaming ground/ESC/CSI/OSC/string states across `Write` boundaries (buffering in-flight `ESC`/`CSI` prefixes across chunk splits and aborting active sequences cleanly on `CAN` `0x18` / `SUB` `0x1a`):
  - **Zero-allocation fast path:** When a chunk contains no `ESC` / `8-bit CSI` (`0x9b`) while in ground state, returns the input slice untouched (`0` heap allocations).
  - **UTF-8 & grapheme cluster expansion:** Segments non-ASCII printables via `ansi.FirstGraphemeCluster` and expands strict digit-only `CSI Pn b` (`Pn` clamped to `min(cols*rows, 65535)`, default `1`; private/intermediate forms like `CSI ? 3 b` are untouched) into copies of the last printed non-ASCII rune or multi-rune grapheme cluster (flags, skin-tone/ZWJ emoji, box-drawing), while suppressing `CSI Pn b` immediately after `RIS` or `DECSTR` so stale characters never leak. When a dropped sequence started in a prior chunk (`startIdx < 0`), emits `CAN` (`0x18`) to cancel the dangling prefix so subsequent characters are never swallowed.
  - **Cluster & expansion bounds (`maxClusterBytes = 64`):** Any grapheme cluster longer than `64` bytes is never stored for `REP` expansion (`recordCluster` clears `lastCluster`, sets `hasUTF8 = false` and `suppress = true` so a following `REP` is dropped) and never tracked or extended by retroactive grapheme joins (`vt/chunk.go`). UTF-8 `REP` expansion in `stepCsi` draws from both persistent input-proportional token buckets—bytes (`384` bytes per raw input byte, burst cap `max(maxRepeat * 64, 1,572,864)` bytes—`1.5 MiB` floor up to `~4 MiB` on large panes where `maxRepeat <= 65,535`) and cells (`count` deducted from `cellBudget`, preventing alternating ASCII and 2-byte repeats from draining both buckets independently; zero loss measured up to `998` cols)—starting full on construction and clamping on resize.
  - **ASCII / passthrough `REP` clamp (`minRepCellBurst = 524,288` cells):** Enforced directly inside `cvt` via `emu.RegisterCsiHandler('b', ...)` (`repFilter.limitRepeat`) so it is immune to CSI parameter-spelling and parser-desync bypasses (extra `;`/`:` parameters, embedded `NUL`/`DEL`, post-param `<`, `8-bit CSI` `0x9b`, C0 command resets, and partial `ESC`/`OSC`/`APC` prefixes). Every executed `CSI b` draws from a persistent input-proportional cell token bucket (`128` cells per raw input byte, burst cap `max(maxRepeat, 524,288)` cells; starts full on construction and clamps on resize). Both token buckets are credited once per emitted chunk inside `writeChunkedLocked` right before `repFilter.filter(rawChunk)` (after carries are stripped, so carried bytes are credited exactly once on the write where they enter `filter`). Large writes earn full credit chunk-by-chunk while keeping each chunk's expansion strictly bounded by the burst cap (`<= 4 MiB` for UTF-8, `<= 524,288` cells for ASCII). Each executed `CSI b` clamps `want = max(param0, 1)` to `allowed = min(want, maxRepeat, cellBudget)`, rewriting `params[0]` when lowered and skipping the handler when `cellBudget == 0`. Synthetic streams emitting back-to-back full-screen single-`REP` frames can exhaust the burst bucket and clip subsequent synthetic frames until input bytes refill it; normal row-by-row TUI drawing stays complete indefinitely.

---

## 4. Native `ultraviolet` Input Mode Mirror & Encoders (`vt/modes.go`, `vt/input.go`)

`PaneVT` packs active terminal input modes into lock-free atomics updated via `cvt.Callbacks` (`EnableMode`, `DisableMode`, `AltScreen`) and lightweight CSI/ESC hooks for Kitty keyboard stacks (`CSI > flags u`, `CSI < count u`, `CSI = flags ; mode u` per main/alt screen, including full Kitty PUA keycodes `57399+` for keypad/media/modifier keys) and `xterm` `modifyOtherKeys` (`CSI > m`, `CSI > 4 ; level m` for valid levels `0..2`, `CSI > 4 n`). `RIS` (`ESC c`) resets all modes and both Kitty stacks; `DECSTR` (`CSI ! p`) resets `DECCKM`, `DECNKM`, and `modifyOtherKeys` while preserving Kitty keyboard stacks (matching `cvt` and Kitty):

### Public Input Encoding API

```go
// EncodeKey encodes a uv.KeyPressEvent or uv.KeyReleaseEvent into PTY wire bytes
// honoring the pane's active Kitty keyboard protocol flags (1|2|4|8|16), xterm
// modifyOtherKeys (0..2), DECCKM (?1h), DECNKM (?66h), and DECBKM (?67h).
// Returns nil when the event generates no wire bytes (e.g. KeyReleaseEvent when
// Kitty flag 2 report_event_types is not enabled).
func (p *PaneVT) EncodeKey(ev uv.KeyEvent) []byte

// EncodeMouse encodes a uv.MouseClickEvent, uv.MouseReleaseEvent, uv.MouseMotionEvent,
// or uv.MouseWheelEvent at 0-based pane-local cell coordinates (paneCol, paneRow)
// honoring active DEC mouse tracking (9/1000/1002/1003), encodings (1006 SGR, 1016
// SGR-Pixel using cellPxW/cellPxH, 1015 URXVT, 1005 UTF-8, or X10), and ?1007h
// alternate scroll on the alt screen. Returns nil when not subscribed.
func (p *PaneVT) EncodeMouse(ev uv.MouseEvent, paneCol, paneRow int) []byte

// EncodePaste encodes pasted text (e.g. from uv.PasteEvent.Content). When DEC mode
// ?2004h (bracketed paste) is active, strips ESC (0x1b), Unicode C1 controls
// (U+0080..U+009F including U+009B CSI), and standalone raw 0x80..0x9F bytes
// without corrupting multi-byte UTF-8 runes, and wraps in "\x1b[200~" ... "\x1b[201~".
// When ?2004l is inactive, strips 7-bit and C1 paste-end sequences ("201~") until
// reaching a fixpoint and normalizes "\r\n" / "\n" to "\r".
func (p *PaneVT) EncodePaste(text string) []byte

// EncodeFocus returns "\x1b[I" (focused) or "\x1b[O" (blurred) when DEC mode ?1004h
// is enabled on the pane, or nil otherwise.
func (p *PaneVT) EncodeFocus(focused bool) []byte

// Lock-free mode queries for tui/ routing decisions:
func (p *PaneVT) KeyboardState() (kittyFlags, modifyOtherKeys uint8)
func (p *PaneVT) MouseTrackingEnabled() bool
func (p *PaneVT) MouseAnyMotionEnabled() bool
func (p *PaneVT) BracketedPasteEnabled() bool
func (p *PaneVT) FocusReportingEnabled() bool
func (p *PaneVT) InBandResizeEnabled() bool
func (p *PaneVT) ColorSchemeUpdatesEnabled() bool
```

---

## 5. Single-`RLock` `ultraviolet` Blitter, Links & Search (`vt/blit.go`, `vt/links.go`)

### Coordinate System (`absRow`)

All scrollback, selection, search, and link APIs use a unified 0-based `absRow` coordinate in `[0, TotalLines())`:
- On the **main screen**: `0 .. ScrollbackLen()-1` are scrollback lines (oldest to newest), and `ScrollbackLen() .. ScrollbackLen()+ rows - 1` are the live screen rows `0 .. rows-1`.
- On the **alternate screen**: `ScrollbackLen() == 0`, so `absRow` equals screen row `0 .. rows-1`.

### Direct `uv.Screen` Blitter (`PaneVT.Blit`)

```go
// CursorState describes the pane's projected cursor inside the target uv.Rectangle.
type CursorState struct {
	X, Y    int // Absolute coordinates in dst uv.Screen
	Visible bool
	Shape   uv.CursorShape
	Blink   bool
	Color   color.Color
}

// BlitOptions configures visual overlays applied in a single pass during Blit.
type BlitOptions struct {
	DimInactive   bool
	SearchMatches []SearchMatch // Optional visible/row matches to highlight
	ActiveMatch   *SearchMatch  // Optional focused search match (accent highlight)
}

// Blit copies the pane's visible viewport (frozen snapshot, scrolled view, or live
// screen) directly into dst over area under a single RLock, remapping Kitty U=1
// placeholder cells to outer-host image IDs and applying selection/search/dim styles
// without mutating emulator cells or round-tripping through ANSI strings.
func (p *PaneVT) Blit(dst uv.Screen, area uv.Rectangle, opts BlitOptions) CursorState
```

- Also exposes `WithViewportRead(fn func(*ViewportView))`, `ScrollbackLen()`, `TotalLines()`, `ScrollOffset()`, `ViewportTopAbsRow()`, `ScrollBy(delta int)`, `ScrollToBottom() bool`, `EnsureRowVisible(absRow int)`, `Clear()`, `SetSelection(r0, c0, r1, c1 int)`, `ClearSelection() bool`, `SelectionBounds()`, soft-wrap-aware `ExtractSelection(r0, c0, r1, c1 int, lineMode bool) string` (delegating to `cvt.Emulator.Text` so soft-wrapped lines copy without spurious newlines), `LineText(absRow int) string`, `LiveScreenSnapshot()`, `TailLines(maxLines int) []string`, and `DumpPlainText() string`, and clips trailing width-2 glyphs cleanly at `area.Max.X` when `area.Dx() < Cols`.

### Links & Copy-Mode Search (`vt/links.go`)

- `LinksOnRow(absRow int) []DetectedLink` & `LinkAt(absRow, col int) (DetectedLink, bool)` & `ScanLineLinks(line string) []DetectedLink`:
  - Detects `LinkOSC8` (`uv.Cell.Link.URL`, highest precedence), `LinkURL` (`https://`, `http://` with balanced-parenthesis and punctuation trimming), `LinkFileLine` (`path/to/file.ext:line[:col]` and `#L<line>(-L<end>)?`), and `LinkFilePath` (plain relative/absolute/`~/` paths and bare filenames with extension, excluding pure numeric dotted tokens like `127.0.0.1`), returning exact inclusive cell columns `(StartCol, EndCol)` computed via `ansi.FirstGraphemeCluster(..., ansi.GraphemeWidth)` for wide CJK/emoji safety.
  - `LinkAt(absRow, col)` joins contiguous soft-wrapped rows around `absRow` up to an `8 KiB` total joined-byte cap (returning no link rather than a truncated URL if exceeded), and follows trailing wide-glyph spacer cells to the base cell's `OSC 8` URL.
- `WordBoundsAt(absRow, col int) (startCol, endCol int, ok bool)` & `LineBoundsAt(absRow int) (startCol, endCol int, ok bool)` for double-click / triple-click selection.
- Generation-cached soft-wrap-aware case-insensitive search (`FindRowMatches`, `Search`, `SearchFrom`, `SearchMatchIndex`, `CountMatches` backed by `cvt.Emulator.Search`) supporting matches that span soft-wrapped row boundaries and invalidating automatically on `contentGen` advances.

---

## 6. Kitty Graphics Protocol Virtualization (`vt/kitty_*.go`)

`PaneVT` registers a custom `APC` handler on `cvt.Emulator` (`emu.RegisterApcHandler`), bypassing `cvt`'s in-memory `320 MiB` `*image.NRGBA` decoder and virtualizing Kitty Graphics commands onto outer-host 24-bit image IDs via `GraphicsSink`:

1. **Virtual Placements (`U=1` Unicode Placeholders) & Protocol Conformance:**
   - Default omitted `a=` action is `a=t` (transmit-only); `t=f` file media return `ENOTSUP`; local-only `t=t` temp files (gated on `shmEnabled`, strictly inside `os.TempDir()`, containing `tty-graphics-protocol`, UID-owned regular `O_NOFOLLOW`, unlinked after read) are supported; `S=` (size) and `O=` (offset) are parsed and forwarded on `t=s`/`t=t`; `I=` image numbers, `o=z` compression, source crop (`x=`, `y=`, `w=`, `h=`), pixel offsets (`X=`, `Y=`), and animation/frame parameters (including `a=p,U=1`) are preserved; client replies are emitted only for non-delete commands when `i != 0 || I != 0` (honoring `q=1`/`q=2`; `a=d` never replies), and outbound host base64 payloads larger than `4096` bytes (including `a=f` animation frames) are chunked into `<= 4096`-byte `m=1` .. `m=0` APC sequences.
   - Continuation chunks in `handleChunk` match when `a=` is omitted or equals the active upload's action (including chunked `a=f`, `a=t`, `a=T`) and `i=`/`I=` are omitted or match; stale uploads abort on a different command or image ID/number.
   - `O=`/`S=` bounds validation uses overflow-safe `offset > size || length > size-offset`.
   - Allocates a unique 24-bit outer `HostID` via `GraphicsSink.AllocHostID()`, emits `q=2` host transmit + virtual `a=p,U=1` batches (`HostGraphicBatch`), and maintains an immutable `GraphicsSnapshot` (`(paneImageID, panePlacementID) -> hostID` with `HostIDs()`). Direct placement deletes (`d=a`, `d=i`, positional/`z`) update `g.direct` and are diffed by `tui` (`preDeletes` before `postPuts`, keyed with monotonic `DirectPlacement.Gen`); `U=1` virtual placement deletes emit into `preGfxBytes` (`Delete: false`) to stay ordered before `a=p,U=1`. Uppercase image-free deletes (`d=A`, `d=I`, `d=N`, ...) emit `Delete: true` (`a=d,d=I,i=<hostID>`), except `d=I,i=<id>,p=<pid>` frees the image only when no placements remain. `releaseAll()` preserves earlier queued `Delete: true` batches before appending remaining deletes.
   - Retention budgets are sized for 4K tile workloads (`maxRetainedImages = 1024`, `maxDirectPlacements = 2048`, `maxRetainedBytes = 512 MiB`) using real `byteCost` (`S=` / `info.Size` / `w*h*4` for `t=s`, `len(payload)` for `t=d`/`t=t`) and evicting unplaced images ahead of placed images.
   - During `PaneVT.Blit`, any cell starting with `U+10EEEE` (`IsKittyPlaceholder(cell.Content)`, 4-byte constant-time check) has its 24-bit `Fg` RGB / `ansi.BasicColor` / `ansi.IndexedColor` index combined with its optional 3rd MSB diacritic rewritten on a stack `uv.Cell` copy to the mapped `HostID` before `dst.SetCell`, and is protected from `DimInactive`, selection, and search overlays mutating `Fg`.
2. **Direct Placements (`a=T`/`a=p` without `U=1`) & Live Parser Cursor:**
   - Tracks the live parser cursor `liveCur [2]uv.Position` on `kittyGraphics` (via `cvt.Callbacks.CursorPosition`, resynced on `ESC c` to zero both screens, `AltScreen(true)` to `(0,0)` matching `cvt`'s `setAltScreenMode(true)`, and `resizeLocked` resyncing active and clamping inactive) so parser-time placements, deletes, and scroll hooks remain exact while DEC Mode 2026 (`?2026h`) holds the visible emulator screen back.
   - Buffers outbound `HostGraphicBatch` items while `?2026h` is active (flushing atomically on `?2026l`, sync timeout, or `Close`, while keeping client replies immediate) and cancels/drops pending upload batches (immediately unlinking any private SHM hard-link) if deleted or superseded before flush.
   - Tracks `DirectPlacement` records per screen (main vs. alt) with `Natural` (`c == 0 && r == 0`), stable per-placement `SynthID` when `PlacementID == 0`, source crop (`x`, `y`, `w`, `h`), sub-cell pixel offsets (`X`, `Y`, included in `resolvePlacementCells`), resolved cell dimensions (`c`, `r`; omitted in `AppendHostDirectPutSeq` when `Natural` is true), cursor advancement when `C != 1`, and `z`-index; shifts or clips placements across ordinary linefeeds (`LF`/`VT`/`FF`/`IND`/`NEL`/`RI`), `SU`/`SD`/`IL`/`DL`, `DECSTBM`/`DECSLRM` margins, screen clears, `RIS`, and Mode 2026 synchronized-output snapshots.
   - Provides `DirectPlacementsSnapshot() []DirectPlacement` + `AppendHostDirectPutSeq` / `AppendHostDirectPlacementDeleteSeq` / `AppendHostDeleteSeq` so `005-tui-shell` can render direct placements atomically in upload -> render -> put -> delete order inside its outer Mode 2026 TTY flush.
   - Supports `RehydrateHostGraphics() bool` (re-emitting retained base64 uploads, and re-inspecting/re-linking live `t=s` objects without keeping heap base64 backups — skipping silently if the source was already unlinked) and `EvictHostGraphicsID(hostID uint32) bool`.
3. **Confined Zero-Copy Local POSIX Shared-Memory (`t=s`) Passthrough (`kitty_shm_*.go`):**
   - Disabled by default (never enabled for remote `<machine>/<id>` terminals!); enabled explicitly via `SetGraphicsShmEnabled(true)` only for local panes when the outer host terminal passes a `CreateLocalShmProbe()` startup capability check.
   - **Linux (`kitty_shm_linux.go`):** Confines `/dev/shm` inspection against symlink/FIFO traversal at validation time via `os.OpenRoot`, `O_RDONLY|O_NONBLOCK|O_NOFOLLOW`, and `f.Stat()` regular-file + current-UID verification. `CloneLocalShmForHost(srcName)` creates a zero-copy per-viewer hard-link (`ship-k-<pid>-<seq>`) via `unix.Linkat` on `/dev/shm` dirfd so multiple local `ship` viewers never race when the outer host terminal unlinks the name it reads. `SweepDeadShmFiles()` removes UID-owned `ship-p-<deadpid>-*`, legacy `ship-shm-probe-<deadpid>-*`, and `ship-k-<deadpid>-*` files whose PID returns `ESRCH`, and `CleanupOwnHostShm()` removes the current process's own links on teardown.
   - **macOS (`kitty_shm_darwin.go` + `kitty_shm_darwin.s`):** Validates basenames `<= 30` bytes (`PSHMNAMLEN - 1`), opens via `libSystem.B.dylib` `shm_open(O_RDONLY)` + `fstat` UID check, and reads 24-byte PNG `IHDR` dimensions via page-aligned read-only `mmap`. `CloneLocalShmForHost` and `SweepDeadShmFiles` fall back cleanly outside Linux.
   - When `Config.KittyGraphics == false`, `APC G` sequences are consumed quietly with zero heap image retention.
4. **Sub-Cell SGR-Pixel Mouse (`?1016h`):**
   - Exposes `MousePixelEnabled() bool` and `EncodeMousePixel(ev uv.MouseEvent, panePxX, panePxY int) []byte` to forward exact sub-cell pane-local pixel coordinates when `?1016h` is active (falling back to cell coords for other encodings).

---

## 7. Verification Criteria

- **Core emulator, freeze & `REP` tests (`vt/pane_test.go`):**
  - Verifies `DrainReplies` receives automatic `DA1`, `DSR`, `OSC 10/11/12 ; ?`, `CSI ? u`, `?2031h`, and `?2048h` replies while `EncodeKey`/`EncodeMouse`/`EncodePaste` never write to `DrainReplies`.
  - Verifies primary-screen soft-wrap reflow preserves scrolled-up `ScrollOffset`, `FreezeForResize` / `FreezeForPendingResize` holds pre-resize snapshots across collapsed 2-line Ink Mode 2026 frames and releases once dense text returns or `FlushSync()` fires, `herdr-core` `\x18\x1b[!p ... \x1b[?9001h|l` replacement-paint bracketing across split chunks, `REP` (`CSI Pn b`) repeating multi-byte UTF-8 `'─'` (`U+2500`) with zero allocs on non-REP chunks, and race-clean `Close()` with concurrent `Write` + `Blit` + `DrainReplies`.
- **Native `ultraviolet` input tests (`vt/input_test.go`):**
  - Covers `uv.KeyPressEvent` and `uv.KeyReleaseEvent` across Kitty keyboard flags `1`, `2` (press/repeat/release), `4` (`ShiftedCode` & `BaseCode`), `8` (all-keys CSI-u), `16` (associated text), main/alt stack push/pop, `modifyOtherKeys` levels `0..2`, `DECCKM` (`?1h`), `DECNKM` (`?66h`), mouse tracking `9/1000/1002/1003` × encodings `X10/1005/1006/1015/1016` + `?1007h` alt-scroll, bracketed paste `\x1b[201~` escape-injection stripping, and `?1004h` focus events.
- **Blitter, link & search tests (`vt/blit_links_test.go`):**
  - Renders `PaneVT` directly into `uv.NewBuffer(w, h)` verifying cell fidelity, `U=1` `U+10EEEE` host-ID remapping without mutating internal cells, selection/search highlight overlays, inactive-pane dimming, cursor projection (hidden when scrolled up), and wide-CJK/emoji column accuracy on `OSC 8`, URL, and `file.go:42:7` link detection.
- **Kitty graphics & `shm` tests (`vt/kitty_gfx_test.go`):**
  - Verifies `U=1` virtual placements, direct `a=T`/`a=p` placements + scroll shifting, chunked `m=1..m=0` uploads + base64 validation, `d=i`/`d=I`/`d=a` deletes, `RehydrateHostGraphics`, disabled-graphics quiet consumption, and UID-confined `t=s` shared-memory validation/cleanup.
- **Full workspace gate:**
  - `mise exec -- task check` (`fmt:check`, `layout:check` including `./vt` import DAG + `<= 800` LOC cap, `go vet`, `golangci-lint`, `gosec`/`bidichk`, `govulncheck`, `go test -race -shuffle=on -cover ./...`, and Linux/macOS cross-builds) exits `0`.
