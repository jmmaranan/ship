# TUI Input, Keybinding & Mouse Routing Design Specification

Canonical event-dispatch priority, Kitty keyboard/lock-bit normalization, keybind capture safety, `HitMap` Z-order, press/release identity safety, drag cleanup, and SGR-Pixel (`?1016h`) mouse specification for **ship** (`tui/input.go`, `tui/input_mouse.go`, `tui/hitmap.go`, `tui/keymap.go`, `tui/modal_common.go`, `tui/modal_keybinds.go`, `tui/modal_settings.go`, `tui/modal_vscroll.go`, `tui/list_filter.go`, `tui/compositor.go`).

---

## 1. Key & Paste Event Priority Stack (`tui/input.go`)

### 1.1 `KeyPressEvent` Dispatch Order (`handleKeyPress`)
Every incoming `uv.KeyPressEvent` resolves through a strict, non-overlapping priority chain (only the first matching stage handles the event):

1. **Modal Stack (`len(in.modals) > 0`):** Dispatched to the topmost modal's `HandleKey(ev)`; if `closeModal == true`, pops that exact entry by monotonic `seq` (`popModalBySeq`).
2. **Inline Panel Editing (`panels.isInlineFilterEditing()`):** Active `/` filter in `FILES`/`CHANGES`, `/` search in `FILE VIEWER`/`DIFF VIEWER`, or inline diff review comment composer. Reconciled against `panels.focus` before routing.
3. **Armed Prefix Leader (`in.prefixArmed`):** Ignores modifier-only keys; `Esc` cancels; pressing prefix a second time forwards the literal prefix key to the active pane; otherwise matches `keymap.matchPrefixed(ev)` and suppresses its paired `KeyReleaseEvent` via `prefixChordRelease`.
4. **Resize Mode (`in.resizeMode`):** `h/j/k/l` or arrows resize by `2` (`Shift`: `6`), `=` equalizes, `Esc`/`Enter`/`q` exits.
5. **Scroll Mode (`in.scrollMode`):** `j/k/↑/↓`, `u/d/PgUp/PgDn/Ctrl+u/Ctrl+d`, `g/G`, `q`/`Esc` (scroll to bottom & exit).
6. **Prefix Trigger (`keymap.isPrefix(ev)`):** Arms `prefixArmed = true` and records `prefixReleaseCode = ev.Key().Code`.
7. **Focused Side/Drawer/Viewer Panel (`panels.focus != panelNone`):** `Tab`/`Shift+Tab` focus cycling, `Esc`/plain `q` dismiss, fold/navigation/panel actions.
8. **Direct Keybinds (`keymap.matchDirect(ev)`):** Non-prefixed chords (restricted to Ctrl/Alt/Super or F1–F12).
9. **Active `PaneVT` Forwarding (`forwardKeyToActivePane`):**
   - For exited/lost panes, intercepts `Enter` (respawn) and `x` (close) even without a live stream.
   - For live primary-screen panes scrolled into history (`ScrollOffset() > 0`), jumps to bottom before sending.
   - Flushes any debounced resize if `outerFocused`, advances `herdr.seen`, encodes via `rt.vt.EncodeKey(ev)`, and transmits.
   - **Burst coalescing (`drainPendingEvents` / `tryCoalesceEvent`):** Up to `maxBurstKeys = 64` consecutive eligible pane keys (capped at `maxBurstBytes = 4096`) coalesce into a single `rt.sendInput` call when none of stages 1–8 apply.

### 1.2 `KeyReleaseEvent` & `PasteEvent` Routing
- **`KeyReleaseEvent` (`forwardKeyRelease`):** Drops releases matching `prefixReleaseCode` or `prefixChordRelease` (cleared on the next non-prefixed `KeyPressEvent` so missing releases never eat future keys), never cancels or forwards while any modal, prefix, resize, scroll, or panel focus is active, and otherwise encodes via `rt.vt.EncodeKey(e)`.
- **`PasteEvent` (`handlePaste`):** Priority order: Topmost modal `HandlePaste` → active inline panel editor `handleInlineEditPaste` → dropped if `panels.focus != panelNone` (never leaks pasted newlines into an unfocused/hidden pane) → active `PaneVT` (`EncodePaste`, auto-scrolling primary screen to bottom).

---

## 2. Kitty CSI-u, `ShiftedCode` & Lock-Bit Safety

