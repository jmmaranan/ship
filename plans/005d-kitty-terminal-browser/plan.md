# Plan: Kitty Graphics Protocol & `terminal-browser` Support (`005d-kitty-terminal-browser`)

**Status:** APPROVED (Commander calls: Option A zero-copy Linux `/dev/shm` hard-link; Phases 1 + 2 + 3 + E2E; Phase 4 deferred to `007-control-and-cli`).

## Context & Empirical Baseline

Recon against `ship` v2 (`HEAD 41bc305`) running inside headless Sway + real Ghostty with `terminal-browser 0.19.0` (isolated `XDG_*` + local HTML page) confirmed that `ship2`'s startup Kitty `t=d` (`i=16777214`) and `t=s` (`i=16777215`) probes succeed, but rendered browser pages are unreadable due to three P0 defects, followed by P1 flickering/CPU/multi-viewer SHM contention and P2 input/occlusion gaps.

### Observed `terminal-browser 0.19.0` Wire Profile
- **Startup probes & modes:** `a=q,t=d,i=4207` + `DA1`; enables `?1049h`, `?25l`, `?1003h`, `?1006h`, `?1016h` (SGR-Pixel mouse), `?1004h`, `?2004h`, `?2048h`, `CSI >1u`, `CSI ?u`, `DECRQM` (`?1016$p`, `?5522$p`, `?2031$p`), `?2031h`; probes `a=q,t=s,f=32,i=299`; queries `OSC 10/11`, `OSC 4;0-15`, `CSI 16t`; switches keyboard to `CSI >27u`.
- **Frame stream:** Wrapped in `?2026h`..`?2026l` at 43–60 FPS; transmits `a=T`/`a=t` with `f=32,t=s,q=2` and unique `/dev/shm/px-*` names (larger shm backing objects than image byte size); places tiles via `a=p` with `X,Y` pixel offsets, `x,y,w,h` source crops, `z` up to ~7001, `C=1`, and **no `c=`/`r=`** (always natural 1:1 pixel size); holds up to **109 live tiles at 1440×900** and **163 live tiles at 4K scale 2**; deletes retired tiles with `d=i`/`d=I` and clears on exit with `d=A`.
- **Split integration:** Checks `HERDR_PANE_ID`, `TMUX`, `TERM_PROGRAM`; also supports a JSON-line host socket via `TERMINAL_BROWSER_TERMINAL_SOCKET`. Do **not** set `HERDR_PANE_ID` (that path edits `~/.config/herdr/config.toml`).

---

## Architecture & Guardrail Constraints

- **`arch_test.go` budgets:** `vt.PaneVT` is at `29/29` fields — keep all new VT graphics/cursor fields inside `vt.kittyGraphics` (never add fields to `PaneVT`). `tui.App` is at `13/29` fields / `50/60` counted methods — keep new compositor/graphics fields on `outerCompositor` and `hostGraphics`.
- **Linter budgets:** Every `.go` file `<= 800` LOC; `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`; `gosec` and `govulncheck` clean; Linux + macOS (`darwin/arm64`) cross-builds green.

---

## Phase 1 — Core Rendering & Font Zoom Correctness (P0-1, P0-2, P0-3)

