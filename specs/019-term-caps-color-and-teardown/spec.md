# Spec `019`: Non-`?2027` Re-Anchor Color Profile & Early-Exit `?2027` Teardown (`gh#25`)

> **Status:** Proposed  
> **GitHub Issue:** [`jmmaranan/ship#25`](https://github.com/jmmaranan/ship/issues/25)  
> **Follow-up to:** `#22` (`tui/term_caps.go`)

---

## 1. Problem Statement

Two minor edge cases remain from `#22` (`tui/term_caps.go`):

1. **Color profile on re-anchored rows:** `appendReanchoredRow` emits `uv.StyleDiff(&prevStyle, &c.Style)` and `writeOSCLink(buf, c.Link)` directly without downsampling styles or links to the outer terminal's `colorprofile.Profile`. On a non-`?2027` host limited to 256 colors (`ANSI256`), 16 colors (`ANSI`), `Ascii`, or `NoTTY`, re-anchored rows containing drift-prone emoji could emit 24-bit truecolor SGR sequences (`38;2;...` / `48;2;...`) instead of downsampled sequences matching `uv.TerminalRenderer`.
2. **Early exit before `?2027$p` reply:** Today `startupModeSequences` eagerly writes `\x1b[?2027$p\x1b[?2027h`. If **ship** exits before the terminal's DECRPM reply arrives, `outerCaps.graphemeReported` is still `false`, so `teardownMode2027()` returns `""` and leaves `?2027` enabled on a terminal that started with `?2027` off. Conversely, blindly resetting `\x1b[?2027l` on unanswered teardown would turn off `?2027` on terminals that start with it enabled by default (Ghostty, foot).

---

## 2. Design

### 2.1 Outer Color Profile Downsampling in `appendReanchoredRow`
- Promote `github.com/charmbracelet/colorprofile` (already an indirect dependency of `ultraviolet` in `go.mod`) to a direct import via `go mod tidy` (zero new transitive dependencies).
- Define a package-private optional interface:
  ```go
  type colorProfileProvider interface {
      ColorProfile() colorprofile.Profile
  }
  ```
  (Leaving the public 5-method `TerminalBackend` interface unchanged.)
- In `defaultTerminalBackend()` (`tui/app.go`):
  - Obtain the `uv.Console` via `uv.ControllingConsole()` (falling back to `uv.DefaultConsole()`), compute `profile := colorprofile.Detect(con.Writer(), con.Environ())`, construct `uv.NewTerminal(con, nil)` (matching `uv.Terminal`'s own internal `NewTerminalScreen(con.Writer(), con.Environ())` profile byte-for-byte), and return `profile` from `uvTerminalBackend.ColorProfile()`.
- Store `colorProfile colorprofile.Profile` (plus `colorProfileSet bool`) on `outerCaps` (`tui/term_caps.go`), initialized in `tui.New` from `backend.(colorProfileProvider)` when implemented, defaulting to `colorprofile.TrueColor` for custom test backends that omit `colorProfileProvider`.
- In `appendReanchoredRow`:
  - Resolve `profile := oc.effectiveColorProfile()` (defaults to `colorprofile.TrueColor` when unset).
  - For each cell, convert style and link identically to `uv.TerminalRenderer`:
    ```go
    curStyle := uv.ConvertStyle(c.Style, profile)
    curLink := uv.ConvertLink(c.Link, profile)
    ```
  - Emit `uv.StyleDiff(&prevStyle, &curStyle)` and `writeOSCLink(buf, curLink)` using the converted values. Under `colorprofile.NoTTY`, omit `ansi.ResetStyle` as well so re-anchored rows emit zero SGR and zero OSC 8 sequences, matching `uv.TerminalRenderer`.

### 2.2 Reactive `?2027h` Enablement (Eliminating Early-Exit Teardown Drift)
- Remove eager `\x1b[?2027h` from `startupModeSequences`:
  ```go
  const startupModeSequences = "\x1b[?1016$p\x1b[?2027$p\x1b[?1004h\x1b[16t"
  ```
- Track `graphemeEnabledByUs bool` on `outerCaps`:
  - **`ModeSet` / `ModePermanentlySet` (Ghostty, foot, Kitty):** Host already has `?2027` enabled. `ship` emits neither `\x1b[?2027h` nor `\x1b[?2027l`.
  - **`ModeReset` (terminal supports `?2027`, started OFF):** `handleModeReport` returns `enableGrapheme = true` (setting `oc.graphemeEnabledByUs = true` once). `outerCompositor.handleModeReport` writes `\x1b[?2027h`, flushes, calls `c.scr.Resize(c.width, c.height)` to invalidate the renderer buffer, and marks `c.justResized = true` / `c.uiDirty = true` so any frame-0 emoji cells repaint cleanly under `?2027h`. On teardown, `teardownMode2027()` returns `"\x1b[?2027l"` because `oc.graphemeEnabledByUs` is `true`.
  - **`ModeNotRecognized` / `ModePermanentlyReset` (Alacritty):** `ship` never emits `\x1b[?2027h` or `\x1b[?2027l`; enables non-`?2027` row re-anchoring.
  - **Early exit / unanswered `?2027$p`:** Because `ship` never eagerly wrote `\x1b[?2027h`, `oc.graphemeEnabledByUs` is `false` and `teardownMode2027()` returns `""`. Every host terminal (whether `?2027` started ON, OFF, or unsupported) exits with its original `?2027` state 100% preserved.

### 2.3 Architecture & AST Constraints
- `tui.App` (`60/60m`) and `outerCompositor` (`65/65m`) are at AST cap: add **0** new methods or fields to `App` or `outerCompositor`.
- Add new fields/methods strictly on `outerCaps` (`5/29f`, `6/65m`) and `uvTerminalBackend`.

---

## 3. Acceptance Criteria

1. On a non-`?2027` host with `colorprofile.ANSI256`, re-anchored rows containing truecolor cells emit 256-color SGR (`38;5;...` / `48;5;...`) and **zero** 24-bit truecolor SGR (`38;2;...` / `48;2;...`).
2. On `colorprofile.ANSI`, `colorprofile.Ascii`, and `colorprofile.NoTTY`, re-anchored rows downsample styles/links identically to `uv.ConvertStyle` / `uv.ConvertLink` (no 24-bit/256-color SGR on `ANSI`/`Ascii`; no SGR or OSC 8 on `NoTTY`).
3. On `colorprofile.TrueColor`, existing non-`?2027` re-anchoring behavior and `TestNonGraphemeHost*` remain 100% unchanged.
4. `startupModeSequences` emits `\x1b[?1016$p` and `\x1b[?2027$p` without eager `\x1b[?2027h`.
5. Receiving `ModeReset` for `?2027` emits `\x1b[?2027h` at runtime and `\x1b[?2027l` on teardown; receiving `ModeSet` (Ghostty/foot), `ModeNotRecognized` (Alacritty), `ModePermanentlyReset`, or exiting before any reply emits neither `\x1b[?2027h` nor `\x1b[?2027l`.