### 2.1 Outer Kitty Keyboard Negotiation (`updateKeyboardMode`)
- Base configuration always enables `DisambiguateEscapeCodes: true` and `ReportAlternateKeys: true`.
- Dynamically mirrors the active pane's requested `KittyReportEventTypes` and `KittyReportAllKeysAsEscapeCodes` (+ `ReportAssociatedText`) flags.

### 2.2 Lock-Bit Masking & `ShiftedCode` Guardrails
Lock bits (`ModCapsLock | ModNumLock | ModScrollLock`) MUST never break plain shortcuts or masquerade as `ModShift`:

- **`isPlainQ(k)` (`tui/list_filter.go`) & `isLockFreePlain(k, ch)` (`tui/modal_common.go`):** Strip `ModCapsLock | ModNumLock | ModScrollLock` and require zero remaining modifiers (`== 0`), rejecting `Shift`, `Ctrl`, `Alt`, `Super`, `Meta`, and `Hyper`.
- **`ShiftedCode` guard:** Only inspect `k.ShiftedCode` when `ModShift` is actually held (`tui/keymap.go`, `tui/input.go` `isScrollModeBottomKey`, `tui/viewer_search.go` `isKeyRune`/`isEndOrUpperG`, `tui/panel_nav.go`, `tui/spaces_tree.go`, `tui/modal_common.go` `chordKeyName`), preventing CapsLock-uppercased `Text` or stale `ShiftedCode` from triggering shifted commands (`G`, `*`, `prefix+shift+r`, etc.).
- **Non-US layout shortcuts & held repeat suppression (`022`):** `keyEventCandidates` checks non-letter typed `Text` before `ShiftedCode`, ignores `ShiftedCode` when `ShiftedCode == BaseCode` (preserving QWERTZ/Dvorak Latin shifted bindings), and appends printable ASCII `BaseCode` fallback candidates when `Code >= utf8.RuneSelf`. When requesting `KittyReportEventTypes`, `ship` queries `ansi.RequestKittyKeyboard` and records `sawRelease` from `uv.KeyboardEnhancementsEvent.SupportsKeyReleases()`. Dismissing a panel or modal via `q`/`Esc` records `suppressRepeatCode` on `inputState` and swallows `k.Code == suppressRepeatCode && (k.IsRepeat || sawRelease)` until matching key release, another key, or blur (terminals without confirmed release events still accept a second unmarked `q`).
- **Shifted punctuation canonicalization (`chordKeyName` / `shiftedSymbolRune`):** When `ModShift` is held without `Ctrl`/`Alt`/`Super`, Kitty CSI-u shifted symbols (e.g. `Shift+/` → `?`, `Shift+5` → `%`) canonicalize to the literal symbol with `shift = false` before conflict checks and persistence.
- **Scroll mode `G` vs. `g` (`handleScrollModeKey`):** Checks `isScrollModeBottomKey` (`Code == 'G'` or `mods == ModShift && (Code == 'g' || ShiftedCode == 'G' || Text == "G")`) **before** unshifted `g`.

### 2.3 Safe Keybind Capture Guardrails (`tui/modal_settings.go`, `tui/modal_keybinds.go`)
- **`isSafeDirectKey(k)`:** Non-prefixed keybinds MUST include at least one of `Ctrl`, `Alt`, or `Super` (after stripping lock bits), or be a function key (`F1`–`F12`), so plain typing can never be hijacked.
- **`isSafePrefixKey(k)`:** Requires `isSafeDirectKey(k)` AND explicitly refuses legacy-ambiguous `Ctrl+i` (`Tab`), `Ctrl+m` (`Enter`), and `Ctrl+[` (`Esc`).
- **CapsLock-safe conflict check (`chordOwnerForEvent`):** Skips `keyEventCandidates` expansion when `ModCapsLock && !ModShift` so CapsLock cannot falsely collide with `prefix+shift+<letter>`.
- **Capture isolation:** While `hubModal.isCapturing()` is true, backdrop clicks, tab switches, `Esc` pill clicks, and mobile bottom-bar taps are suppressed.

---

## 3. `HitMap` Z-Order, Drag Cleanup & Identity Safety (`tui/hitmap.go`, `tui/modal_vscroll.go`)

### 3.1 Immediate-Mode Z-Order Rules
`HitMap` resets on every frame (`Reset()`) and evaluates regions in reverse registration order (last-registered = topmost):

