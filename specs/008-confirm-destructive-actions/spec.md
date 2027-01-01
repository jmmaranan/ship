# Specification `008`: Destructive-Action Confirmation Dialogs

Tracks GitHub issue `jmmaranan/ship#16`.

## 1. Overview & Motivation

Accidental keystrokes (`prefix+x`, `prefix+shift+x`, `delete_space` from the Command Palette) or misclicks on the active tab's `×` button can terminate live coding agents, editors, or multi-pane tabs without warning.

Milestone `008` introduces a configurable, identity-safe confirmation modal (`confirmModal`) for interactive destructive actions while keeping idle-shell ergonomics fast and preserving non-interactive CLI/IPC automation (`ship do ...`).

---

## 2. Configuration (`confirm_close`)

### 2.1 Domain & TOML Schema
- `ship.Config.ConfirmClose` (`toml:"confirm_close,omitempty"` in `config.toml`), defaulting to `"smart"` in `ship.DefaultConfig()`.
- Valid values (trimmed and lowercased on decode/encode; empty defaults to `"smart"`):
  - `"smart"` *(default)* — Prompt only when closing/deleting would terminate meaningful work (see §2.2).
  - `"always"` — Prompt before closing any live pane, any tab, or deleting any space.
  - `"never"` — Never prompt; execute close/delete immediately.
- Any other value fails validation with `*ship.Error{Kind: ship.ErrInvalid, Op: "toml.Decode"}` and an actionable `Hint`.

### 2.2 Confirmation Decision Matrix

| Interactive Action | `confirm_close = "smart"` | `confirm_close = "always"` | `confirm_close = "never"` |
| --- | --- | --- | --- |
| `close_pane` | Prompt iff target terminal is live (`IsLive() && !IsLost()`) **and** either `term.Keep`, `isAgentTerminal(term)`, `detectProgramSpec(term)` is not `specShell` (e.g., coding agents, editors, git TUIs, running foreground commands), **or** a foreground shell has script arguments (`len(term.Foreground.Argv) > 1` containing `-c` or a non-flag positional script argument, e.g., `bash deploy.sh` or `sh -c "..."`). Idle non-kept interactive/login shells (`bash`, `-zsh`, `bash -l`, `fish`) and dead/lost panes close immediately. | Prompt iff target terminal is live (`IsLive() && !IsLost()`). Dead/lost panes close immediately. | Close immediately. |
| `close_tab` | Prompt iff target tab has `>= 2` live panes, **or** any live pane matching the `smart` pane rule above, **or** closing it removes the last remaining tab of the last remaining space (`totalSpacesCount() == 1 && len(space.Tabs) == 1`). Single idle-shell tabs close immediately when other tabs/spaces remain. | Prompt for any existing tab. | Close immediately. |
| `delete_space` | Always prompt (deletes all tabs and layout in the space). | Always prompt. | Delete immediately. |

### 2.3 Explicit Exemptions (Never Prompt)
1. **CLI / IPC control requests (`tui/control_ops.go`):** `ship do close_pane`, `ship do close_tab`, `ship do delete_space`, and `ship ws delete` execute non-interactively and act directly on the target pane, tab, or space (including on mobile viewports with an open panel overlay, rather than dismissing the overlay) so scripts, peer agents, and E2E harnesses behave deterministically and never block on a TUI modal.
2. **Dead/lost pane quick-close (`tui/input.go`):** Pressing `x` on a finished or lost pane closes immediately under all modes.
3. **Mobile panel-dismiss shortcut (`tui/actions.go`):** When `isMobile() && panels.focus != panelNone`, `close_pane` and `close_tab` dismiss the active panel overlay rather than closing a pane or tab, so they never prompt.

### 2.4 Settings Tab Integration
- Add a **`Confirm Close`** row to `hubSettingsTab` (`tui/modal_settings.go`), cycling `smart` ↔ `always` ↔ `never` with live application (`applyConfig`) and atomic TOML persistence via `Options.OnSaveConfig`.

---

## 3. Confirmation Modal UX (`specs/tui/modal.md` Compliant)

