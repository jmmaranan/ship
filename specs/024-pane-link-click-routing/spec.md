# Spec `024`: `Ctrl+Click` URL & Smart File-Path Opener (`gh#39`)

> **Status:** Proposed  
> **GitHub Issue:** [`jmmaranan/ship#39`](https://github.com/jmmaranan/ship/issues/39)

---

## 1. Problem Statement

When an agent or command prints an `http(s)://` URL, an OSC 8 hyperlink (`file://` or `https://`), or a file path inside a **ship** pane, clicking it does not open the target: **ship** enables outer mouse tracking (`?1002h`), so clicks are intercepted for focus/selection/passthrough rather than handled by the host terminal, and host-terminal native URL detection breaks whenever a URL wraps across a split pane's `│` border. Engineers want **Ctrl+Click** on pane links to:
1. Open `http://`/`https://` URLs in the default OS browser.
2. Open workspace-local file paths directly in **ship**'s `FILES` drawer + `FILE VIEWER` preview (jumping to `:line` / `#L<line>` when present).
3. Open external file paths (outside workspace `cwd`) with the OS default handler.

---

## 2. Trigger & Mouse Handling (`tui/input_mouse.go`)

- **Modifier check (`isPaneLinkClick(m uv.Mouse) bool`):**
  - Requires `m.Button == uv.MouseLeft`.
  - Strips lock modifiers (`ModCapsLock`, `ModNumLock`).
  - Matches `ModCtrl` (`Ctrl+Click`) with no `ModAlt`/`ModShift`/`ModSuper` across Linux and macOS. *(Note: standard SGR/X10 terminal mouse reporting encodes only Shift, Alt, and Ctrl—never `Super`/`Cmd`—so `Ctrl+Click` is the universal supported trigger across platforms.)*
- **Priority inside `handleMouseClick`:**
  - Clear `in.swallowLinkRelease = false` at the start of every left press (handles any lost release without breaking under focus loss).
  - When a left-click lands inside a terminal pane (`paneAddr != ""`) and `isPaneLinkClick(m)` is `true`:
    - Resolve the link at `(absRow, col)` **before** calling `focusOrMountTerminal(paneAddr)` (since focusing can resize/reflow the pane and shift row/col coordinates!).
    - **If a valid target is found:**
      - Focus the pane (or focus `FILE VIEWER` for workspace-local files), open the target per §4, set `in.swallowLinkRelease = true` (so neither intervening left-button motion nor the paired `MouseReleaseEvent` is forwarded to a mouse-tracking child TUI), and return **without** forwarding the click to `rt.vt.MouseTrackingEnabled()` or starting drag-selection.
    - **If NO valid link/existing path is found at that cell:**
      - Fall through cleanly to the normal pane click path (focus, mouse-tracking passthrough, or text selection).
- **Orphan motion & release guard:**
  - In `handleMouseMotion`: while `in.swallowLinkRelease` is true and left button is held, swallow the motion event (never forwarding an orphan drag to the child PTY).
  - In `handleMouseRelease`: if `in.swallowLinkRelease` is true and `m.Button == uv.MouseLeft`, clear `in.swallowLinkRelease = false` and return immediately. Do **not** clear `swallowLinkRelease` on `uv.BlurEvent` (since launching a browser steals window focus before the mouse button is released).

---

## 3. Link Detection & Soft-Wrap Joining (`vt/links.go`)

Keep `PaneVT` at its exact AST method budget (`155/155m`) by placing new/extended logic inside existing `LinkAt` / `LinksOnRow` and package-private helpers in `vt/links.go`:

1. **Soft-wrapped logical lines:**
   - When `LinkAt(absRow, col)` scans a row, gather the contiguous soft-wrapped logical line (`startRow .. endRow`) using the emulator's line-wrap continuity, capped by total joined bytes (`<= 8 KiB`). If the logical line exceeds the `8 KiB` cap, return **no link** rather than a truncated URL or path. *(Known limit: URLs broken by hard newlines `\r\n` inside full-screen TUI apps cannot be joined as plain text; explicit OSC 8 hyperlinks still work cleanly.)*
   - **OSC 8 links (`LinkOSC8`):** Join adjacent cells with identical `cell.Link.URL` across soft-wrap boundaries.
   - **Inline URLs (`LinkURL`):** Scan the joined logical line text for `https?://...`, trimming trailing punctuation `.,;:!?` and unbalanced closing `)`, `]`, and `}` so URLs wrapping across a narrow split pane's `│` border resolve cleanly to the complete URL. *(Known limit: trailing blank wrap-filler cells before a wrapped wide glyph are indistinguishable from a real trailing space at click time, so a URL ending 1 column before the pane edge followed by a space and wide text can occasionally join that following token.)*
2. **Inline file paths (`LinkFileLine` and new `LinkFilePath`):**
   - Preserve existing `LinkFileLine` (`path/to/file.ext:line[:col]`, plus `#L<line>(-L<end>)?` suffix support).
   - Add `LinkFilePath` for plain paths without `:line` (supporting common path characters including `@`, `+`, `[`, `]`, `(`, `)` such as `node_modules/@types/x.d.ts` and `app/[id]/page.tsx`):
     - Paths with directory separators or explicit roots: `./foo/bar.go`, `../notes.md`, `specs/tui/modal.md`, `/abs/path/file.pdf`, `~/Documents/note.md` (stripping surrounding quotes/backticks/brackets/trailing punctuation).
     - Bare filenames with extension: `README.md`, `go.mod`, `AGENTS.md` (matched conservatively and validated against disk in `tui` before intercepting, so non-existent dotted tokens like `v0.1.0` or `foo.bar` fall through cleanly!).
   - Precedence at `(absRow, col)`: `LinkOSC8` > `LinkURL` > `LinkFileLine` > `LinkFilePath`.

---

## 4. Target Resolution, Security & Smart Routing (`preview/opener.go`, `tui/pane_links.go`)

### 4.1 URL Opener (`preview.BuildOpenURLCommand`)
- Add `preview.BuildOpenURLCommand(rawURL string) (name string, args []string, err error)` in `preview/opener.go`:
  - Reject empty strings, C0/DEL/C1 control characters (`< 0x20`, `0x7f`, `0x80..0x9f`), Unicode bidi control characters (`U+202A..U+202E`, `U+2066..U+2069`, `U+200E`, `U+200F`, `U+061C`), or strings starting with `-`.
  - Parse via `net/url.Parse`: **strictly allow only `http` and `https`** schemes with non-empty `u.Hostname()` (rejecting `"http://:80"` as well as `javascript:`, `file:`, `data:`, `ssh:`, etc.).
  - Build detached OS command without shell interpolation:
    - macOS (`darwin`): `open -- <rawURL>`
    - Linux: `xdg-open <rawURL>` (fallback `gio open -- <rawURL>`).
- Launch detached via `cmd.Start()` + `go func() { _ = cmd.Wait() }()` (matching `fileViewerState.openExternal`, **never** blocking `finishRun` on `spawnBG` if `xdg-open` stays attached to the browser!), showing the real `u.Hostname()` in the toast (since OSC 8 display text can disguise the destination), and using an injectable test hook so unit tests never spawn real browsers.

### 4.2 `file://` OSC 8 Links & File-Path Parsing (`tui/pane_links.go`)
- If `LinkOSC8` target has scheme `http` or `https`: route to §4.1 URL opener.
- If `LinkOSC8` target has scheme `file`:
  - Parse with `net/url.Parse`, accept empty host, `"localhost"`, or the local machine's full/short hostname (reusing `localReportedCwd`'s host matching so GNU `ls --hyperlink` `file://<hostname>/path` works), decode path, and parse optional fragment `#L123` / `#L123-L145` into `line = 123`. Route to §4.3 file resolver.
