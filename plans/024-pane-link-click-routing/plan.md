# Plan `024`: `Ctrl+Click` URL & Smart File-Path Opener (`gh#39`)

## Objective

Implement `specs/024-pane-link-click-routing/spec.md` (`jmmaranan/ship#39`) cleanly within all AST, LOC, security, and cross-platform guardrails.

## Guardrails

- **0** new fields/methods on `tui.App` (`60/60m`), `outerCompositor` (`65/65m`), `panelState` (`65/65m`), and `vt.PaneVT` (`29/29f, 155/155m`).
- **0** new fields on `fileViewerState` (`28/29f`) — place `pendingLine int` on `viewerCache` (`16/29f`).
- Strict `http`/`https` scheme allowlist in `preview.BuildOpenURLCommand`; zero shell interpolation; unit tests NEVER spawn real browsers or `xdg-open` (injectable opener hook).
- Keep `tui/viewer.go` (`795/800`) and `tui/input_mouse.go` (`303/800`) strictly `<= 800` LOC.

## File Plan

- `preview/opener.go` & `preview/preview_test.go`:
  - Add `BuildOpenURLCommand(rawURL string) (name string, args []string, err error)` enforcing `http`/`https` + non-empty `Host` + no control/NUL/leading-`-` characters (`open -- <url>` on macOS, `xdg-open` / `gio open --` on Linux).
  - Unit tests covering valid `http`/`https` URLs and rejecting `javascript:`, `file:`, `data:`, `ssh:`, control bytes, empty host, and `-flag`.
- `vt/links.go` & `vt/blit_links_test.go`:
  - Add `LinkFilePath` constant to `LinkKind`.
  - Extend `LinkAt(absRow, col)` (keeping `PaneVT` at `155/155m`) to join contiguous soft-wrapped rows around `absRow` (bounded `<= 16` rows) for OSC 8 links, inline URLs, `LinkFileLine` (`:line[:col]` and `#L<line>(-L<end>)?`), and `LinkFilePath` (paths with `/`, `./`, `../`, `~/`, or bare `name.ext`), preserving `LinkOSC8 > LinkURL > LinkFileLine > LinkFilePath` precedence.
  - Add unit tests for soft-wrapped URLs across 2–3 rows, soft-wrapped OSC 8 links, `file://...#L10-L20`, relative/absolute/tilde file paths, and trailing punctuation trimming.
- `tui/pane_links.go` *(new)*:
  - Pure `isPaneLinkClick(m uv.Mouse) bool` (`Ctrl+Left` across Linux and macOS; ignores CapsLock/NumLock; rejects Alt/Shift/Super).
  - Pure `parseLinkTarget(link vt.DetectedLink)` classifying `http`/`https` URL, `file://` URI (with `#L<line>`), unsupported scheme, or raw file path + optional `:line` / `#L<line>`.
  - Pure `tryOpenPaneLink(rt *paneRuntime, absRow, col int) bool` (takes `*paneRuntime`, NEVER `*App`, keeping `tui.App` at `60/60m`!):
    - Queries `rt.vt.LinkAt(absRow, col)`.
    - For `http`/`https`: calls `openPaneURL(rt, url)` (async `spawnBG` via `preview.BuildOpenURLCommand`, or `viewer.openExternalFn` test hook).
    - For unsupported OSC 8 schemes: shows toast `"Unsupported link scheme"` and returns `true`.
    - For file targets: refuses local fs probe on remote panes (`machine != ""`, shows toast, returns `true`); on local panes resolves relative to pane `cwd` (expanding `~/`), checks `os.Stat` (returning `false` if missing so non-existent dotted tokens fall through cleanly!), evaluates symlinks for workspace containment (`filepath.Rel`), and either:
      - **Inside `cwd` (regular file):** opens `FILES` drawer, expands ancestors / refreshes reveal, opens `FILE VIEWER` on `(cwd, rel)` with `pendingLine = line`!
      - **Outside `cwd` (or directory):** opens via `preview.BuildOpenExternalCommand` (`spawnBG` / `openExternalFn` hook).
- `tui/input_mouse.go` & `tui/input.go`:
  - Add `swallowLinkRelease bool` to `inputState` (`17/29f`).
  - In `handleMouseClick`: when `paneAddr != "" && isPaneLinkClick(m, runtime.GOOS)`, invoke `tryOpenPaneLink(a, rt, absRow, col)` BEFORE `MouseTrackingEnabled()` forwarding and BEFORE `beginMouseSelection`; if handled, set `in.swallowLinkRelease = true`, mark dirty, and return.
  - In `handleMouseRelease`: swallow paired left-button release when `in.swallowLinkRelease` is true; clear on `BlurEvent`.
- `tui/viewer.go`:
  - Add `pendingLine int` to `viewerCache` (`17/29f`) and apply line jump (setting `v.cursor` and `v.scroll` to `pendingLine - 1` clamped to total lines, clearing `pendingLine = 0`) when content finishes loading in `applyLoadedContent` (and immediately if reopening same already-loaded file!).
- `tui/pane_links_test.go` *(new)*:
  - Test `isPaneLinkClick` matrix (`Ctrl+Left` vs `Super` vs plain vs `Alt`/`Shift`/`CapsLock`).
  - Test `Ctrl+Click` on inline & OSC 8 `http`/`https` URLs (including soft-wrapped URLs), verifying opener hook called and zero mouse press/release forwarded to child PTY.
  - Test unsafe schemes (`javascript:`, `data:`) refused with toast and zero opener calls.
  - Test workspace-relative (`specs/a.md`, `./sub/b.go:42`), workspace-local `file://...#L15-L20`, and absolute-inside-`cwd` paths open `FILES` + `FILE VIEWER` at the target line.
  - Test external absolute & `~/...` paths outside `cwd` (and directories) invoke OS external opener hook.
  - Test non-existent dotted tokens (`v0.1.0`) fall through to normal click/selection, and plain clicks never open links.
  - Test remote panes open `http`/`https` URLs locally but never probe local disk for file paths.
- Docs sync: `specs/tui/input-and-mouse.md`, `specs/004-vt-engine/spec.md`, `specs/README.md`.

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`
