# Plan: `005g` In-App `FILES` Viewer

**Status:** APPROVED (Option A editor in new `ship2` pane/tab; Option A `preview/` subpackage with `goldmark` + `x/net/html` + `x/image/webp` + `chroma/v2`; Desktop `>= 110` / Tablet `80..109` / Mobile `< 80` responsive master-detail; `005g` first -> `t9v` LGTM -> commit -> then `005h`).

---

## 1. New Subpackage `preview/` (Pure, UI-Free Readers & Renderers)

Update `go.mod`, `taskfile.yaml` (`layout:check`), and `specs/project-layout.md` to add `github.com/jmmaranan/ship/preview` (allowed imports: stdlib, `ship`, `github.com/yuin/goldmark(/...)`, `golang.org/x/net/html`, `golang.org/x/image/webp`, `github.com/alecthomas/chroma/v2(/...)`) and allow `tui/` to import `github.com/jmmaranan/ship/preview`.

### Files in `preview/`
- `preview/file.go` — Confined workspace file/dir reader using `os.OpenRoot(cwd)` + `O_NOFOLLOW`:
  - Rejects traversal (`..`), absolute paths, and symlinks escaping `cwd`.
  - Directory summary mode (entry count, folder/file breakdown, path).
  - Bounded text read (`256 KiB` / `4000` lines), binary detection (NUL scan in first `8 KiB` -> clean binary metadata summary).
  - Format detection: `KindText`, `KindCode`, `KindMarkdown`, `KindHTML`, `KindImage`, `KindBinary`, `KindDir`.
- `preview/markdown.go` — CommonMark + GFM (`tables`, `strikethrough`, `tasklist`) renderer via `github.com/yuin/goldmark`, emitting styled line/span runs (`[]StyledLine` using semantic token roles mapped by `tui/` to the active `ship.Palette` / Omarchy theme).
- `preview/html.go` — HTML5-to-GFM Markdown converter (`HTMLToMarkdown`) via `golang.org/x/net/html` rendered through `charm.land/glamour/v2` with emoji disabled, Markdown punctuation escaping, SVG/canvas-only notice, `32`-col / `512`-cell table caps, `128 KiB` Markdown output cap, `<ol start>` + consecutive-list separation, safe link encoding/scheme filtering, and `2s` decoupled `RenderMarkdownWithTimeout` fallback (plus SGR control-char stripping & `\t` expansion in `preview/sgr.go`).
- `preview/highlight.go` — Syntax highlighter via `github.com/alecthomas/chroma/v2` mapping chroma token types to semantic palette roles (`Keyword`, `String`, `Comment`, `Number`, `Type`, `Func`, `Operator`, `Plain`) so source code and `005h` diffs harmonize with all 38+ themes.
- `preview/image.go` — Safe image loader (`image.DecodeConfig` first, rejecting `> 10 MiB` or `> 8192×8192` decompression bombs; supports PNG, JPEG, GIF, WebP via `golang.org/x/image/webp`):
  - Downscales image proportionally (nearest/bilinear stdlib scaler) to fit target `(maxPxW, maxPxH)` for Kitty PNG emission (`EncodePNG`), AND renders a 24-bit truecolor Unicode half-block (`▀`) cell grid fallback (`RenderHalfBlock(cols, rows)`) for non-Kitty terminals.
- `preview/opener.go` — Cross-platform safe command builders:
  - `SplitEditorCommand` + `BuildEditorArgv` (`$VISUAL` -> `$EDITOR` -> `nvim`/`vim`/`nano`/`vi`, safe `./` prefix for `-`/`+` paths, `+line` support, zero shell interpolation).
  - `BuildOpenExternalCommand(absPath)` (`xdg-open` / `gio open --` on Linux, `open --` on macOS, detached execution, zero shell interpolation).
- `preview/wrap.go` — Grapheme-width-aware soft word wrapper preserving exact 1-based source line numbers on the first visual row and blank gutter (`SourceLine == 0` or carrying `OrigLine`) on continuation rows.

---

## 2. Responsive Geometry (`tui/surface.go`, `tui/mobile.go`, `tui/drawer.go`)

Add `viewer uv.Rectangle` to `bentoLayout` (plus `viewerOpen bool` input to `computeBentoLayout`):
- **Desktop (`w >= 110` cols):**
  - Keeps `[SHIP Panes]` visible on the left; expands right inspector into `[LIST (left, ~24–28 cols)] | [VIEWER (RHS, remaining inspector width, e.g. 42–55% of body)]`.
  - When `w >= 140` and `SidebarVisible`, keeps `SPACES/HERD` visible too; at `110..139` cols with viewer open, temporarily auto-tucks left `SPACES/HERD` rail so `SHIP` + `LIST` + `VIEWER` all stay comfortably readable (restoring `SPACES/HERD` immediately when viewer closes without mutating `cfg.SidebarVisible`).
- **Tablet (`80 <= w < 110` cols):**
  - When viewer is open, `[LIST (24–26 cols)] | [VIEWER (remaining width)]` share the body area cleanly (no squished 12-col columns!); closing the viewer (`Esc`) immediately restores `SHIP` panes + PTY sizes.
- **Mobile (`w < 80` cols or `layout_mode = "mobile"`):**
  - Pressing `Enter` on a file in `FILES` opens the **full-screen single file viewer** above the bottom `[SPACES][HERD][SHIP][FILES][CHANGES]` menu bar.
  - Header includes a prominent clickable **`[← Back]`** button (`Esc`/`Backspace`/`h` returns to `FILES` list).
  - Tapping any bottom menu button switches cleanly (clearing any viewer Kitty image placement!).