- Any other OSC 8 scheme (e.g. `javascript:`, `mailto:`, `data:`, `ssh:`): refuse safely with an error toast (`"Unsupported link scheme"`), never passing untrusted schemes to `xdg-open` / `open`.
- For `LinkFileLine` / `LinkFilePath`: strip optional `:line[:col]` or `#L<line>(-L<end>)?` suffix into `(rawPath, line)`.

### 4.3 Local vs Remote & Workspace Containment (`tui/pane_links.go`)
- **Remote pane (`machine != ""`):** Never probe the local filesystem for remote pane file paths. For explicit `file://` OSC 8 links, show a clean toast (`"Cannot open remote file path locally"`) and consume the click; for plain-text `LinkFileLine`/`LinkFilePath` tokens on a remote pane, fall through cleanly to normal pane click handling so dotted tokens (`v0.1.0`) or remote vim `Ctrl+Click` are never swallowed. (`http`/`https` URLs still open locally!)
- **Local pane (`machine == ""`):**
  1. Determine pane `cwd`: `localReportedCwd(rt.vt.ReportedCwd())` falling back to `term.EffectiveCwd()`.
  2. Expand leading `~/` via `os.UserHomeDir()`.
  3. Resolve `absPath`: if `filepath.IsAbs(p)`, `filepath.Clean(p)`; else if `cwd != ""`, `filepath.Clean(filepath.Join(cwd, p))`.
  4. Perform `os.Stat` and `filepath.EvalSymlinks` with a short bounded timeout (e.g. `150ms` in a goroutine) so a path on a stalled network/FUSE mount never freezes the single-writer TUI loop. If missing/unreadable/timed out, treat as **no link** and fall through cleanly!
  5. **Workspace containment check:** Compare canonicalized `cwd` and `absPath` via `filepath.Rel(realCwd, realAbs)`.
     - **Inside workspace `cwd` AND regular file (`err == nil && rel != ".." && !strings.HasPrefix(rel, "../") && !filepath.IsAbs(rel) && !info.IsDir()`):**
       - On desktop (`!a.isMobile()`), open `FILES` drawer (`a.panels.drawerOpen = true`, `a.panels.filesFolded = false`) and reveal `rel` with a non-empty miss message (never mutating desktop `drawerOpen`/`filesFolded` preferences when on mobile!).
       - Open **`FILE VIEWER`** preview (`d.viewer.openPath(cwd, filepath.ToSlash(rel), true)`). Clear `pendingLine` in `loadPath` (tying any `pendingLine` to the load generation so opening another file cannot inherit a stale line number), and apply `pendingLine` in both normal and render-timeout paths of `applyLoadedContent`!
     - **Outside workspace `cwd` (or a directory):**
       - **Safety guard for untrusted terminal output:** If the external target (checked on both clicked and symlink-resolved paths, including directories such as `.app` bundles) is executable (`info.Mode()&0o111 != 0` on Unix) or a launcher/bundle extension (`.app`, `.command`, `.tool`, `.terminal`, `.workflow`, `.desktop`, `.inetloc`, `.webloc`, `.scpt`, `.jar`, `.sh`, `.bat`, `.cmd`, `.exe`, `.msi`, `.pkg`, `.dmg`, `.AppImage`), climb parent directories out of any bundle and open the safe **parent directory** instead of executing it, naming the real resolved path in the toast.
       - Otherwise open with OS default handler via `preview.BuildOpenExternalCommand(absPath, info.IsDir())`, launched detached (`Start()` + plain goroutine `Wait()`, never blocking quit), naming the real path in the toast.

