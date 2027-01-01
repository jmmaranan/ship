# Plan: `008` — Destructive-Action Confirmation Dialogs (`#16`)

## Objective

Implement `specs/008-confirm-destructive-actions/spec.md` (GitHub issue `jmmaranan/ship#16`):
1. Add `confirm_close` (`"smart"` | `"always"` | `"never"`, default `"smart"`) to `ship.Config`, `toml` decode/encode/validation, and the Settings tab (`tui/modal_settings.go`).
2. Add an identity-safe, `specs/tui/modal.md`-compliant compact centered `confirmModal` (`tui/modal_confirm.go`, compact centered on both desktop & mobile without a bottom status bar) with borderless pastel-red `" x "` header close pill, right-aligned clickable `" Cancel "` / `" Confirm/y "` pills (`inner.Max.X - 1`), Kitty occlusion `Bounds`, and `isEnterKey`/`isLockFreePlain('y'/'n')`/`isPlainQ` + backdrop handling.
3. Route interactive destructive triggers (`close_pane`, `close_tab`, `delete_space`, and tab-bar `"× "` clicks) through the confirmation policy while keeping CLI/IPC (`tui/control_ops.go`), dead-pane `x`, and mobile panel-dismiss shortcuts non-interactive.

---

## Guardrails (STRICT)

1. **`tui.App` AST cap (`60/60` counted methods):** Add **0 fields**, **0 methods**, and **0 free functions taking `App`/`*App`**. Put prompt orchestration on `*inputState`, `closeNodeByID` on `*coreSync`, and modal logic on `*confirmModal`.
2. **Inward DAG (`task layout:check`):** `config.go` stdlib-only; `tui/` never imports `toml/`.
3. **File LOC & complexity caps:** Every `.go` file `<= 800` LOC; `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`; `gosec`/`bidichk`/`govulncheck` 0 issues.
4. **Contrast:** `>= 4.5:1` on header title, `" x "` close pill, `" Cancel "` / `" Confirm/y "` pills, and body text across all 13 built-in themes.
5. **Identity safety:** Confirm callbacks target captured `(machine, nodeID|tabID|spaceID)` and verify existence on execute.

---

## File Plan

- `config.go` — Add `ConfirmClose string` to `Config` with default `"smart"` in `DefaultConfig()`.
- `toml/config.go` — Add `ConfirmClose` to `rawConfig` / `encodeConfig` / `applyRawScalars`; validate `"smart" | "always" | "never"` (trimmed, lowercased, empty -> `"smart"`, invalid -> `*ship.Error{Kind: ship.ErrInvalid}`).
- `toml/toml_test.go` — Tests for default `"smart"`, valid values, case normalization, round-trip encode/decode, and invalid value rejection.
- `tui/modal_confirm.go` *(new)* —
  - `confirmKind` (`confirmClosePane`, `confirmCloseTab`, `confirmDeleteSpace`) and `confirmModal` (`ID() = "confirm"`, `Bounds`, `Draw`, `HandleKey`, `HandlePaste`).
  - Policy evaluation helpers on `*inputState`: `shouldConfirmClosePane`, `shouldConfirmCloseTab`, `shouldConfirmDeleteSpace`, `requestCloseFocusedPane`, `requestCloseActiveTab`, `requestCloseTab`, `requestDeleteActiveSpace`.
  - Reuse existing `isEnterKey(k)`, `isLockFreePlain(k, 'y')`, `isLockFreePlain(k, 'n')`, and `isPlainQ(k)` (matching `machinesModal`); summary builder counting live panes and live agents per tab/space.
- `tui/actions_spawn.go` — Extract `closeNodeByID(machine, nodeID string) bool` from `closeFocusedPane()` so confirmed pane close is identity-safe.
- `tui/actions.go` — Route interactive `close_pane`, `close_tab`, and `delete_space` through `a.input.requestCloseFocusedPane()`, `requestCloseActiveTab()`, and `requestDeleteActiveSpace()` (preserving mobile panel-dismiss shortcuts before checking confirmation).
- `tui/control_ops.go` — Handle `close_pane` and `close_tab` directly in `handleDo` (alongside existing `delete_space` handling in `applySpaceOp`) so CLI/IPC `ship do` stays non-interactive.
- `tui/topbar.go` — Route active tab `"× "` click (`drawActiveTabSegment`) through `a.input.requestCloseTab(mCopy, tCopy)`.
- `tui/modal_common.go` — Add `modalConfirmID = "confirm"` constant.
- `tui/modal_settings.go` — Add `setConfirmClose` row (`"Confirm Close"`, `"smart / always / never"`) cycling through the three modes and persisting via `OnSaveConfig`.
- `tui/modal_confirm_test.go` *(new)* — Comprehensive unit & integration tests:
  - `smart` matrix: idle interactive/login shell pane (`bash`, `-zsh`, `bash -l`, `fish`) closes immediately; live agent pane prompts; non-shell foreground (`nvim`/command) pane prompts; foreground shell running a script (`bash deploy.sh`, `sh -c "sleep 60"`) prompts; dead/lost pane `x` closes immediately; single idle-shell tab closes immediately; multi-pane or agent-bearing or last-remaining tab prompts; `delete_space` prompts.
  - `always` and `never` matrix across pane/tab/space.
  - Tab-bar `"× "` mouse click triggers prompt under `smart` for multi-pane/agent tab and executes on `[ Confirm ]` click or `Enter`/`y`.
  - Cancellation via `Esc`, `n`, `q` (lock-bit safe), `" Cancel "` click, `" x "` pill click, backdrop click; paste swallowed.
  - Identity safety: changing active pane/tab/space while confirm modal is open still closes/deletes only the captured target (and safely no-ops if target was already removed).
  - CLI `app.Execute(ctx, ControlRequest{Op: "do", Action: "close_pane"|"close_tab"|"delete_space"})` bypasses confirmation and closes the target pane/tab directly even on mobile viewports when a panel overlay is open.
  - Settings tab cycles `confirm_close` and persists.
  - Kitty `Bounds` occlusion, mobile/tiny viewport (`40x5`, `60x6`) panic safety, and 13-theme contrast audit (`>= 4.5` primary/pills/`CONFIRM`, `>= 3.0` muted).
- `specs/tui/modal.md`, `specs/005-tui-shell/spec.md` — Sync modal inventory and `confirm_close` config docs.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before signed commit).
