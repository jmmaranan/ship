# ship v2 — Specifications

Greenfield specification series for **ship** (`github.com/jmmaranan/ship`), a fast terminal UI and CLI workspace controller for [`herdr-core`](https://github.com/herdrdev/herdr-core) (`hc`).

---

## Architecture & Package Layout

`ship` v2 uses **Ben Johnson's Standard Package Layout**: a zero-dependency root domain package (`package ship`) surrounded by dependency-scoped subpackages (`hc/`, `vt/`, `preview/`, `tui/`, `toml/`, `control/`, `termbrowser/`, `cli/`, `mock/`) wired together solely in `cmd/ship/main.go`.

- **[project-layout.md](./project-layout.md)** — Package layout rules, directory & dependency DAG, file-by-file breakdown of root `package ship` (`error.go`, `terminal.go`, `layout.go`, `tree.go`, `solve.go`, `session.go`, `config.go`, `service.go`) across every subpackage, and engineering guardrails.
- **[000-system-architecture/diagram.html](./000-system-architecture/diagram.html)** — High-level `ship` v2 layers, CLI/TUI process boundaries, and `herdr-core` (`hc`) runtime interop diagram.

---

## Roadmap

0. **[000-system-architecture/diagram.html](./000-system-architecture/diagram.html)** — High-level `ship` v2 Ben Johnson layers & `herdr-core` (`hc`) runtime interop diagram.
1. **[001-core-domain/spec.md](./001-core-domain/spec.md)** ([diagram](./001-core-domain/diagram.html)) — Repository toolchain (`mise.toml`, `taskfile.yaml`, `.golangci.yml`, `.editorconfig`), `go.mod`, and root `package ship`: domain errors, `hc-schema.json`-aligned terminal/machine/template types, `herdr.*`/`where` label contract, `herdr-app`-compatible `LayoutDoc` structs, pure config/palette types, and `CoreClient`/`Stream`/`Controller` interfaces.
2. **[002-i3-layout-tree/spec.md](./002-i3-layout-tree/spec.md)** ([diagram](./002-i3-layout-tree/diagram.html)) — Pure i3-style N-ary container tree operations (`tree.go`), gap-free cumulative-rounding cell solver (`solve.go`), and `ship.Session` event/doc reducer (`session.go`).
3. **[003-hc-client/spec.md](./003-hc-client/spec.md)** ([diagram](./003-hc-client/diagram.html)) — `hc/` 9-byte framed wire protocol, `hello` handshake, early-frame & orphaned-channel guards, credit-conserving `Stream` & `EventStream` pumps, 24 `hc-schema.json`-verified RPC methods, and `mock/` contract doubles.
4. **[004-vt-engine/spec.md](./004-vt-engine/spec.md)** ([diagram](./004-vt-engine/diagram.html)) — `vt/` (`PaneVT` over `charm.land/cvt v1.1.0` + `ultraviolet`: reflow & scrollback preservation, post-resize collapse freeze guards, UTF-8 `REP` filter, direct `uv.Screen` blitter, Copy-Mode links/search, Kitty graphics virtualization + `/dev/shm` `t=s`, and native `uv` key/mouse/paste encoders).
5. **[005-tui-shell/spec.md](./005-tui-shell/spec.md)** ([diagram](./005-tui-shell/diagram.html)) — `tui/` (`uv.TerminalScreen` single-writer loop, atomic Mode 2026 + Kitty graphics flush, `HitMap`, `Surface` & `Modal` stack, `TopBar`, `Spaces`/`HERD` sidebar, and i3 pane layer), `toml/` config/themes/Omarchy watcher, and initial `cmd/ship/main.go` (`bin/ship2 --session ship-v2-dev`).
6. **[006-modals-and-board/spec.md](./006-modals-and-board/spec.md)** — Unified Tabbed Dialog (`Search | Keybinds | Settings`), `hc templates` Launcher, Machines (Add/Rename/Remove), Rename modals, Scrollback Search, responsive Agent Board (Desktop 4-col Kanban / Tablet 2×2 / Mobile Accordion + `HERD` `AGENTS (N)` & mobile triage pills), and canonical TUI design specs ([`tui/modal.md`](./tui/modal.md), [`tui/tabs.md`](./tui/tabs.md)).
7. **[007-control-and-cli/spec.md](./007-control-and-cli/spec.md)** — `control/` Unix socket + single-instance lock, dedicated `termbrowser/` `TERMINAL_BROWSER_TERMINAL_SOCKET` v1 host bridge, `cli/` subcommands (`ls`, `status`, `do`, `commands`, `focus`, `split`, `tab`, `ws`, `toast`, `completion`, `--skill`), and `cmd/ship/main.go` composition root wiring.
8. **[008-confirm-destructive-actions/spec.md](./008-confirm-destructive-actions/spec.md)** — Configurable `confirm_close` (`smart` / `always` / `never`) policy, `Settings` toggle, and identity-safe `CONFIRM` modal for interactive `close_pane`, `close_tab`, and `delete_space` actions (`#16`).
9. **[009-notifications-errors-modal/spec.md](./009-notifications-errors-modal/spec.md)** — Bounded private (`0600`) per-session JSONL activity log, decoupled OS/OSC notification twintail (`notifications` + `bell_on_alert`), and tabbed `[ Notifications ] [ Errors ]` modal (`prefix+shift+o` / `prefix+shift+e`) for agent alerts and structured runtime errors (`#18`).
10. **[010-settings-and-border-style/spec.md](./010-settings-and-border-style/spec.md)** — Configurable `border_style` (`rounded` / `square` / `none`), `focus_color` presets/`#rrggbb`, `show_tab_bar`, `toast_duration_ms`, `keep_terminals`, and `drawer_width` in `Config`, `toml`, and `Settings` (`#7`).
11. **[011-spaces-tabs-working-indicator/spec.md](./011-spaces-tabs-working-indicator/spec.md)** — Live in-progress (`working`) coding-agent spinner indicators on `SPACES` top-level rows, expanded `SPACES` tab rows, and workspace tab bar tabs (`#32`).
12. **[012-inward-pane-title-bar/spec.md](./012-inward-pane-title-bar/spec.md)** — Continuous pane top border, inward pane title bar on `card.Min.Y + 1`, and 1-row `CanvasBg` spacer below the title bar (`#33`).
13. **[013-mobile-ui-nits/spec.md](./013-mobile-ui-nits/spec.md)** — Mobile UI polish: variable-height Agent Board accordion section spacing, 1-row bottom spacer under the mobile bottom menu bar, and immediate tap registration fixes (`#28`).
14. **[014-board-workspace-grouping/spec.md](./014-board-workspace-grouping/spec.md)** — Workspace-grouped Agent Board sections with non-selectable workspace subheaders, `+2` card indentation, and unified variable-height column/accordion scrolling on desktop and mobile (`#34`).
15. **[015-tab-scroll-and-dropdown/spec.md](./015-tab-scroll-and-dropdown/spec.md)** — Clickable `<` / `>` tab overflow scroll arrows and vertical tab switcher dropdown menu (`▾`) on desktop and mobile (`#26`).
16. **[016-persist-last-active-pane/spec.md](./016-persist-last-active-pane/spec.md)** — Private per-session cursor state persistence (`state-<hash>.json`), startup restore cascade, and per-space last-tab memory across detach/reattach (`#31`).
17. **[017-mobile-triage-bottom-bar/spec.md](./017-mobile-triage-bottom-bar/spec.md)** — Mobile bottom menu bar live agent triage badges (`[⠖ N] [! N] [● N] [SEARCH] [FILES] [CHANGES]`) with section-focused Agent Board taps and compact color-coded numeric tiers (`#36`).
18. **[018-focused-bg-notifications/spec.md](./018-focused-bg-notifications/spec.md)** — Focused background-pane notification delivery: in-app toast + local OS desktop fallback under `"auto"` so Ghostty/Kitty/WezTerm/foot do not swallow background-pane alerts while focused (`#35`).
19. **[019-term-caps-color-and-teardown/spec.md](./019-term-caps-color-and-teardown/spec.md)** — Outer `colorprofile.Profile` downsampling in non-`?2027` row re-anchoring and reactive `?2027h` enablement so early exits preserve host terminal state (`#25`).
20. **[020-drawer-live-refresh/spec.md](./020-drawer-live-refresh/spec.md)** — Live periodic (`2s`) + debounced event-driven refresh for `FILES`/`CHANGES` drawer with cached `repoRoot`/`gitPrefix`, adaptive backoff, flicker/scroll-safe diffing, and zero idle CPU when hidden or blurred (`#9`).
21. **[021-desktop-drawer-zoom/spec.md](./021-desktop-drawer-zoom/spec.md)** — Desktop zoom for `FILES`/`CHANGES` drawer and open `FILE VIEWER`/`DIFF VIEWER` (`z` / `prefix+z` / `toggle_drawer_zoom` / `" ⤢ "` pill) with PTY preservation, Kitty occlusion, and auto-unzoom (`#17`).
22. **[022-polish-hardening-backlog/spec.md](./022-polish-hardening-backlog/spec.md)** — Consolidated polish, hardening, contrast floors, non-US keymap/repeat fixes, intra-root symlink check, and test stability backlog (`#5`).
23. **[023-panel-and-viewer-vscrollbars/spec.md](./023-panel-and-viewer-vscrollbars/spec.md)** — Shared 1-column vertical scrollbars (`│`/`┃`) for `SPACES`, `HERD`, `FILES`, `CHANGES`, `FILE VIEWER`, and `DIFF VIEWER` with drag/page controls, zero re-wrap churn, and horizontal scrollbar corner clearance (`#38`).
24. **[024-pane-link-click-routing/spec.md](./024-pane-link-click-routing/spec.md)** — `Ctrl+Click` pane link routing with `8 KiB` soft-wrap joining, safe `http`/`https` URL opening, workspace-local `FILES` + `FILE VIEWER` `:line`/`#L<line>` preview jumps, parent-dir safety for external executables, and orphan motion/release suppression (`#39`).

---

## Canonical TUI Design Specs (`specs/tui/`)

Evaluable visual, layout, accessibility, and interaction consistency rubrics governing every TUI surface:

- **[tui/modal.md](./tui/modal.md)** — Modal frames, borders, unified `padX = 1` content rail, workspace-grouped compact Agent Board, `confirmModal`/`activityModal`/`tabMenuModal`, scrollbars, and identity-safe mouse handling.
- **[tui/tabs.md](./tui/tabs.md)** — Tabbed-modal borderless tab strips (`hubModal`, `activityModal`), `hubTabsSpan` alignment, shortcuts, and state isolation.
- **[tui/pane.md](./tui/pane.md)** — Bento pane cards, inward title bar, focus/dimming, `NodeStack` union headers (`s1:name`), split seams, Kitty graphics clipping/occlusion, and `scroll_mode`.
- **[tui/sidebar.md](./tui/sidebar.md)** — `SPACES`, `HERD`, `FILES`, `CHANGES`, grouped `+2` indent, working-agent spinners, blank spacers, `listScroll`, `Esc`/`q` dismiss, and mobile bottom bar.
- **[tui/tab.md](./tui/tab.md)** — Workspace tab bar (3-row/1-row responsive chrome, `1:name` labels, `<<`/`>>` toggles, `<`/`>` overflow arrows, mobile `▾` dropdown, zoom/close/`+`).
- **[tui/theme-and-contrast.md](./tui/theme-and-contrast.md)** — Semantic color tokens, Omarchy live themes, contrast floors (`>= 4.5` / `>= 3.0` / `>= 2.0`), `icon_style`, `border_style`, and `focus_color`.
- **[tui/viewer-and-diff.md](./tui/viewer-and-diff.md)** — `FILE VIEWER` & `DIFF VIEWER` rendering, unwrapped horizontal scrollbars, `/` search, multi-file review comments, and `?2004h` Send guard.
- **[tui/statusbar-and-toasts.md](./tui/statusbar-and-toasts.md)** — Desktop status bar, modal status bars, floating toast contrast/timing/occlusion, and activity log / notification integration.
- **[tui/input-and-mouse.md](./tui/input-and-mouse.md)** — Event priority stack, Kitty CSI-u / `ShiftedCode` / lock-bit rules, `HitMap` Z-order, draw-time identity safety, and `?1016h` SGR-Pixel passthrough.
- **[tui/responsive.md](./tui/responsive.md)** — Viewport breakpoint matrix (`>= 140`, `110..139`, `80..109`, `< 80`, tiny `40x5`/`60x6`), desktop preference preservation, and zero-panic resize invariants.