### 4.4 Architecture & AST Constraints
- `tui.App` (`60/60m`), `outerCompositor` (`65/65m`), `panelState` (`65/65m`), and `vt.PaneVT` (`29/29f, 155/155m`) are at AST cap: add **0** fields/methods to all four.
- `inputState` (`16/29f, 62/65m`): add at most 1 field (`swallowLinkRelease bool`) and 0–1 methods (put link routing in pure functions in new `tui/pane_links.go`).
- `fileViewerState` (`28/29f`): add `pendingLine int` on `viewerCache` (`16/29f`, NOT on `fileViewerState`!) so `fileViewerState` stays at `28/29f`!

---

## 5. Acceptance Criteria

1. `Ctrl+Click` on an `http://`/`https://` URL (inline or OSC 8, including soft-wrapped URLs across narrow split panes) invokes `preview.BuildOpenURLCommand` without forwarding the click or orphan release to the pane.
2. `Ctrl+Click` on an unsafe scheme (`javascript:`, `data:`, `ssh:`) is rejected with a toast and never spawns an OS opener.
3. `Ctrl+Click` on a workspace-relative path (`specs/tui/modal.md`, `./README.md:12`), workspace-local `file://` OSC 8 link (`file:///.../modal.md#L10-L20`), or absolute path inside `cwd` opens `FILES` (revealing the file) and opens `FILE VIEWER` preview (jumping to line `12`/`10` when specified).
4. `Ctrl+Click` on an existing absolute or `~/...` path outside `cwd` (or a directory) invokes `preview.BuildOpenExternalCommand` (OS default handler).
5. `Ctrl+Click` on a non-existent dotted token (e.g. `v0.1.0`) or empty space falls through cleanly to normal pane click behavior.
6. Plain left-click (no `Ctrl`) never opens links and preserves existing focus/selection/child-mouse-tracking behavior 100%.
7. Remote pane file paths do not touch the local filesystem, while remote pane `http`/`https` URLs still open locally.
8. Specs synced (`specs/tui/input-and-mouse.md`, `specs/004-vt-engine/spec.md`, `specs/README.md`).