### 3.1 Frame, Bounds & Kitty Occlusion
- Modal ID: `modalConfirmID = "confirm"`.
- Implements `tui.Modal` (`ID`, `Bounds`, `Draw`, `HandleKey`, `HandlePaste`).
- **Compact centered card on both Desktop and Mobile:** Centered box up to `58` cols × `8` rows (taller when wrapped summary text needs more rows, clamped inside the available area above the mobile menu bar; never stretched to full screen height on mobile), drawn with `drawModalBackdropAndBox` and `modalInnerRect`.
- Registers its rect via `Bounds(full)` so the Kitty graphics compositor occludes underlying pane images cleanly while open and restores them on dismiss.
- Opening a confirmation replaces any prior `modalConfirmID` instance so confirmations never stack.

### 3.2 Layout & Visual Hierarchy
- **Header (`inner.Min.Y`):** Full-width `headerBg` strip; bold title (`Close Pane`, `Close Tab`, or `Delete Space`) at `inner.Min.X + 1`; clickable borderless `" x "` close pill with a subtle pale pastel-red background tint (`>= 4.5:1` contrast across all 13 themes) right-aligned at `inner.Max.X - 1`.
- **Body (`padX = 1` rail, text starting at `inner.Min.X + 2`):**
  - 1-row breathing spacer below the header when vertical space permits (`inner.Dy() >= 6`).
  - Wrapped, concise target summary explaining what is affected and why confirmation was requested:
    - Pane: program/name, terminal address, and tab label (e.g., `Close live agent pane "claude" (t3) in tab 1:work?`).
    - Tab: tab label, live pane count, and agent count (e.g., `Close tab "1:shipv2" (3 live panes, 2 agents)?`, noting when it is the last tab).
    - Space: space name, tab count, live pane count, and agent count (e.g., `Delete space "ship2" (2 tabs, 4 live panes, 2 agents)?`).
  - **No bottom modal status bar** (keeps the compact confirmation dialog uncluttered; shortcut hint `y` is carried directly on the confirm button).
  - Action button row at `inner.Max.Y - 1` right-aligned flush with the outer content rail (`inner.Max.X - 1`, matching the header `" x "` pill) with two clickable `HitMap` pills (no literal brackets) separated by a 2-column gap:
    - `" Cancel "` (left) — high-contrast neutral styling (`>= 4.5:1` across all 13 themes).
    - `" Confirm/y "` (far right) — high-contrast destructive styling (`>= 4.5:1` across all 13 themes).
- **Tiny viewports (`40x5`, `60x6`):** Gracefully drop breathing spacers and truncate summary lines cleanly with zero panics.

### 3.3 Keyboard, Mouse & Identity Safety
- **Confirm:** `isEnterKey(k)` (`Enter` / keypad `Enter`), `isLockFreePlain(k, 'y')` (ignores `CapsLock`/`NumLock`/`ScrollLock`, rejects `Ctrl`/`Alt`/`Shift`/`Super`/`Meta`/`Hyper`), or clicking `" Confirm/y "`.
- **Cancel:** `Esc`, `isLockFreePlain(k, 'n')`, `isPlainQ(k)`, clicking `" Cancel "`, clicking `" x "`, or clicking the backdrop outside `Bounds(full)`.
- **Paste:** `HandlePaste` returns `true` (swallowed; never leaks into panes).
- **Identity safety:** At prompt-open time, `confirmModal` captures the exact `(machine, nodeID)` / `(machine, tabID)` / `(machine, spaceID)` target. On confirm, it executes `coreSync.closeNodeByID`, `closeTabByID`, or `deleteSpaceByID` against that captured identity — never the current active cursor — so concurrent focus/layout changes while the dialog is open can never destroy the wrong target. If the target no longer exists on confirm, it closes cleanly as a safe no-op.
- **Drag cleanup:** Clears `in.drag` on open and close.

---

## 4. Architecture & Guardrails

- **Ben Johnson inward DAG:** `config.go` stays stdlib-only; `toml/` imports only stdlib + `ship` + `BurntSushi/toml`; `tui/` never imports `toml/`.
- **AST & LOC ceilings (`arch_test.go` + `taskfile.yaml`):** Add **0 fields**, **0 methods**, and **0 free functions taking `*App`/`App`** on `tui.App` (already at `60/60` counted methods). Place interactive prompt helpers on `*inputState`, identity-safe close helper `closeNodeByID` on `*coreSync`, and modal rendering/keys on `*confirmModal`. Every `.go` file stays `<= 800` LOC.
- **Specs sync:** Update `specs/tui/modal.md` (document `confirmModal` in compact utility modals) and `specs/005-tui-shell/spec.md` (`confirm_close` config field).