### 1.1 Live Parser Cursor During DEC Mode 2026 (`P0-1`)
- Track `liveCur [2]uv.Position` on `vt.kittyGraphics` with `liveCursorLocked() uv.Position` on `PaneVT` (reads `emu.CursorPosition()` and syncs `liveCur[scr]` when `!isSyncActiveLocked()`, returns `liveCur[scr]` when `?2026h` is active).
- Wire `cvt.Callbacks.CursorPosition` to update `liveCur[activeScreenIdx(emu)]`.
- Resync `liveCur` on `ESC c` (zero both screens), `AltScreen(true)` (`liveCur[1] = uv.Position{}`, matching `cvt`'s `setAltScreenMode(true)` which clears and homes alt-screen to `(0,0)` for `?47h`/`?1047h`/`?1049h`), and `resizeLocked` (resync active screen after `emu.Resize`, clamp inactive screen).
- Switch all parser-time call sites (`kitty_apc.go`, `kitty_direct.go`, `chunk.go`, `sb_guard.go`) to `liveCursorLocked()`. Keep `freeze.go:projectLiveCursorLocked` on `emu.CursorPosition()`.

### 1.2 Real Cell Pixel Geometry & `Stream.SendFacts` Propagation (`P0-2`)
- Store `cellPxW, cellPxH uint32` on `outerCompositor` (initialized from `GetWinsize()` `Xpixel/Col`, `Ypixel/Row` when > 0, fallback `8, 16`).
- Emit `\x1b[16t` on startup (`App.Run`) and on every `handleWindowResize`.
- Handle `uv.CellSizeEvent` (and `uv.PixelSizeEvent` fallback) in `tui/input.go`: update `comp.cellPxW`/`cellPxH`, call `rt.vt.SetCellPixels(w, h)` AND `stream.SendFacts(envDisplay(&a.pal, w, h))` on every attached stream, clear `prevPlacements`, mark UI dirty.
- Replace hardcoded `8, 16` in `tui/pane_runtime.go` and `tui/actions_spawn.go`.

### 1.3 Natural-Size Placements & Pixel-Exact Clipping (`P0-3`)
- Add `Natural bool` to `vt.DirectPlacement` (`kp.cols == 0 && kp.rows == 0`).
- Include `kp.offsetX` / `kp.offsetY` in `resolvePlacementCells`.
- Omit `c=` and `r=` in `AppendHostDirectPutSeq` when `dp.Natural` is true.
- Pass `(cellPxW, cellPxH)` into `hostGraphics.computePlacementDiff` -> `clipDirectPlacement` and implement `clipNatural` for pixel-exact clipping against `inner` pixel bounds.

---

## Phase 2 — High-FPS Stability, Atomic Ordering & Zero-Copy Multi-Viewer SHM (P1-4, P1-5, P1-6, P1-7, P3-13)

### 2.1 Live-Placement-Aware Retention & 4K Tile Budgets (`P1-4`)
- Raise caps: `maxRetainedImages = 1024`, `maxDirectPlacements = 2048`, `maxRetainedBytes = 512 << 20`, `kittyBudgetBytes = 512 << 20`.
- Track real byte cost (`byteCost` on `retainedImage`: `info.Size` or `w*h*4` for `t=s`, `len(payload)` for `t=d`) so >8 MiB shm objects are accurately budgeted.
- Evict unplaced images ahead of placed images in both `vt` and `tui` LRU.

### 2.2 Sync-Aligned Flushing, Put-Before-Delete & Superseded Upload Cancellation (`P1-5`)
- Buffer `pendingBatches` in `PaneVT` while `?2026h` is active and flush atomically on `?2026l` / sync timeout / `Close` (while keeping `pendingReplies` immediate).
- Separate upload bytes (`preGfxBytes`, before `scr.Render()`) from image-free delete bytes (`delGfxBytes`, **after** `postPuts` inside the same outer `?2026h..l` `Flush()`). Direct placement deletes (`d=a`/`d=i`/positional/`z`) are diffed solely by `computePlacementDiff` (`preDeletes` before `Render`, `DirectPlacement.Gen` ensures same-`(hostID,placementID)` delete+re-put re-emits `a=p`); `U=1` virtual deletes emit into `preGfxBytes` to stay ordered before `a=p,U=1`.
- Coalesce/cancel pending uploads if deleted before flush to outer terminal.
- Assign stable per-placement synthetic IDs in `vt` when `PlacementID == 0`.

### 2.3 Zero-Copy SHM Fast Path (`P1-6`)
- Remove `readShmObject` + base64 backup encoding from `populateShmPayload` under `PaneVT.mu`.
- Rehydrate `t=s` images by inspecting/re-linking the existing shm object (skip silently if already unlinked).

### 2.4 Zero-Copy Per-Viewer Linux `/dev/shm` Hard-Links (`P1-7` Option A) & Dead-PID Sweep (`P3-13`)
- On Linux (`vt/kitty_shm_linux.go`): hard-link verified UID-owned regular `/dev/shm/<src>` -> `/dev/shm/ship-k-<pid>-<seq>` via `unix.Linkat` on `os.OpenRoot("/dev/shm")` dirfd (zero-copy, `O_NOFOLLOW`, no symlink following) and emit `ship-k-<pid>-<seq>` to our own outer terminal (which unlinks its own link on read).
- Track source `droppedShm` in a bounded coalesced grace queue (`~200ms` during live streaming so a 2nd local `ship2` viewer always has time to hard-link before source unlink; immediate flush on `d=A` and pane/app teardown). Unlink any unflushed/cancelled `ship-k-<ourpid>-*` immediately.
- On `darwin` / other platforms: keep direct `t=s` fallback so cross-builds stay clean.
- Add `SweepDeadShmFiles()` on startup to unlink UID-owned `/dev/shm/ship-shm-probe-<pid>-*` and `/dev/shm/ship-k-<pid>-*` whose PID returns `ESRCH`, and `CleanupOwnHostShm()` in `outerCompositor.teardown()` after `backend.Stop()`.

---

## Phase 3 — Pixel-Accurate Mouse, Occlusion & Protocol Hardening (P2-8, P2-11, P3-12)

### 3.1 Sub-Cell `?1016h` SGR-Pixel Mouse, Horizontal Wheel & Prefix Release Suppression (`P2-8`, `P3-12`)
- Expose `MousePixelEnabled() bool` on `vt.PaneVT`.
- Dynamically enable `uv.MouseEncodingSGRPixel` on outer terminal when active pane has `?1016h` (and `cfg.Mouse` is true); convert outer pixel `(X, Y)` to cell coords for `HitMap`/chrome and forward exact sub-cell pane-local pixels `(px - inner.Min.X*cellPxW, py - inner.Min.Y*cellPxH)` via `PaneVT.EncodeMousePixel(ev, panePxX, panePxY)` (cell-center fallback when outer pixel mode is off).
- Forward `uv.MouseWheelLeft` and `uv.MouseWheelRight` in `tui/input.go:handleMouseWheel`.
- Track prefix chord key in `inputState` and swallow its matching `KeyReleaseEvent`.

### 3.2 Non-Destructive Modal/Toast Occlusion (`P2-11`)
- Keep toasts off pane inner rects where possible, and subtract occluders geometrically (splitting partially occluded direct placements into up to 4 clipped strips with deterministic sub-placement IDs) instead of dropping the whole browser viewport on a 1-cell overlap.

### 3.3 Kitty Protocol Completeness (`P3-12`)
- Parse and forward `S=` (size) and `O=` (offset) on `t=s` and `t=t`.
- Support local-only `t=t` (temporary file under `os.TempDir()` containing `tty-graphics-protocol`, UID-owned regular file, `O_NOFOLLOW`, unlinked after use); keep `t=f` rejected with `ENOTSUP`.
- Abort stale interrupted chunked upload in `handleChunk` when a non-continuation command arrives.
- Fix `d=I,i=<id>,p=<pid>` to free the image only when no placements remain.
- Fix `U=1` virtual placeholder remap (3rd diacritic MSB + `ansi.BasicColor`, preserve `x/y/w/h/X/Y/z`, protect `Fg` from `DimInactive`/selection/search overlays).

---

## Phase 4 (Deferred to `007-control-and-cli`)

- `TERMINAL_BROWSER_TERMINAL_SOCKET` JSON-line host integration (`hello`, `getCurrentPane`, `split`, `listPanes`, `neighbor`, `sendText`, `pasteKey`, `focusPane`) for native `terminal-browser open <url> --split ...` — recorded as pending in `specs/README.md` under `007-control-and-cli`.

---

## Verification

- Unit + race + architecture + lint + security + cross-build gate (`mise exec -- task build && mise exec -- task check`).
- Real Ghostty + headless Sway + isolated `terminal-browser 0.19.0` E2E (`cmd/ship/e2e_terminal_browser_test.go`, `//go:build e2e`) covering initial render, click/type/scroll, resize, font zoom, two-viewer simultaneous rendering, and 0 leaked `/dev/shm/px-*` or `ship-*` on teardown (`mise exec -- task test:e2e`).
- Independent adversarial review and `LGTM` by `t9v` before committing.
