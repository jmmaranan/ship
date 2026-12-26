# Implementation Plan — `004-vt-engine` (`vt/` Virtual Terminal Engine)

## Goal

Implement the `vt/` multiplexer virtual-terminal subpackage on **`charm.land/cvt v1.1.0`**, **`github.com/charmbracelet/ultraviolet`**, and **`github.com/charmbracelet/x/ansi`** per [spec.md](file:///home/jmmaranan/workspace/ship/specs/004-vt-engine/spec.md) ([architecture diagram](file:///home/jmmaranan/workspace/ship/specs/004-vt-engine/diagram.html), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md)).

> [!IMPORTANT]
> **Guardrails:** `vt/` must have **zero** `tcell`, `go-runewidth`, or `rivo/uniseg` imports, and **zero** sideways imports of `hc/` or `mock/` (mechanically enforced by `task layout:check`). Human input (`EncodeKey`, `EncodeMouse`, `EncodePaste`, `EncodeFocus`) must never write into `emu.InputPipe()`, keeping `DrainReplies` exclusively reserved for automatic query replies (`FrameAutomaticInput`, wire kind `6`). Every `.go` file must stay `<= 800` LOC and pass strict `.golangci.yml` complexity limits (`gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`, `funlen`), and **no Git commit** will be created until `t9v` stamps **FINAL LGTM** and the Commander gives the thumbs-up.

---

## File & Dependency Topology

```mermaid
flowchart LR
  subgraph Root["Root Domain (package ship)"]
    TERM["terminal.go (Display)"]
    CFG["config.go (Palette, Config)"]
  end

  subgraph Charm["External Charm & Sys Deps"]
    CVT["charm.land/cvt v1.1.0"]
    UV["charmbracelet/ultraviolet"]
    ANSI["charmbracelet/x/ansi v0.12.1"]
    SYS["golang.org/x/sys/unix (darwin)"]
  end

  subgraph VT["vt/ Subpackage (<= 800 LOC per file)"]
    PANE["vt/pane.go (~360 LOC)"]
    FRZ["vt/freeze.go (~260 LOC)"]
    REP["vt/rep.go (~230 LOC)"]
    MOD["vt/modes.go (~240 LOC)"]
    INP["vt/input.go (~380 LOC)"]
    BLIT["vt/blit.go (~340 LOC)"]
    LNK["vt/links.go (~350 LOC)"]
    KDIA["vt/kitty_diacritics.go (~115 LOC)"]
    KGFX["vt/kitty_gfx.go (~460 LOC)"]
    KAPC["vt/kitty_apc.go (~480 LOC)"]
    KSHM["vt/kitty_shm_{common,linux,darwin,other}.go (~450 LOC)"]
  end

  PANE --> CVT
  PANE --> TERM
  PANE --> CFG
  PANE --> FRZ
  PANE --> REP
  PANE --> MOD
  INP --> MOD
  INP --> UV
  BLIT --> PANE
  BLIT --> UV
  BLIT --> KDIA
  LNK --> BLIT
  LNK --> ANSI
  KGFX --> KDIA
  KAPC --> KGFX
  KAPC --> KSHM
  KSHM --> SYS
```

| File | Est. LOC | Responsibility | Allowed Non-Stdlib Imports |
| :--- | ---: | :--- | :--- |
| `go.mod` / `go.sum` | ~28 | Add `charm.land/cvt v1.1.0`, `ultraviolet v0.0.0-20261216112014-4a8c41abade1`, `x/ansi v0.12.1`, `x/sys v0.51.0` | — |
| `taskfile.yaml` | ~195 | Extend `layout:check` to enforce `./vt` allowed import DAG across Linux & `darwin/arm64` | — |
| `vt/pane.go` | ~360 | `Options`, `PaneVT`, `New`, `DisplayFromPalette`, `ApplyPalette`/`ApplyDisplay`, `DrainReplies`, chunked `Write` + `\x18\x1b[!p` replacement-paint bracket, scroll-preserving `Resize`, `Close` | `ship`, `cvt`, `uv` |
| `vt/freeze.go` | ~260 | `FreezeViewport`, `FreezeForResize`, `FreezeForPendingResize`, `BeginAttachHold`, Ink/React post-resize collapse detection, `FlushSync`, `UnfreezeViewport` | `cvt`, `uv` |
| `vt/rep.go` | ~230 | Streaming zero-alloc-fast-path `CSI Pn b` (`REP`) multi-byte UTF-8 single-rune expander & reset/multi-rune sanitizer | `x/ansi` |
| `vt/modes.go` | ~240 | Lock-free atomic input-mode mirror (`cvt.Callbacks` + Kitty keyboard main/alt stacks, `modifyOtherKeys`, `RIS`/`DECSTR` resets) | `cvt`, `x/ansi` |
| `vt/input.go` | ~380 | Pure-`[]byte` `EncodeKey(uv.KeyEvent)` (Kitty flags `1\|2\|4\|8\|16`, `modifyOtherKeys`, `DECCKM`/`DECNKM`/`DECBKM`), `EncodeMouse(uv.MouseEvent, col, row)` (`X10`/`1005`/`1006`/`1015`/`1016` + `?1007h`), `\x1b[201~`-sanitized `EncodePaste`, `EncodeFocus` | `uv`, `x/ansi` |
| `vt/blit.go` | ~340 | `ViewportView`, single-`RLock` `Blit(uv.Screen, uv.Rectangle, BlitOptions) CursorState` (`U=1` `HostID` cell remap, selection/search/dim overlays), scroll/selection controls, `LineText`/`TailLines`/`DumpPlainText` | `cvt`, `uv`, `x/ansi` |
| `vt/links.go` | ~350 | `LinksOnRow`, `LinkAt`, `ScanLineLinks` (OSC 8, URLs, `file:line[:col]` via `ansi.FirstGraphemeCluster`), `WordBoundsAt`/`LineBoundsAt`, generation-cached `Search`/`FindRowMatches` | `uv`, `x/ansi` |
| `vt/kitty_diacritics.go` | ~115 | `KittyPlaceholderRune` (`U+10EEEE`), `IsKittyPlaceholder`, 297-entry sorted `KittyDiacritics` table & zero-alloc placeholder encoder/decoder | — |
| `vt/kitty_gfx.go` | ~460 | `GraphicsSink`, `HostGraphicBatch`, `GraphicsSnapshot`, `DirectPlacement`, `SetGraphicsConfig`/`ShmEnabled`/`ReplyHandler`, scroll-region shifting/clipping, `RehydrateHostGraphics`, host APC builders | `cvt` |
| `vt/kitty_apc.go` | ~480 | `APC G` control header parser, `m=1..m=0` base64 staging & LUT validation, PNG `IHDR`/cell geometry math, and `a=q`/`a=t`/`a=T`/`a=p`/`a=f`/`a=d` handlers | `x/ansi` |
| `vt/kitty_shm_common.go` | ~75 | POSIX shm basename validator (`[A-Za-z0-9._-]`), base64 decoder, 24-byte PNG `IHDR` parser | — |
| `vt/kitty_shm_linux.go` | ~150 | `os.OpenRoot("/dev/shm")` + `O_RDONLY\|O_NONBLOCK\|O_NOFOLLOW` + UID-verified regular-file `t=s` validation, PNG peek, dropped-shm unlink, capability probe | — |
| `vt/kitty_shm_darwin.go` | ~195 | `darwin && (arm64 \|\| amd64)` `libSystem` `shm_open`/`shm_unlink` + `fstat` UID check + read-only `mmap` PNG peek within 31-byte `PSHMNAMLEN` | `x/sys/unix` |
| `vt/kitty_shm_other.go` | ~30 | Fallback stub on non-Linux/macOS platforms | — |
| `vt/pane_test.go` | ~450 | `DrainReplies` vs human input isolation, reflow + `ScrollOffset` retention, post-resize collapse freeze guard, replacement-paint chunks, `REP` UTF-8 box drawing, `OSC 10/11/12`, race-clean `Close()` | `ship`, `uv`, `vt` |
| `vt/input_test.go` | ~380 | `uv.KeyPressEvent` & `uv.KeyReleaseEvent` across Kitty flags `1\|2\|4\|8\|16`, `modifyOtherKeys`, `DECCKM`/`DECNKM`, all mouse modes/encodings + alt-scroll, paste escape stripping, focus | `uv`, `vt` |
| `vt/blit_links_test.go` | ~360 | `Blit` into `uv.NewBuffer`, `U=1` `HostID` remap without cell mutation, selection/search/dim overlays, cursor projection, wide-grapheme OSC 8 / URL / `file:line:col` accuracy | `uv`, `vt` |
| `vt/kitty_gfx_test.go` | ~460 | `U=1` virtual placements, direct `a=p` placements + scroll clipping, chunked `m=1..m=0`, `d=i`/`d=I`/`d=a` deletes, `RehydrateHostGraphics`, disabled-mode quiet drop, UID-confined `t=s` shm tests | `uv`, `vt` |

---

## Implementation Steps

### Step 0 — Pin Charm Dependencies & Extend `task layout:check` (`go.mod`, `taskfile.yaml`)
- Add `charm.land/cvt v1.1.0`, `github.com/charmbracelet/ultraviolet v0.0.0-20261216112014-4a8c41abade1`, `github.com/charmbracelet/x/ansi v0.12.1`, and `golang.org/x/sys v0.51.0` to `go.mod` / `go.sum` (`go mod tidy` + `go mod verify`).
- Update `task layout:check` in `taskfile.yaml` to verify `./vt` (on both default Linux and `GOOS=darwin GOARCH=arm64`) imports only stdlib, `github.com/jmmaranan/ship`, `charm.land/cvt`, `github.com/charmbracelet/ultraviolet*`, `github.com/charmbracelet/x/ansi*`, and `golang.org/x/sys/unix` (never `hc`, `mock`, `tcell`, `go-runewidth`, or `rivo/uniseg`).

### Step 1 — Core `PaneVT`, `REP` Filter & Freeze Guard (`vt/pane.go`, `vt/rep.go`, `vt/freeze.go`)
- Implement `PaneVT` over `cvt.NewSafeEmulator(cols, rows)`:
  - Configure scrollback size (`Options.ScrollbackLines`, default `10000`), cell pixel size (`DefaultCellPxW = 8`, `DefaultCellPxH = 16`), and default Fg/Bg/Cursor colors from `Options.Palette` / `Options.Display` (`DisplayFromPalette`, `ApplyPalette`, `ApplyDisplay`).
  - Wire `cvt.Callbacks` (`Title`, `WorkingDirectory`, `Bell`, `AltScreen`, `EnableMode`, `DisableMode`) and `emu.RegisterApcHandler`.
  - Implement single-goroutine `DrainReplies(onReply)` reading `emu.Read` and race-free idempotent `Close()` waiting on `<-p.drainDone` and freeing owned graphics/scrollback/freeze slices.
  - Implement `Write` / `WriteSyncStatus`: strip `\x1b[?9001h|l`, bracket `herdr-core` `\x18\x1b[!p ... \x1b[?9001h|l` replacement paints across chunks (`4 MiB` cap), chunk writes on `16 KiB` UTF-8/CSI/APC-safe boundaries, pass through `repFilter` (`vt/rep.go`), and update `contentGen` / `renderGen`.
  - Implement scroll-offset-preserving `Resize` and `ResizeWithFreeze`.
- Implement `vt/freeze.go`: `FreezeViewport`, `FreezeForResize`, `FreezeForPendingResize`, `BeginAttachHold`, dense-to-tiny Ink/React post-resize collapse detection (`postResizeWindow = 1500ms`, `pendingResizeMaxWait = 250ms`), `FlushSync`, and `UnfreezeViewport`.

### Step 2 — Atomic Input Mode Mirror & Native `ultraviolet` Encoders (`vt/modes.go`, `vt/input.go`)
- Implement `vt/modes.go`: pack active DEC modes (`?1h` `DECCKM`, `?66h` `DECNKM`, `?67h` `DECBKM`, mouse track `9/1000/1002/1003`, mouse enc `1005/1006/1015/1016`, `?1007h` alt-scroll, `?1004h` focus, `?2004h` bracketed paste, `?2031h` color-scheme, `?2048h` in-band resize) plus per-screen Kitty keyboard flag stacks (`CSI > / < / = u`) and `modifyOtherKeys` (`CSI > 4 ; level m`) into lock-free atomics, resetting on `RIS` (`ESC c`) and `DECSTR` (`CSI ! p`) while leaving `cvt`'s own `CSI ? u` automatic reply handler intact.
- Implement `vt/input.go`:
  - `EncodeKey(ev uv.KeyEvent) []byte`: full Kitty keyboard protocol flags `1` (disambiguate), `2` (press/repeat/release event types), `4` (`ShiftedCode` & `BaseCode`), `8` (report all keys), and `16` (associated text codepoints), `xterm` `modifyOtherKeys`, `DECCKM`/`DECNKM`/`DECBKM`, and standard UTF-8 / `Alt+` / `Ctrl+` chords.
  - `EncodeMouse(ev uv.MouseEvent, paneCol, paneRow int) []byte`: `uv.MouseClickEvent`, `uv.MouseReleaseEvent`, `uv.MouseMotionEvent`, and `uv.MouseWheelEvent` across `1006` SGR, `1016` SGR-Pixel, `1015` URXVT, `1005` UTF-8, legacy `X10`, and `?1007h` alt-screen wheel-to-cursor translation.
  - `EncodePaste(text string) []byte`: sanitizes `\x1b[201~` (and escape breakouts when `?2004h` is set), wrapping in `\x1b[200~...\x1b[201~` when bracketed or normalizing `\r\n`/`\n` → `\r` when unbracketed.
  - `EncodeFocus(focused bool) []byte`: emits `\x1b[I` / `\x1b[O` iff `?1004h` is active.

### Step 3 — Single-`RLock` `uv.Screen` Blitter, Links & Search (`vt/blit.go`, `vt/links.go`)
- Implement `ViewportView`, `WithViewportRead`, and `Blit(dst uv.Screen, area uv.Rectangle, opts BlitOptions) CursorState` in `vt/blit.go`:
  - Projects frozen snapshot, scrolled main-screen view (`ScrollOffset() > 0`), or live `emu` screen onto `dst` in one read-locked pass.
  - Remaps Kitty `U=1` `U+10EEEE` placeholder cells to 24-bit outer `HostID`s via `GraphicsSnapshot` on a stack `uv.Cell` copy without mutating `emu`.
  - Applies selection inversion, search-match highlights (`ActiveMatch` vs passive `SearchMatches`), and `DimInactive` styling, returning `CursorState` in `dst` coordinates (`Visible = false` when scrolled up).
  - Implement scrollback/selection/text helpers (`ScrollBy`, `ScrollToBottom`, `EnsureRowVisible`, `SetSelection`, `ClearSelection`, `ExtractSelection`, `LineText`, `LiveScreenSnapshot`, `TailLines`, `DumpPlainText`).
- Implement `vt/links.go`: `LinksOnRow`, `LinkAt`, `ScanLineLinks` (OSC 8 priority over URLs and `file:line[:col]`, using `ansi.FirstGraphemeCluster(..., ansi.GraphemeWidth)` for cell column mapping), `WordBoundsAt`, `LineBoundsAt`, and `contentGen`-cached case-insensitive `Search` / `FindRowMatches` / `SearchMatchIndex` / `CountMatches`.

### Step 4 — Kitty Graphics Virtualizer & Confined POSIX `shm` (`vt/kitty_*.go`)
- Implement `vt/kitty_diacritics.go`: 297-entry diacritic lookup/binary-search and zero-alloc `U+10EEEE` cell formatter/decoder.
- Implement `vt/kitty_shm_{common,linux,darwin,other}.go`: UID-verified `os.OpenRoot("/dev/shm")` (`O_RDONLY|O_NONBLOCK|O_NOFOLLOW`) on Linux and `libSystem` `shm_open` + `mmap` PNG `IHDR` peek (`<= 30`-char basename) on macOS, plus `CleanupDroppedShm` and `CreateLocalShmProbe`.
- Implement `vt/kitty_gfx.go` and `vt/kitty_apc.go`:
  - Custom `APC G` handler replacing `cvt`'s heap PNG decoder: quiet drop when `KittyGraphics == false`, 24-bit `HostID` allocation via `GraphicsSink`, `m=1..m=0` chunked staging (`8 MiB` cap), `U=1` `GraphicsSnapshot` updates, direct `a=T`/`a=p` placement tracking + scroll-region shifting/clearing, `a=f` animation frame forwarding, `d=i`/`d=I`/`d=a` scoped deletes, `RehydrateHostGraphics`, and `SetGraphicsReplyHandler` responses.

### Step 5 — Comprehensive Unit, Race & Cross-OS Test Suites (`vt/*_test.go`)
- **`vt/pane_test.go`:** `DrainReplies` vs human input separation, primary-screen reflow preserving `ScrollOffset`, Ink/React post-resize collapse hold & release, replacement-paint chunk splitting, `REP` UTF-8 box drawing (`0` allocs on plain ASCII/UTF-8 fast path), `OSC 10/11/12` palette/display replies, and concurrent `Write` + `Blit` + `Resize` + `Close` under `-race`.
- **`vt/input_test.go`:** Table-driven tests across all 5 Kitty keyboard flags (including `KeyReleaseEvent`, `IsRepeat`, `ShiftedCode`, `BaseCode`), main/alt stack push/pop, `modifyOtherKeys`, `DECCKM`/`DECNKM`, all mouse tracking × encoding combinations, `\x1b[201~` paste-injection defense, and focus events.
- **`vt/blit_links_test.go`:** Offscreen `uv.NewBuffer` blitting, `U=1` `HostID` remapping, selection/search/dimming overlays, cursor visibility when scrolled, wide CJK/emoji link column bounds, word/line selection bounds, and cached search invalidation.
- **`vt/kitty_gfx_test.go`:** `U=1` virtual placements, direct `a=p` placements + scroll clipping, multi-chunk `m=1..m=0` uploads, deletes, `RehydrateHostGraphics`, disabled-graphics no-op, and confined `/dev/shm` `t=s` validation (including symlink/wrong-UID/path-traversal rejection).

### Step 6 (Optional / Deviation Sync) — Reconcile Specs & Schematic
- Sync [spec.md](file:///home/jmmaranan/workspace/ship/specs/004-vt-engine/spec.md), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md), `plans/004-vt-engine/plan.md`, and [diagram.html](file:///home/jmmaranan/workspace/ship/specs/004-vt-engine/diagram.html) if any signature or invariant is refined during implementation or `t9v` peer review.

---

## Verification Gate

All checks run via `taskfile.yaml` (with `HC_SESSION` isolated from `default`) and must exit `0`:

```sh
mise exec -- task check
```
