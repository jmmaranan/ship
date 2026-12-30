# Plan: `006a` — Unified Tabbed Dialog (`Search | Keybinds | Settings`), Utility Modals & Scrollback Search

## Objective

Implement the first half of `specs/006-modals-and-board/spec.md`:
1. Config/theme/keybind callback injection from `cmd/ship/main.go` into `tui.Options` (preserving `layout:check`: `tui/` never imports `toml/`).
2. `ship.LabelTitle` (`"herdr.title"`) for persistent pane renaming via `SetLabels` + `"open_settings"` (`prefix+,`) in `toml/keybinds.go`.
3. **Unified Tabbed Dialog** (`tui/modal_hub.go`, `tui/modal_search.go`, `tui/modal_keybinds.go`, `tui/modal_settings.go`): `[ Search ] [ Keybinds ] [ Settings ]` opened via `command_palette` (`prefix+ctrl+p`), `open_help` (`prefix+?`), and `open_settings` (`prefix+,`).
4. **Focused Utility Modals** (`tui/modal_ops.go`, `tui/modal_scroll_search.go`): `open_launcher` (`prefix+t`), `open_machines` (`prefix+m`), `rename_space` (`prefix+shift+w`), `rename_tab` (`prefix+shift+t`), `rename_pane` (`prefix+shift+p`), and `search_scrollback` (`prefix+/`).

---

## Guardrails (STRICT)

1. **`tui.App` AST ceiling (`60/60` counted methods, `13/22` fields):**
   - Add **0 fields**, **0 methods**, and **0 free functions taking `*App`/`App`**!
   - Construct and dispatch all modals via methods on `*inputState` (e.g. `(in *inputState) dispatchModalAction(action string, args map[string]any) (any, bool)`), which already holds `in.app *App`.
   - Every new struct (`hubModal`, `launcherModal`, `machinesModal`, `renameModal`, `scrollSearchModal`, etc.) must stay `<= 29` fields and `<= 65` methods.
2. **File LOC cap:** Every `.go` file `<= 800` LOC.
3. **Package DAG (`layout:check`):**
   - Root `ship`: 0 external deps (`terminal.go`: add `LabelTitle = "herdr.title"` and check it first in `DisplayName()`).
   - `toml`: add `"open_settings"` to `validActions`, `{Key: "prefix+,", Action: "open_settings"}` to `DefaultKeybinds()`, and export `AllValidActions() []string` (sorted canonical list for Keybinds tab).
   - `tui`: add optional callbacks to `tui.Options` (`OnSaveConfig func(ship.Config) error`, `ThemeNames func() []string`, `ResolveTheme func(string) (ship.Palette, error)`, `DefaultKeybinds func() []ship.Keybind`, `NormalizeKey func(string) (string, bool, error)`, `ValidActions func() []string`); wire all of them in `cmd/ship/main.go`.
4. **Security & UX hygiene:**
   - Sanitize all pasted/typed modal text (strip ASCII/C1 control chars, bounded rune caps: `128` query, `80` rename).
   - Backdrop click outside `Bounds(full)` dismisses modal (except while capturing a keybind chord).
   - Ignore `CapsLock`/`NumLock`/`ScrollLock` appropriately in key matching and chord capture; reject invalid key specs cleanly with toast.
   - `ensureContrast >= 4.5` for primary modal text/active tabs/pills and `>= 3.0` for muted hints across built-in themes.
   - Never leave Kitty graphics bleeding through centered modals (implement `Bounds(uv.Rectangle) uv.Rectangle` on every modal!).
   - Guard all background `CoreClient` RPC calls (`ListTemplates`, `ListMachines`, `ConnectMachine`, `SetLabels`) with cancellable `bgCtx` + timeout (`5s`), generation/stale checks, and dispatch UI updates via `a.loop.post(...)`.

---

## File Plan

- `terminal.go` & `terminal_test.go` — Add `LabelTitle = "herdr.title"` and prefer it in `Terminal.DisplayName()`.
- `toml/keybinds.go` & `toml/toml_test.go` — Add `"open_settings"` (`prefix+,`) and `ValidActions() []string`.
- `cmd/ship/main.go` & `cmd/ship/main_test.go` — Wire `OnSaveConfig` (`toml.Save(cfgPath, cfg)`), `ThemeNames`, `ResolveTheme`, `DefaultKeybinds`, `NormalizeKey`, `ValidActions` into `tui.Options`.
- `tui/app.go` & `tui/actions.go` — Extend `tui.Options` with optional config/theme/keybind hooks; route `command_palette`, `open_help`, `open_settings`, `open_launcher`, `open_machines`, `rename_space`, `rename_tab`, `rename_pane`, `search_scrollback` through `a.input.dispatchModalAction(...)`.
- `tui/modal_common.go` — Shared modal chrome helpers: responsive centered/mobile `Bounds`, framed rounded dialog box with backdrop click-to-dismiss, single-line inline text input buffer (`modalLineInput` with tail-scroll & sanitized paste), fuzzy multi-token matcher, and tab bar renderer.
- `tui/modal_hub.go` — Unified Tabbed Dialog shell (`hubModal` implementing `Modal` + `Bounds`) hosting `[ Search ] [ Keybinds ] [ Settings ]`, tab switching (`Ctrl+Tab`/`Ctrl+Shift+Tab`/`Alt+1..3`/click), and routing to tab sub-controllers.
- `tui/modal_search.go` — Search & Commands tab (Spaces, Tabs, Panes/Agents, Commands; jump/focus/execute on `Enter`).
- `tui/modal_keybinds.go` — Keybinds tab (filterable action table, live chord capture including `prefix+` toggle, conflict handling, unbind `x`, reset `r`/`Shift+R`, live apply + atomic `OnSaveConfig`).
- `tui/modal_settings.go` — Settings tab (live toggle/cycle/numeric controls for every `ship.Config` field, instant Theme palette preview, PrefixKey capture, live apply + atomic `OnSaveConfig` with error rollback).
- `tui/modal_ops.go` — Launcher (`ListTemplates` async + spawn), Machines (`ListMachines`/`ConnectMachine` + focus), and Rename (`space`/`tab`/`pane`).
- `tui/modal_scroll_search.go` — Floating Scrollback Search bar wired to `rt.vt.Search`/`SearchFrom` with `n`/`N`, match counter, scroll-to-match, and `Esc` scroll-offset restore.
- `tui/modal_hub_test.go`, `tui/modal_ops_test.go`, `tui/modal_scroll_search_test.go` — Comprehensive, revert-resistant unit & integration tests (all 3 hub tabs, live theme preview & save rollback, keybind capture & conflict, launcher/machines/rename, scrollback search, mobile/desktop sizing, Kitty occlusion `Bounds`, backdrop click, contrast).

## Verification
- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before commit).
