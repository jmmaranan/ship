# TUI Tabbed Modal Specification

Canonical specification for **tabbed modals** in **ship** (`hubModal`: `[ Search ] [ Keybinds ] [ Settings ]`, `activityModal`: `[ Notifications ] [ Errors ]`, and any future multi-tab modal). Inherits all base rules from [`specs/tui/modal.md`](./modal.md).

---

## 1. Tab Header Layout

- **Location:** Row `inner.Min.Y`, spanning the full width of `inner` on `headerBg`.
- **No Divider Line:** Tab headers are **borderless** underneath — do **not** draw a horizontal `─` separator line beneath the tab bar. Separation from the tab body comes strictly from the 1-row blank breathing spacer (`inner.Min.Y + 1` when `inner.Dy() >= 7`).
- **Tab Pills:**
  - First tab starts at `inner.Min.X + 1` (`" <Label> "`), separated by a 1-column gap (`x += w + 1`).
  - Active tab uses `activeBg` (`pal.Focus`) + `activeFg` (`>= 4.5` contrast) + `AttrBold`.
  - Inactive tabs use `headerMutedFg` on `headerBg` (`>= 3.0` contrast).
  - Clicking any tab switches immediately (suppressed while an inline key capture is active).
- **Close Pill:** Borderless `" x "` pill (`modalCloseLabel`, subtle pale pastel-red tint from `headerBg` toward `pal.Red`, `>= 4.5:1` contrast across all 13 themes) right-aligned ending at `inner.Max.X - 1` (`cx = bar.Max.X - cw - 1`) whenever at least 10 columns remain after the last tab; clicking closes the modal (suppressed during capture).

---

## 2. Highlight Span Contract (`hubTabsSpan`)

- Tabbed modals compute their row highlight span via `hubTabsSpan(inner)`:
  - `hlMinX = inner.Min.X + 1` (left edge of the first tab).
  - `hlMaxX = max(hlMinX, inner.Max.X - 1)` (right edge of `" x "`).
- Every tab's active row highlight (`cursorBg`) spans strictly `[hlMinX .. min(hlMaxX, content.Max.X))` with `rowBg` outside and per-cell contrast split on both sides of `hlMaxX`.

---

## 3. Body Vertical Rhythm

- When `inner.Dy() >= 7`:
  - `inner.Min.Y`: Tab header bar.
  - `inner.Min.Y + 1`: **1-row blank breathing spacer**.
  - `inner.Min.Y + 2 .. inner.Max.Y - 1`: Tab body (always-visible Search/Filter bar → optional spacer → scrollable list → 1-row footer spacer → modal status bar).
- When `inner.Dy() < 7` (tiny viewports such as `40x5`, `60x6`):
  - Drop the blank spacer and start the tab body at `inner.Min.Y + 1` so at least one result row remains visible.

---

## 4. Tab Switching & State Isolation

- **Keyboard Shortcuts (suppressed during active key capture):**
  - `Ctrl+Tab` / `Ctrl+Shift+Tab`: cycle forward / backward strictly across the dialog's tabs (wrapping around on both desktop and mobile).
  - `Alt+1` .. `Alt+N`: jump directly to tab `1..N`.
  - `Tab` / `Shift+Tab`:
    - On Desktop/Tablet: cycle forward / backward across the dialog's tabs (wrapping around) when the active tab does not consume `Tab` for inline form navigation.
    - On Mobile: `hubModal` (anchored to the `[SEARCH]` bottom-bar pill) flows through its tabs (`Search → Keybinds → Settings`) and continues into the adjacent mobile bottom-bar destination (`Tab` from the last tab closes the dialog and focuses `FILES`; `Shift+Tab` from the first tab closes the dialog and opens `AGENTS`). Non-bottom-bar tabbed modals such as `activityModal` keep `Tab`/`Shift+Tab` self-contained (wrapping across their own tabs), while tapping any mobile bottom-bar pill dismisses them cleanly.
- **On Every Tab Switch (`switchTab`):**
  1. Clear `a.input.drag = dragLatch{}` so no held mouse drag leaks into the new tab.
  2. Cancel transient sub-modes on the leaving tab (key capture, pending conflict banner, confirmation prompts, active filter typing).
  3. Refresh the destination tab's live dataset before rendering.
- **Paste Routing:** `HandlePaste` delegates strictly to the active tab (sanitized, bounded rune cap, never leaking across tabs).
- **Capture Guard:** Expose `isCapturing() bool` so backdrop clicks, tab switches, `" x "` pill clicks, and mobile bottom-bar taps cannot interrupt an in-progress key-chord capture.
