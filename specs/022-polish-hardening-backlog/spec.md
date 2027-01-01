# Spec `022`: Polish, Hardening & Test Stability Backlog (`gh#5`)

> **Status:** Proposed  
> **GitHub Issue:** [`jmmaranan/ship#5`](https://github.com/jmmaranan/ship/issues/5)

---

## 1. Scope

Resolves every remaining open item from consolidated issue [`jmmaranan/ship#5`](https://github.com/jmmaranan/ship/issues/5) (original checklist + all 5 follow-up review comments). *(Item 11, `vt/pane_test.go:125` buffered callback channel, was already resolved in `d831f4d` and remains verified.)*

---

## 2. Requirements by Subsystem

### 2.1 Keyboard & Input
1. **Guard `ShiftedCode` with `ModShift` everywhere (`tui/viewer_search.go`, `tui/panel_nav.go`, `tui/spaces_tree.go`):**
   - `isKeyRune(k, ch)` and `isEndOrUpperG(k)` in `tui/viewer_search.go`, plus inline `k.ShiftedCode` checks in `tui/panel_nav.go` (`G`, `*`) and `tui/spaces_tree.go` (`*`), MUST only consult `k.ShiftedCode` when `k.Mod.Contains(uv.ModShift)`. Prevents unshifted keys whose Kitty event includes an informational `ShiftedCode` (e.g. `8` carrying `ShiftedCode: '*'`) from falsely triggering shifted commands.
2. **Non-US base-layout shortcut matching (`tui/keymap.go`):**
   - In `keyEventCandidates(ev)`:
     - Prefer `k.Text` (actual typed single-rune character) before `k.ShiftedCode` when `shift` is held so shifted symbols match the user's active keyboard layout accurately.
     - When `k.BaseCode != 0 && k.BaseCode < utf8.RuneSelf && unicode.IsPrint(k.BaseCode)` and `k.Code >= utf8.RuneSelf` (non-Latin keyboard layout under Kitty alternate-key reporting), also append the `BaseCode` chord candidate so Ctrl/Alt/prefix shortcuts (e.g. `Ctrl+B`, `prefix+v`) work seamlessly regardless of active layout.
3. **Suppress held `q`/`Esc` key repeats after panel/modal dismissal (`tui/input.go`, `tui/compositor.go`):**
   - Record `suppressRepeatCode rune` on `inputState` whenever a key (`q` or `Esc`) dismisses a panel (`panelFiles`/`panelChanges`/`panelSpaces`/`panelHerd`/`panelFileViewer`/`panelDiffViewer`) or modal back to the terminal pane.
   - In `outerCompositor.updateKeyboardMode()`, request `KittyReportEventTypes` while any panel or modal is focused (`a.panels.focus != panelNone || len(a.input.modals) > 0`) OR while `a.input.suppressRepeatCode != 0`, and send `ansi.RequestKittyKeyboard` when enabling event types. Track host confirmation via `uv.KeyboardEnhancementsEvent` (`SupportsKeyReleases()`).
   - Because terminals such as Ghostty send held-key repeats without setting `IsRepeat` (while reliably sending `KeyReleaseEvent`), swallow every `uv.KeyPressEvent` matching `in.suppressRepeatCode` when `ev.IsRepeat` **or** the host has confirmed `SupportsKeyReleases()` until the matching `uv.KeyReleaseEvent`, a different key code, or `uv.BlurEvent` clears `suppressRepeatCode`. On terminals that do NOT confirm key-release reporting, only `ev.IsRepeat` presses are swallowed so a second intentional press still works normally.

### 2.2 Modals, Contrast & Session Sync
4. **`Machines` modal narrow header priority & footer hint (`tui/modal_machines.go`):**
   - Prioritize `[a Add]` first (never drop `[a Add]` before `[R Rename]` / `[d Remove]`). Drop `[d Rm]` first, then `[R Ren]`, keeping `[a Add]` visible down to narrow widths; when any header pill is dropped (e.g. `< 35` cols), ensure the modal footer status bar includes the dropped action hint (`a Add`).
5. **`Machines` `fetchMachines` coalescing without starvation or stale-mutation rollback (`tui/sync.go`):**
   - Track local machine mutation generation (`machineMutGen`) incremented on local add/rename/remove; discard any `ListMachines` reply that started before the latest local mutation and re-fetch so a stale pre-rename list can never undo a rename or drop unsaved edits.
   - Otherwise, when `s.machineRefreshAgain` is set on `finishFetchMachines`, discard on the 1st superseded burst and apply on the 2nd consecutive superseded burst before re-fetching (resetting the counter), preventing sub-2ms refresh starvation.
6. **`Keybinds` `Enter`-replace cursor anchor (`tui/modal_keybinds.go`):**
   - In `applyChord(a, row, chord)`: after `kb.refresh(a)`, locate the edited row by `(row.action, row.args, chord)` and set `kb.cursor` to its new index so stealing a chord from an earlier row never shifts selection down by 1.
7. **`Keybinds` keep unbound `select_tab` index rows visible (`tui/modal_keybinds.go`):**
   - When building rows in `kb.refresh(a)`, retain default parameterized `(action, args)` entries (such as `select_tab` `index=1..9`) as `(unbound)` rows whenever they are not currently bound, so individual tab bindings can be rebound or reset via `r` without requiring `Shift+R` reset-all.
8. **Scrollback search resize reflow & 100k-line scan efficiency (`tui/modal_scroll_search.go`, `vt/links.go`):**
   - Track last pane `(cols, rows)` on `scrollSearchModal`; when dimensions change between renders while open, rescan and re-anchor to the nearest visible match (`pickNearestMatch` + `ensureMatchVisible`).
   - Avoid unnecessary rescans/allocations on initial keystrokes and optimize `vt.PaneVT.Search` (`vt/links.go`) with a fast pre-check that falls back to full Unicode case-folding whenever non-ASCII bytes are present alongside `k`/`s` (preserving Kelvin sign `U+212A` and long s `U+017F` matches).
9. **Inactive tab, stack pill & toast contrast (`tui/topbar.go`, `tui/pane.go` / `tui/theme.go`, `tui/surface.go`):**
   - Raise inactive tab segment and inactive stack pill foreground contrast through `ensureContrast(..., 3.0)` so `tokyo_night_day` (previously `2.73`) and all 13 built-in palettes strictly meet `>= 3.0:1`.
   - Update `drawToast` (`tui/surface.go`) to select the optimal `#000000`/`#ffffff` contrast pole (matching `modePillFg`) so even mid-tone custom `SurfaceHi` palettes stay strictly `>= 4.5:1`.
10. **In-flight layout save & pending ops across peer machine rename (`session.go`, `session_sync.go`, `tui/sync.go`, `tui/modal_machines_forms.go`):**
    - In `Session.RenameMachineInSession(oldName, newName)`: bump `md.gen` and clear `md.inFlightGen = 0` so even an `A -> B -> A` rename can never match a stale `DocSet` reply, and keep `Dirty` intact for clean re-save under `newName`.
    - Migrate `coreSync.pendingCloses` and `coreSync.pendingSpawns` entries prefixed with `"oldName/"` to `"newName/"` both in `finishRename` and whenever `ApplyMachines` detects an ID-matched rename.

### 2.3 Hardening & Pre-Existing Test Stability
11. **`vt/kitty_tmp_unix.go` strict intra-root symlink rejection:**
    - In `readAndUnlinkTempImage`: call `root.Lstat(base)` before opening, refuse symlinks / non-regular files, open with `O_NOFOLLOW`, `f.Stat()`, and verify `os.SameFile(lstatInfo, statInfo)` before reading/unlinking so intra-TempDir symlinks are strictly rejected.
12. **`tui/controller.go` (`Execute`) non-blocking reply preference on detach:**
    - When `<-a.loop.done` triggers in `Execute`'s `select`, perform a non-blocking `select { case r := <-ch: return r.val, r.err; default: }` before returning `msgAppExited` so a `detach` command that already posted its reply never flakes into `ErrUnavailable`.
13. **Regression & stability tests:**
    - `tui/phase1_test.go` (`TestPhase1SeparateProbesAndResizeClearsPlacements`): wait deterministically for startup Kitty probes before sending `OK` events and remove the racy `50ms` sleep so macOS arm64 `-race` never times out.
    - `cli/cli_test.go`: assert escaped bash completion output `A:\$\(touch` in case A.
    - `006b` review tests: spacer-aware active-row reveal (`120x24`, 2 pinned / 3 agents / 3 shells, first `OTHERS` row visible), `t.Cleanup` channel cleanup in 3-toggle older-failure test, desktop Board `Tab` no-op test, and Launcher non-loading header alignment test.
    - Verify `vt/pane_test.go:125` remains clean.

---

## 3. Acceptance Criteria

1. All 16 remaining open items from `#5` (11 open body items mapped to §§2.1–2.3 items 1–10 & 12, plus 5 follow-up comment items mapped to §§2.2–2.3 items 9 & 11 & 13, with body item `vt/pane_test.go:125` already fixed in `d831f4d`) have targeted unit/regression tests that fail if the fix is reverted.
2. All 13 built-in palettes + mid-tone custom `SurfaceHi` pass inactive tab (`>= 3.0`), inactive stack pill (`>= 3.0`), and toast (`>= 4.5`) contrast tests.
3. All AST struct/method budgets, `<= 800` LOC file caps, `golangci-lint`, `gosec`, `govulncheck`, `-race` tests, cross-builds, and Ghostty E2E pass with 0 issues.