- **`dispatchDragStart` (left button only, checked before `dispatchClick`):** Hits topmost `hitDrag`; stops immediately if a higher `hitClick` or `hitPaneBody` occludes it.
- **`dispatchClick` (left button):** Hits topmost `hitClick` or `hitPaneBody`. Non-left mouse buttons bypass `dispatchClick` and query `paneAt` directly so right/middle clicks never press ship chrome buttons.
- **`dispatchWheel`:** Hits topmost `hitWheel`, `hitPaneBody`, or `hitClick` (a `hitClick` swallows wheel unless a `hitWheel` is registered **after** it!).
  - **Mandatory registration rule:** Always register container `hits.OnWheel` **after** child `OnClick`/`OnDrag` handlers (as enforced by `drawModalListControls`, `drawSpacesBox`, `drawHerdBox`, `drawFilesList`, `drawChangesList`).
- **`dispatchHWheel`:** Hits topmost `hitHWheel`; occluded by higher `hitPaneBody` or `hitClick`.

### 3.2 Draw-Time Identity Capture & Drag Latch Cleanup
- **Identity-safe click/tap activation:** Scrollable lists and interactive rows (`hubSearchTab`, `hubKeybindsTab`, `hubSettingsTab`, `boardModal`, `machinesModal`, `launcherModal`, `tabMenuModal`) capture each drawn item's stable identity at draw/press time (terminal `Address`, `settingID`, `(action, chord, args)`, machine `name`, template `(name, isShell)`, `(machine, spaceID, tabID)`) and re-locate/re-verify it against live state on release—never indexing a live slice by a stale press-time index.
- **List drag vs. tap (`registerModalListDrag`, `boardModal`, overflowing `drawSegmentedTabs`):** Drag scrolls without activating the pressed item; release fires the captured tap callback **only** when `!dragged` and release remains inside the pressed target span. On overflowing workspace tab strips, `OnDrag` (3-cell horizontal deadzone, 4-cell step) and `OnHWheel` scroll tabs naturally without selecting or closing.
- **Scrollbar thumb drag (`drawModalVScroll`, `hScrollState.drawBar`):** Computes `grabOff = press - thumbStart` on press (zero jump), ignores perpendicular jitter until motion along the scroll axis starts, and pages when clicking track outside the thumb.
- **Drag latch cleanup (`in.drag = dragLatch{}`):** MUST clear whenever a modal pops (`popModalNow`, `popModalBySeq`, `dismissNonHubModals`), switches tabs (`hubModal.switchTab`), taps a mobile menu item (`handleMobileMenuTap`), finishes `handleMouseRelease`, receives a non-drag left click in `handleMouseClick` (which also cancels pending startup cursor restore), or loses outer terminal focus (`uv.BlurEvent`).

---

## 4. Mouse Modes & SGR-Pixel (`?1016h`) Passthrough (`tui/input.go`, `tui/compositor.go`)

- **Dynamic outer protocol sync (`updateMouseMode`):**
  - When `cfg.Mouse == false`, disables outer mouse tracking (`MouseModeNone`, `MouseEncodingSGR`).
  - When `cfg.Mouse == true`, switches `MouseModeDrag` ↔ `MouseModeMotion` (`active.vt.MouseAnyMotionEnabled()`) and `MouseEncodingSGR` ↔ `MouseEncodingSGRPixel` (`active.vt.MousePixelEnabled() && outerCaps.pixelMouseSupported()`, gated on host DECRPM `?1016` confirming `ModeSet`, `ModeReset`, or `ModePermanentlySet`). Unanswered, `ModeNotRecognized`, and `ModePermanentlyReset` hosts stay on `MouseEncodingSGR`.
- **Pixel-to-cell & pane-local pixel translation (`mouseCoords`, `encodePaneMouse` in `tui/input_mouse.go`):**
  - Incoming `?1016h` pixel events convert to cell coordinates using exact window pixel dimensions (`m.X * width / winPxW`, `m.Y * height / winPxH`) when known, falling back to `m.X / max(cellPxW, 1)` and `m.Y / max(cellPxH, 1)`, clamped to `[0, width - 1]` and `[0, height - 1]` for all `HitMap` dispatch while preserving `(pxX, pxY)` (`hasPixel = true`).
  - Forwarding to a pane with `?1016h` enabled translates to pane-local pixels: `max(0, pxX - inner.Min.X*pw)` and `max(0, pxY - inner.Min.Y*ph)` (or cell-center `(cell - inner.Min)*px + px/2` when outer pixel data is absent).
  - Forwarding to non-pixel panes uses pane-local cell coordinates `(cellX - inner.Min.X, cellY - inner.Min.Y)`.