---

## 3. Collaborator `fileViewerState` & Interaction (`tui/viewer.go`, `tui/viewer_render.go`, `tui/viewer_image.go`, `tui/panel_nav.go`, `tui/graphics.go`)

Keep `tui.App` untouched (`0` new fields/methods) and embed `viewer fileViewerState` on `drawerState`. Add `panelFileViewer` to `panelID` (or focus flag on `panelState`) so keyboard/mouse routing cleanly distinguishes `FILES` list vs `FILE VIEWER`:

### Focus & Live Master-Detail Flow
- Pressing `Enter` on a file in `FILES` opens the viewer and loads the file asynchronously (`os.OpenRoot(cwd)`, generation-guarded so rapid movement never races).
- Focusing back on `FILES` list (`h`/`Shift+Tab` or clicking the list) keeps the viewer open on Desktop/Tablet; pressing `j`/`k`/`Up`/`Down` on the list live-loads the newly highlighted file into the RHS viewer (hovering a directory shows a directory summary on the RHS).
- Pressing `Enter`/`l`/`Tab` from a file in `FILES` (or clicking the viewer pane) moves keyboard focus into the viewer; `Esc` closes the viewer (or returns to list on mobile).

### Viewer Features & Keybindings
- **Scroll & Line Cursor:** `j`/`k`/`Down`/`Up`, `d`/`u`/`PgDn`/`PgUp`, `g`/`G`/`Home`/`End`, mouse wheel scrolling, scrollbar/line indicator (`L12/240`).
- **Selection & `@` Reference (`@` / `[@Ref]` pill):**
  - `V` or `Space` toggles visual line-range selection anchor (`j`/`k` extends range); mouse click sets cursor line, drag selects line range.
  - `@` (in `FILES` list) sends `@<relPath> ` to the active `ship` pane (`EncodePaste` / `sendInput`).
  - `@` (in viewer, or clicking `[@Ref]`) sends `@<relPath> ` (if no range) or `@<relPath>:L<start>` / `@<relPath>:L<start>-L<end> ` using exact 1-based source line numbers even when wrapped! Toast confirms delivery (`Sent @path:L10-L24 to <pane>`).
- **Wrap Toggle (`w` / `[Wrap]` pill):** Toggles soft wrapping (default **on** on mobile, configurable per viewer state; continuation lines keep blank gutter while mapping back to their exact source line number).
- **Rendered / Source Toggle (`v` / `[Rendered | Source]` pill):**
  - Available for Markdown (`.md`, `.markdown`, `.mdx`) and HTML (`.html`, `.htm`). Defaults to Rendered; pressing `v` or clicking the pill toggles raw line-numbered Source (syntax highlighted!).
  - For `.html`/`.htm`, when `terminal-browser` is in `PATH`, also show a **`[Browser]`** pill (`b`) that spawns `terminal-browser open <absPath>` in a new `ship2` tab/pane!
- **Image Rendering (`tui/viewer_image.go` + `tui/graphics.go`):**
  - On Kitty-confirmed hosts: uploads downscaled PNG through `hostGraphics` (`viewerHostID`), places it cleanly inside the viewer inner rect via `computePlacementDiff` (clipped & modal-occluded identically to pane placements!), and deletes `viewerHostID` (`d=I`) whenever switching files, scrolling/leaving viewer, or closing! Rehydrates cleanly across window resize!
  - On non-Kitty hosts: renders the 24-bit half-block (`▀`) mosaic with dimension/format caption.
- **Editor (`e`) & System Opener (`Shift+O`):**
  - `e` (in `FILES` list on a file, or in viewer): spawns default terminal editor (`$VISUAL` -> `$EDITOR` -> `nvim`/`vim`/`nano`/`vi`, jumping to `+line` at current viewer cursor line) in a new `ship2` split/tab via `herdr-core` `RunTerminal` (closing viewer on mobile/tablet so the editor pane is immediately visible!).
  - `Shift+O` (in `FILES` list or viewer): on a folder opens the folder in the OS file explorer; on a file opens it in the OS default file handler (`xdg-open`/`gio open`/`open`, detached, zero shell interpolation, verified confined inside `cwd`).

---

## 4. Specs, Tests & Verification

- Sync `specs/project-layout.md` and `specs/005-tui-shell/spec.md`.
- Unit & security tests in `preview/*_test.go` (symlink/traversal confinement, decompression bomb rejection, binary detection, Markdown GFM tables/headings/code, HTML reader stripping `<script>`/`<style>`, chroma highlighting, PNG/JPEG/GIF/WebP scaling + half-block fallback, wrap line-number preservation, `SplitEditorCommand` + `BuildEditorArgv` with `-`/`+` filenames & wrapper scripts).
- Unit & interaction tests in `tui/viewer_test.go` (Desktop `>= 110`, Tablet `80..109`, Mobile `< 80` `[← Back]` layout geometry; live RHS update on `j`/`k` in list; `@` file & multi-line wrapped range referencing to active pane; `v` Rendered/Source toggle for `.md` and `.html`; `w` wrap toggle; Kitty image upload/place/delete/resize-rehydrate + non-Kitty half-block fallback; `e` spawning editor pane with `+line`; `Shift+O` folder vs file dispatch).
- Real Ghostty E2E check (`cmd/ship/e2e_ghostty_test.go` or `e2e_viewer_test.go`): verify PNG image rendered inside `FILES` viewer on real Ghostty and cleanly cleared when closing viewer!
- Gates: `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
