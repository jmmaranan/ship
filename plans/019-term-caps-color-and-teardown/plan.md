# Plan `019`: Non-`?2027` Re-Anchor Color Profile & Early-Exit `?2027` Teardown (`gh#25`)

## Objective

Implement `specs/019-term-caps-color-and-teardown/spec.md` to close both low-priority `#22` follow-ups in `tui/term_caps.go`.

## Guardrails

- **0** new fields/methods on `tui.App` (`60/60m`) and `outerCompositor` (`65/65m`).
- Keep `TerminalBackend` public interface unchanged (use package-private `colorProfileProvider` optional assertion).
- Run `go mod tidy` after directly importing `github.com/charmbracelet/colorprofile` (already in `go.mod` as indirect).

## File Plan

- `go.mod`: promote `github.com/charmbracelet/colorprofile` to direct `require`.
- `tui/app.go`:
  - Add package-private `type colorProfileProvider interface { ColorProfile() colorprofile.Profile }`.
  - Update `uvTerminalBackend` to hold `profile colorprofile.Profile` (computed from `uv.ControllingConsole()` / `uv.DefaultConsole()` writer + env via `colorprofile.Detect`) and implement `ColorProfile() colorprofile.Profile`.
  - Initialize `a.comp.caps` with `colorProfile` / `colorProfileSet` when `backend` implements `colorProfileProvider`.
- `tui/term_caps.go`:
  - Remove eager `\x1b[?2027h` from `startupModeSequences`.
  - Add `graphemeEnabledByUs bool`, `colorProfile colorprofile.Profile`, `colorProfileSet bool` to `outerCaps`.
  - Add `(oc *outerCaps) effectiveColorProfile() colorprofile.Profile` (returns `colorprofile.TrueColor` when `!oc.colorProfileSet`).
  - Update `handleModeReport` to return `(pixelChanged, graphemeChanged, enableGrapheme bool)`: sets `graphemeEnabledByUs = true` and `enableGrapheme = true` on `ModeUnicodeCore` + `ansi.ModeReset` (only once).
  - Update `teardownMode2027()` to return `"\x1b[?2027l"` iff `oc.graphemeEnabledByUs`.
  - Update `appendReanchoredRow` to convert `c.Style` via `uv.ConvertStyle(c.Style, profile)` and `c.Link` via `uv.ConvertLink(c.Link, profile)` (suppressing `ansi.ResetStyle` under `colorprofile.NoTTY`).
- `tui/compositor.go`:
  - In `handleModeReport`: when `enableGrapheme` is true, write `"\x1b[?2027h"`, flush, and set `c.justResized = true; c.uiDirty = true`.
- `tui/term_caps_test.go` & `tui/wcwidth_host_test.go`:
  - Update `TestTier0TerminalCapabilityProfiles` for reactive `?2027h` (no eager `?2027h` on startup; `mode2027-reset-settable` emits `?2027h` after `ModeReset` and `?2027l` on teardown; `ghostty`, `foot`, `alacritty`, `perm-reset`, and `unanswered`/early-exit emit neither).
  - Add dedicated unit tests for `appendReanchoredRow` under `colorprofile.ANSI256`, `colorprofile.ANSI`, `colorprofile.Ascii`, and `colorprofile.NoTTY` verifying zero truecolor `38;2;`/`48;2;` leaks and exact downsampled output.

## Verification

- `mise exec -- task build && mise exec -- task check`