- **Shift-override & wheel routing:** Holding `ModShift` bypasses application mouse passthrough to allow native ship text selection/OSC 52 copy (left drag/multi-click) and horizontal wheel (`Shift+WheelUp`/`Down` → `HitMap.OnHWheel`, `±4` cols). Vertical wheel (`delta = ±3`) routes to `HitMap.dispatchWheel`, forwarding to alt-screen or mouse-tracking panes when `!ModShift` (except active `scrollMode`, which scrolls local scrollback).
- **`Ctrl+Click` pane link routing (`024`, `gh#39`, `tui/pane_links.go`):** Before calling `focusOrMountTerminal` (which can resize/reflow a pane), forwarding a left click to `rt.vt.MouseTrackingEnabled()`, or starting text selection, `isPaneLinkClick` checks `ModCtrl` (lock bits stripped, no `Alt`/`Shift`/`Super`, across Linux and macOS since standard terminal mouse protocols cannot report `Super`/`Cmd`). When `rt.vt.LinkAt(absRow, col)` resolves a valid target: `http`/`https` URLs (inline or OSC 8, including soft-wrapped URLs up to `8 KiB`) open via `preview.BuildOpenURLCommand` (`cmd.Start()` + detached `Wait`); unsupported OSC 8 schemes (`javascript:`, `mailto:`, `data:`, `ssh:`) are refused with a toast; remote pane explicit `file://` OSC 8 links refuse local disk probing with a toast (plain-text path tokens fall through); existing local workspace-contained regular files reveal in `FILES` (without stealing focus or mutating desktop drawer prefs on mobile) and open in `FILE VIEWER` (jumping to `:line` / `#L<line>` via `viewerCache.pendingLine`); existing out-of-workspace paths and directories open via `preview.BuildOpenExternalCommand` (opening parent directory for executables and launcher bundles). Filesystem probes (`os.Stat` / `filepath.EvalSymlinks`) are bounded to `150ms`. Intercepted clicks set `inputState.swallowLinkRelease = true` so intervening left `MouseMotionEvent` and paired left `MouseReleaseEvent` (even after `BlurEvent`) never leak to child TUIs; cleared on the next left press. Non-existent dotted tokens (e.g. `v0.1.0`) and empty cells fall through cleanly to normal pane click handling.

---

## 5. Consistency Eval Checklist

- [ ] Key dispatch strictly follows `Modal → InlineEdit → PrefixArmed → ResizeMode → ScrollMode → PrefixTrigger → PanelFocus → DirectKeybind → PaneVT`.
- [ ] `PasteEvent` never leaks bytes or newlines into a pane when a modal, inline editor, or side panel is focused.
- [ ] `KeyReleaseEvent` for prefix leader and prefixed chord is suppressed and never leaks into the active pane.
- [ ] Direct keybind capture rejects bare keys; prefix capture rejects bare keys plus `Ctrl+i`, `Ctrl+m`, and `Ctrl+[`.
- [ ] `HitMap.OnWheel` is registered after row `OnClick`/`OnDrag` handlers in every scrollable modal and sidebar panel.
- [ ] Closing/switching modals clears `in.drag` so held drags never leak across surfaces.
- [ ] SGR-Pixel (`?1016h`) translates outer pixel coords accurately for both `HitMap` cell hit-testing and pane-local pixel forwarding.

---

## 6. Observed Drift (For Follow-Up)

1. ~~**`keyEventCandidates` does not mask `ModCapsLock`:**~~ *(Resolved in Issue #19 for events carrying `ModCapsLock` — `tui/keymap.go` `addTextRune` no longer infers `shift = true` from CapsLock-uppercased `Text` when `!shift`. Limitation: terminals that emit plain uppercase `"V"` without `ModCapsLock` (such as foot, Ghostty, and Alacritty in some modes) still match `shift+v`.)*
2. ~~**`isSlashTriggerKey` rejects lock bits:**~~ *(Resolved in Issue #19 — `tui/viewer_search.go` masks `ModCapsLock|ModNumLock|ModScrollLock` before checking modifiers.)*
3. ~~**Inconsistent plain-`q` close in `hubModal`:**~~ *(Resolved in Issue #19 — `hubKeybindsTab` and `hubSettingsTab` honor `isPlainQ(k)` to dismiss when not filtering, capturing, or confirming reset-all.)*
4. **Viewer/diff `OnWheel` registration order:** `registerViewerBodyMouse` (`tui/viewer.go:765`) and `registerDiffBodyMouse` (`tui/diff_render.go:303`) register `hits.OnWheel` **before** `hits.OnDrag` (functioning only because `dispatchWheel` skips `hitDrag`), diverging from the `OnWheel`-last convention used by `drawModalListControls` and sidebars.
