# Plan `022`: Polish, Hardening & Test Stability Backlog (`gh#5`)

## Objective

Close every remaining item in [`jmmaranan/ship#5`](https://github.com/jmmaranan/ship/issues/5) per `specs/022-polish-hardening-backlog/spec.md`.

## Guardrails

- **0** new methods on `tui.App` (`60/60m`), `outerCompositor` (`65/65m`), `panelState` (`65/65m`), `coreSync` (`29/29f 65/65m`), and `vt.PaneVT` (`29/29f 155/155m`).
- Keep `inputState` (`14/29f 62/65m`) under 65 methods; use pure helpers where needed.
- Every `.go` file `<= 800` LOC, `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`.

## File Plan

- **Keyboard & Input:**
  - `tui/viewer_search.go`, `tui/panel_nav.go`, `tui/spaces_tree.go`: guard every `ShiftedCode` check with `k.Mod.Contains(uv.ModShift)`.
  - `tui/keymap.go`: in `keyEventCandidates`, order `Text` before `ShiftedCode` and append `BaseCode` fallback when `Code >= utf8.RuneSelf` and `BaseCode` is printable ASCII.
  - `tui/input.go` & `tui/compositor.go` (and dismissal sites in `tui/panel_nav.go` / `tui/input_modal.go`): add `suppressRepeatCode rune` on `inputState`; request `KittyReportEventTypes` + `ansi.RequestKittyKeyboard` when panel/modal focused or `suppressRepeatCode != 0`, track host confirmation via `uv.KeyboardEnhancementsEvent` (`SupportsKeyReleases()`), and swallow matching presses (`ev.IsRepeat` OR host-confirmed key releases) until matching `KeyReleaseEvent`, another key, or `BlurEvent`.
- **Modals, Contrast & Session Sync:**
  - `tui/modal_machines.go`: draw `[a Add]` with highest priority (dropping `[d Rm]` then `[R Ren]` first), and include `a Add` in footer status hints if header pills drop.
  - `tui/sync.go`: in `finishFetchMachines`, apply `machines` (when `err == nil`) before launching the follow-up `fetchMachines()` when `machineRefreshAgain` is set; guard `saveDoc` completion when machine was renamed mid-flight.
  - `tui/modal_keybinds.go`: re-anchor `kb.cursor` to `(row.action, row.args, chord)` after `applyChord` refresh; retain unbound default parameterized `(action, args)` rows (e.g. `select_tab` `index=1..9`) in `kb.refresh`.
  - `tui/modal_scroll_search.go` & `vt/copy_mode.go`: detect pane `(cols, rows)` resize reflow and re-anchor to nearest match; optimize `vt.PaneVT.Search` fast path for large 100k-line scrollbacks.
  - `tui/topbar.go`, `tui/pane.go` (stack header pills), `tui/surface.go` (`drawToast`): enforce `>= 3.0` contrast on inactive tabs & inactive stack pills across all 13 palettes (incl. `tokyo_night_day`), and use optimal `#000000`/`#ffffff` pole in `drawToast` for `>= 4.5` on mid-tone custom `SurfaceHi`.
  - `session.go` / `session_sync.go`: migrate `inFlightGen` / pending state cleanly on `RenameMachineInSession` so in-flight saves during peer rename never drop edits or corrupt `newName`.
- **Hardening & Test Stability:**
  - `vt/kitty_tmp_unix.go`: `root.Lstat(base)` + regular-file check + `os.SameFile(lstatInfo, statInfo)` before reading/unlinking.
  - `tui/controller.go`: non-blocking `ch` check when `<-a.loop.done` wins `select` in `Execute`.
  - `tui/phase1_test.go`: wait for startup Kitty probes before sending `OK` replies in `TestPhase1SeparateProbesAndResizeClearsPlacements`.
  - `cli/cli_test.go`: assert `A:\$\(touch` in bash completion case A.
  - New / updated tests: `tui/backlog_issue5_test.go` (covering all keyboard, modal, contrast, scroll-search reflow/perf, controller detach, and `006b` spacer/Tab/Launcher items), `vt/kitty_tmp_unix_test.go` (intra-TempDir symlink rejection), `session_sync_test.go` (in-flight save during peer rename), and `t.Cleanup` channel close in the 3-toggle older-failure test.

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`
