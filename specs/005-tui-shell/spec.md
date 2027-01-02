# 005: TUI Multiplexer Shell, Configuration & Initial Entrypoint (`tui/`, `toml/`, `cmd/ship`)

## Objective

Implement the single-writer **`ultraviolet` (`uv.TerminalScreen`) multiplexer shell (`tui/`)**, the **TOML configuration, built-in palette & live Omarchy theme subpackage (`toml/`)**, and the **initial runnable binary entrypoint (`cmd/ship/main.go` → `bin/ship2`)**, keeping every `.go` file `<= 800` LOC and strictly preserving Ben Johnson's inward dependency DAG.

`005-tui-shell` is the **first interactive runnable milestone** of `ship` v2 (`bin/ship2 --session ship-v2-dev`). It connects the pure i3 layout & reducer domain (`001`–`002`), the framed `herdr-core` wire client (`003-hc-client`), and the `cvt` + `ultraviolet` virtual terminal engine (`004-vt-engine`) into a live, zero-idle-CPU terminal workspace multiplexer with atomic DEC Mode 2026 + Kitty Graphics compositing, immediate-mode `HitMap` mouse routing, `Spaces` & `HERD` triage sidebar, and full optimistic-CAS `LayoutDoc` synchronization.

Polymorphic overlays (`Modal` stack) and live IPC control (`ship.Controller`) are wired and tested here as first-class extension seams so `006-modals-and-board` (Command Palette, Launcher, Rename/Confirm/Machines/Help modals, Copy Mode search/links, Kanban board) and `007-control-and-cli` (`control/` Unix socket + `cli/` subcommands) plug in without modifying the core render or event loop.

This specification builds on **[001-core-domain/spec.md](../001-core-domain/spec.md)**, **[002-i3-layout-tree/spec.md](../002-i3-layout-tree/spec.md)**, **[003-hc-client/spec.md](../003-hc-client/spec.md)**, and **[004-vt-engine/spec.md](../004-vt-engine/spec.md)**, and follows **[project-layout.md](../project-layout.md)**. For the single-writer event loop, atomic frame flush pipeline, and `HitMap` surface topology, see **[diagram.html](./diagram.html)**.

---

## Scope, Dependencies & Files to Create

### Module Dependencies (`go.mod`)

`005-tui-shell` adds two external packages (keeping `charm.land/bubbles/v2` deferred to `006-modals-and-board` where interactive text-input modals are introduced):

- `github.com/BurntSushi/toml v1.6.0` — Used **exclusively** inside `toml/` to decode/encode `~/.config/ship/config.toml` and Omarchy `colors.toml` theme files.
- `charm.land/lipgloss/v2 v2.1.1` — Used inside `tui/` alongside `github.com/charmbracelet/ultraviolet` (`v0.0.0-20261216112014-4a8c41abade1`) and `github.com/charmbracelet/x/ansi` (`v0.12.1`) for `image/color.Color`-native chrome styling.

### Files to Create / Update

```text
/home/jmmaranan/workspace/ship/
├── error.go                    (add ErrRefused ErrorKind = "refused" for self-attach refusal)
├── go.mod & go.sum             (add github.com/BurntSushi/toml v1.6.0, charm.land/lipgloss/v2 v2.1.1)
├── taskfile.yaml               (extend layout:check for ./toml, ./tui, and ./cmd/ship on Linux + darwin/arm64)
├── vt/
│   ├── freeze.go               (export SyncActive() and ExpireTimers() so sync timeout never breaks collapseHold)
│   └── kitty_gfx.go            (add HostID/PayloadBytes/DroppedShm to HostGraphicBatch, ImgW/ImgH to DirectPlacement)
├── toml/
│   ├── config.go               (DefaultPath, Load, Decode, Encode, atomic 0700/0600 Save, keybind override merge)
│   ├── keybinds.go             (DefaultKeybinds, NormalizeKeySpec, canonical action registry & chord validation)
│   ├── themes.go               (BuiltinThemes, ResolvePalette, Rec. 709 contrast helpers, built-in palettes)
│   ├── omarchy.go              (XDG state/config Omarchy colors.toml loader, semantic + ANSI color0..15 fallback)
│   ├── watch.go                (zero-dep stat & symlink-generation Watcher for config.toml + live Omarchy reload)
│   └── toml_test.go            (Load/Save 0600 perms, unknown-key errors, keybind merge/unbind, Omarchy swap, Watcher)
├── tui/
│   ├── app.go                  (App, Options, TerminalBackend seam, single-writer Run loop, post queue, panic restore)
│   ├── sync.go                 (race-free Subscribe+Machines+DocGet bootstrap, CAS DocSet retry, LabelSyncs, orphan mount)
│   ├── pane_runtime.go         (per-terminal Stream + PaneVT pump, hidden credit drain, kind-6 replies, freeze watchdogs)
│   ├── graphics.go             (hostGraphics implementing vt.GraphicsSink, Kitty probe, 64 MiB LRU, direct a=p clip/diff)
│   ├── surface.go              (Surface & Modal interfaces, Modal stack, Toast banner, outer chrome rect solver)
│   ├── hitmap.go               (HitMap immediate-mode Z-ordered click/wheel/drag router + active drag capture latch)
│   ├── topbar.go               (3-row Bento TabBar surface: << / >> toggles, sliding tab window, clickable × close, + new tab)
│   ├── sidebar.go              (Spaces tree + Herd priority triage list, dynamic spinner, keyboard & drag-resize support)
│   ├── panes.go                (SolveActiveTab renderer: NodeStack union tab strips, pane headers, dividers, Blit, exit banner)
│   ├── input.go                (compiled uv.KeyPressEvent keymap, Kitty/legacy shift parity, prefix/resize/scroll modes, 64-key burst coalescing, mouse selection + OSC 52)
│   ├── actions.go              (canonical multiplexer actions, Keep/Caller-safe close_pane, herdr.seen auto-ack)
│   ├── controller.go           (ship.Controller Execute("ping"|"status"|"do") marshaled onto single-writer loop)
│   ├── app_test.go             (headless TerminalBackend + mock.CoreClient lifecycle, CAS conflict, hidden stream credits)
│   ├── render_test.go          (uv.TerminalScreen / uv.Buffer tests for TabBar, Sidebar, NodeStack union header, modals)
│   ├── input_test.go           (prefix chords, Kitty vs legacy shifted keys, resize/scroll modes, HitMap drag, OSC 52 copy)
│   └── live_hc_test.go         (isolated temp HC_SESSION end-to-end attach, split, input, DocSet, and clean detach test)
└── cmd/
    └── ship/
        ├── main.go             (flags --session/--socket/--config/--theme/--doc/--version, cross-session Caller guard, wiring)
        └── main_test.go        (flag validation, --version, cross-session Caller stripping, config/theme override tests)
```

### Package & Complexity Guardrails (`task layout:check`)

1. **`./toml` inward import rule:**
   - Production and internal test files may import **only** Go stdlib packages, `github.com/jmmaranan/ship`, and `github.com/BurntSushi/toml` (external tests in `package toml_test` may also import `github.com/jmmaranan/ship/toml`).
   - Zero imports of `tui/`, `vt/`, `hc/`, `ultraviolet`, `lipgloss`, or `fsnotify`.
2. **`./tui` inward import rule:**
   - Production and internal test files may import **only** Go stdlib packages, `github.com/jmmaranan/ship`, `github.com/jmmaranan/ship/vt`, `github.com/charmbracelet/ultraviolet` (and `ultraviolet/*`), `github.com/charmbracelet/x/ansi` (and `x/ansi/*`), and `charm.land/lipgloss/v2` (and `lipgloss/v2/*`).
   - External tests (`package tui_test`) may additionally import `github.com/jmmaranan/ship/tui`, `github.com/jmmaranan/ship/mock`, and `github.com/jmmaranan/ship/hc` (for `live_hc_test.go` against an isolated temp `HC_SESSION`).
   - Zero imports of `toml/`, `control/`, `cli/`, `cvt`, or `tcell` in `tui/` production code.
3. **`./cmd/ship` composition root rule:**
   - Imports Go stdlib, `github.com/jmmaranan/ship`, `github.com/jmmaranan/ship/hc`, `github.com/jmmaranan/ship/toml`, and `github.com/jmmaranan/ship/tui`.
4. **Cross-platform & LOC ceiling:**
   - All `layout:check` import assertions run for both the host OS and `GOOS=darwin GOARCH=arm64`.
   - Every `.go` file stays `<= 800` LOC and satisfies `.golangci.yml` (`gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`, `funlen`, `gosec`, `bidichk`, `govulncheck`).

---

## 1. Configuration, Themes & Live Omarchy Watcher (`toml/`)

### 1.1 TOML Configuration Schema & Atomic Persistence (`toml/config.go`)

```go
package toml

import (
	"context"
	"time"

	"github.com/jmmaranan/ship"
)

// DefaultPath returns $XDG_CONFIG_HOME/ship/config.toml (or ~/.config/ship/config.toml).
func DefaultPath() (string, error)

// Load reads path (returning ship.DefaultConfig() populated with DefaultKeybinds() when
// path does not exist), validates all fields and keybindings, and wraps any syntax,
// unknown-key, or validation failure as *ship.Error{Kind: ship.ErrInvalid}.
func Load(path string) (ship.Config, error)

// Decode parses TOML bytes onto ship.DefaultConfig() + DefaultKeybinds().
func Decode(data []byte) (ship.Config, error)

// Encode serializes cfg to canonical TOML bytes.
func Encode(cfg ship.Config) ([]byte, error)

// Save persists cfg atomically to path (creating parent dir with 0700 and writing via
// os.CreateTemp + Chmod(0600) + Sync + Close + Rename).
func Save(path string, cfg ship.Config) error
```

#### TOML Wire Format & Merge Rules

```toml
prefix_key = "ctrl+b"
theme = "auto"               # "auto", "default", "omarchy", or built-in theme slug
sidebar_visible = true
sidebar_width = 28           # clamped to [18, 60]
mouse = true
animate_spinner = true
dim_inactive_panes = true
kitty_graphics = true
scrollback_lines = 10000     # clamped to [100, 100000]
icon_style = "unicode"       # "unicode", "nerd", or "off"
pill_style = "tonal"         # "tonal", "nerd", or "plain"
confirm_close = "smart"      # "smart", "always", or "never" (008)
notifications = "auto"       # "auto", "osc", "desktop", or "off" (009)
bell_on_alert = false        # emit BEL on alert notifications (009)
border_style = "rounded"     # "rounded", "square", or "none" (010)
focus_color = "theme"        # "theme", "accent", preset name, or "#rrggbb" (010)
show_tab_bar = true          # show top workspace tab bar (010)
drawer_width = 28            # clamped to [20, 56] (010)
toast_duration_ms = 3000     # clamped to [1000, 15000] (010)
keep_terminals = false       # set RunRequest.Keep on new spawns (010)
status_bar = true            # 1-row contextual bottom status bar

[[keybinds]]
key = "prefix+v"
action = "split_right"

[[keybinds]]
key = "prefix+1"
action = "select_tab"
args = { index = "1" }
```

1. **Missing file vs. malformed file:**
   - When `Load(path)` encounters `os.ErrNotExist`, it returns `ship.DefaultConfig()` with `Theme: "auto"` (or normalized `"default"`) and `Keybinds: DefaultKeybinds()`, with `err == nil`.
   - Syntax errors, unknown TOML keys (`len(meta.Undecoded()) > 0`), invalid `prefix_key`, unknown `theme`, or invalid `[[keybinds]]` chords/actions return `*ship.Error{Kind: ship.ErrInvalid, Op: "toml.Decode", Message: ..., Hint: ...}`.
2. **Ergonomic `[[keybinds]]` override & unbind merge:**
   - Decoding starts from `DefaultKeybinds()`.
   - Each user `[[keybinds]]` entry normalizes `Key` via `NormalizeKeySpec`. If a binding with that normalized `Key` already exists, it replaces it in place; otherwise it appends it.
   - Setting `action = "none"` or `action = ""` removes any default binding for that normalized `Key` so users can unbind individual chords without copying the entire default table.

### 1.2 Keybind Syntax & Canonical Actions (`toml/keybinds.go`)

```go
func DefaultKeybinds() []ship.Keybind
func NormalizeKeySpec(spec string) (normalized string, withPrefix bool, err error)
func ValidateAction(action string) bool
```

- **Chord normalization (`NormalizeKeySpec`):**
  - Case-insensitively strips optional leading `prefix+`, sorts modifiers into canonical order `ctrl+alt+shift+super+<key>`, normalizes aliases (`escape` → `esc`, `return` → `enter`, `pageup` → `pgup`, `pagedown` → `pgdn`, `minus` → `-`, `plus` → `+`), and canonicalizes shifted ASCII letters (`"prefix+R"` and `"prefix+shift+r"` both normalize to `"prefix+shift+r"`).
  - Rejects empty keys, duplicate modifiers, `prefix+` inside `Config.PrefixKey` itself, or unknown key tokens with `*ship.Error{Kind: ship.ErrInvalid}`.
- **Default Multiplexer Keybindings (`DefaultKeybinds()`):**
  - **Session & Chrome:** `prefix+q` (`detach`), `prefix+shift+r` (`reload_config`), `prefix+w` (`toggle_spaces`), `prefix+a` (`toggle_herd`), `prefix+f` (`toggle_files`), `prefix+d` (`toggle_changes`), `prefix+e` (`toggle_drawer`), `prefix+o` (`jump_attention`), plus backward-compatible `toggle_sidebar`, `focus_sidebar`, and `focus_drawer`.
  - **Spaces & Tabs:** `prefix+shift+n` (`new_space`), `prefix+(` (`prev_space`), `prefix+)` (`next_space`), `prefix+c` (`new_tab`), `prefix+n` (`next_tab`), `prefix+p` (`prev_tab`), `prefix+1`..`prefix+9` (`select_tab` with `args: {"index": "1".."9"}`), `prefix+shift+x` (`close_tab`).
  - **Panes & i3 Tree:** `prefix+v` & `prefix+%` (`split_right`), `prefix+-` & `prefix+"` (`split_down`), `prefix+s` (`stack_pane`), `prefix+shift+s` (`unstack_pane`), `prefix+}` & `prefix+]` (`stack_next`), `prefix+{` (`stack_prev`), `prefix+h`/`prefix+left` (`focus_left`), `prefix+j`/`prefix+down` (`focus_down`), `prefix+k`/`prefix+up` (`focus_up`), `prefix+l`/`prefix+right` (`focus_right`), `prefix+shift+h/j/k/l` (`swap_left`/`swap_down`/`swap_up`/`swap_right`), `prefix+z` (`toggle_zoom`), `prefix+=` (`equalize_panes`), `prefix+r` (`resize_mode`), `prefix+x` (`close_pane`), `prefix+[` (`scroll_mode`).
  - **Triage Labels:** `prefix+*` (`toggle_pin`), `prefix+u` (`mark_seen`).
  - **Reserved `006-modals-and-board` actions** (validated now so `config.toml` forward-compatibility holds): `prefix+ctrl+p` (`command_palette`), `prefix+t` (`open_launcher`), `prefix+m` (`open_machines`), `prefix+i` (`toggle_board`), `prefix+?` (`open_help`), `prefix+/` (`search_scrollback`), `prefix+shift+w` (`rename_space`), `prefix+shift+t` (`rename_tab`), `prefix+shift+p` (`rename_pane`).
  - **`009-notifications-errors-modal` actions & state path:** `prefix+shift+o` (`open_notifications`), `prefix+shift+e` (`open_errors`); `tui.Options.ActivityLogPath` persists bounded private (`0700`/`0600`) per-session JSONL records (in-memory when empty).
  - **`016-persist-last-active-pane` state path:** `tui.Options.SessionStatePath` persists viewer-local cursor focus and per-space last-tab memory (max `128` entries) in a private (`0700`/`0600`) atomic JSON file (`$XDG_STATE_HOME/ship/state-<hash>.json`; zero disk I/O when empty), with a 5-step restore cascade on startup and zero `DocSet` traffic.

### 1.3 Built-in Palettes, Live Omarchy Resolver & File Watcher (`toml/themes.go`, `toml/omarchy.go`, `toml/watch.go`)

```go
func BuiltinThemes() []string
func ResolvePalette(theme string) (ship.Palette, error)
func LoadOmarchyPalette() (pal ship.Palette, sourceTheme string, ok bool)
func LoadOmarchyPaletteFrom(colorsPath, themeName string) (ship.Palette, bool)
func OmarchySignature() string

type WatchOptions struct {
	ConfigPath string
	Interval   time.Duration // Defaults to 1500ms when <= 0
	OnChange   func(cfg ship.Config, pal ship.Palette, err error)
}

func Watch(ctx context.Context, opts WatchOptions) error
```

1. **Built-in themes (`themes.go`):**
   - Normalized slugs (`-` and `_` treated equivalently): `"auto"`, `"default"` (resolves `"auto"` so out-of-the-box `ship.DefaultConfig()` picks up Omarchy when present and `"catppuccin"` otherwise), `"omarchy"`, `"catppuccin"`, `"catppuccin_latte"`, `"tokyo_night"`, `"tokyo_night_day"`, `"dracula"`, `"nord"`, `"gruvbox"`, `"gruvbox_light"`, `"one_dark"`, `"solarized"`.
   - Every `ship.Palette` field is populated with a non-nil opaque `color.RGBA` (`A: 0xff`), with `AccentFg` computed via Rec. 709 relative luminance (`0.2126*R + 0.7152*G + 0.0722*B >= 130` → dark ink, else light ink).
   - Unknown theme names return `*ship.Error{Kind: ship.ErrInvalid}`.
2. **Omarchy desktop integration (`omarchy.go`):**
   - Probes `$XDG_STATE_HOME/omarchy/current/theme/colors.toml` (default `~/.local/state/omarchy/current/theme/colors.toml`), then `$XDG_CONFIG_HOME/omarchy/current/theme/colors.toml` (default `~/.config/omarchy/current/theme/colors.toml`), reading sibling `theme.name` and `theme.generation` when present.
   - Supports both modern Omarchy semantic keys (`mode`, `background`, `dark_background`, `lighter_background`, `foreground`, `bright_foreground`, `muted`, `accent`, `selection`, `selection_background`, `orange`, `red`, `yellow`, `green`, `blue`, `magenta`, `cyan`) and legacy `color0`..`color15` keys, selecting a light (`catppuccin_latte`) vs. dark (`catppuccin`) fallback base from `mode == "light"` or background luminance `>= 135`, and choosing a distinct `Focus` color (`orange` → `bright_yellow` → `magenta` → `red`) whenever `focus == accent`.
   - When `theme == "omarchy"` is explicitly requested on a non-Omarchy machine, `ResolvePalette` falls back cleanly to `"catppuccin"`.
3. **Symlink-safe live watcher (`watch.go`):**
   - Polls a lightweight stat signature (`config.toml` path + mtime + size, paired with `OmarchySignature()` combining `colorsPath`, `theme.generation`, `theme.name`, and `colors.toml` mtime + size) on `opts.Interval` (`1500ms` default) until `ctx.Done()`.
   - Handles atomic symlink swaps (`omarchy theme set`) and atomic temp-file renames (`Save`) identically on Linux and macOS without `fsnotify` descriptor invalidation.
   - When `Load` or `ResolvePalette` fails after a change (e.g. user saved a syntax error in `config.toml`), `Watch` invokes `OnChange( ship.Config{}, ship.Palette{}, err )` and records the bad file's stat signature so it emits the error once per edit instead of spamming every `1500ms`.

---

## 2. Single-Writer Multiplexer Event Loop & `TerminalBackend` (`tui/app.go`)

```go
package tui

import (
	"context"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

// TerminalBackend abstracts the outer host terminal so App runs identically against
// a real controlling TTY (uv.Terminal) and deterministic headless CI buffers.
type TerminalBackend interface {
	Screen() *uv.TerminalScreen
	Events() <-chan uv.Event
	GetWinsize() (*uv.Winsize, error)
	Start() error
	Stop() error
}

// Options configures a tui.App instance.
type Options struct {
	Client      ship.CoreClient
	Reconnect   func(ctx context.Context) (ship.CoreClient, error) // Optional; redials herdr-core on EventStream drop
	Config      ship.Config
	Palette     ship.Palette
	DocName     string          // Defaults to ship.DocHerdrApp when empty
	Caller      string          // Verified same-core host terminal ID ($HC_TERMINAL_ID), or "" across sessions
	Backend     TerminalBackend // Optional; defaults to uv.ControllingTerminal() / uv.DefaultTerminal()
	NoAutoSpawn bool            // Suppresses default space/shell bootstrap on an empty session (for unit tests)
	OnReload    func() (ship.Config, ship.Palette, error)
}

type App struct { /* single-writer state owned exclusively by Run(ctx) */ }

func New(opts Options) (*App, error)
func (a *App) Run(ctx context.Context) error
func (a *App) ReloadConfig(cfg ship.Config, pal ship.Palette)
func (a *App) PushModal(m Modal)
func (a *App) PopModal(id string) bool
func (a *App) ShowToast(msg string, isError bool)
func (a *App) Execute(ctx context.Context, req ship.ControlRequest) (any, error)
```

### Single-Writer & Concurrency Invariants

1. **Exclusive state ownership & deadlock-free `post` queue:**
   - `*ship.Session`, `map[string]*paneRuntime`, the `Modal` stack, `HitMap`, `Config`/`Palette`, and `*uv.TerminalScreen` are read and mutated **exclusively** on the `App.Run(ctx)` goroutine (`outerFocused` starts `true` until a `uv.BlurEvent` arrives).
   - `ReloadConfig`, `PushModal`, `PopModal`, `ShowToast`, and `Execute` are safe to call from any goroutine (including from inside `App.Run` callbacks): `a.post(func())` uses a mutex-guarded unbounded FIFO slice (`postMu` + `[]func()` + 1-buffered `postWake chan struct{}`) rather than a bounded channel so loop-to-self posts and shutdown drains can never deadlock. `Execute` selects on its reply channel, `ctx.Done()`, and `a.done`.
2. **4ms Frame Coalescing & Zero-Idle-CPU Timers:**
   - High-frequency PTY writes (`FrameData`) never flood `a.post`: per-pane stream readers write directly into `pane.VT.Write(data)` (thread-safe under `PaneVT.mu`), grant `stream.SendCredit(uint32(len(data)))`, and trip an `atomic.Bool` dirty flag + 1-buffered `frameWake` channel when the pane is currently visible (or rang BEL).
   - `App.Run` uses a **leading-edge + trailing-edge `4ms` frame coalescer** (~250 FPS ceiling): forwarded pane keystrokes/mouse perform zero redundant pre-echo `renderFrame()` work on the input path, and the first PTY echo after `>= 4ms` idle renders immediately (`0ms` latency) while bursts coalesce at `4ms`.
   - **Zero periodic idle timers & non-clobbering freeze watchdogs:**
     - The `100ms` spinner ticker starts **only** when `cfg.AnimateSpinner` is true and at least one live terminal has `TriageState() == "working"`, and calls `Stop()` immediately when the working count drops to `0`.
     - `vt/freeze.go` exports `(p *PaneVT) SyncActive() bool` and `(p *PaneVT) ExpireTimers() bool`: `ExpireTimers` closes timed-out Mode 2026 sync (`>= cvt.SyncTimeout`) **without** calling `unfreezeLocked()` on an unexpired `1500ms` post-resize `collapseHold`, and releases `resizeUntil` only once `now.After(resizeUntil)`.
     - `DocSet` debounce/retry (`50ms` normal; `250ms..5s` backoff on failure), PTY resize debounce (`16ms`), toast expiry (`3s`), attach-hold release (`50ms` quiet / `250ms` cap → `UnfreezeViewport`), Mode 2026 sync watchdog (`1050ms` when `pane.VT.SyncActive()`, calling `ExpireTimers()`), and post-resize collapse-freeze watchdog (`1550ms`, calling `ExpireTimers()`) are all **one-shot timers** armed only while pending.
3. **Race-Free Mode 2027 Setup & Panic-Safe Outer Terminal Teardown:**
   - **Preventing `ultraviolet`'s Mode 2027 reader race:** Before `Backend.Start()`, `App.Run` MUST call `scr.SetWidthMethod(ansi.GraphemeWidth)` so `uv.Terminal`'s input-reader goroutine never concurrently mutates/flushes `scr` on a `ModeReportEvent(2027)` while `App.Run` calls `scr.Write`. `App.Run` emits DECRQM probes (`\x1b[?1016$p\x1b[?2027$p`) before enabling `\x1b[?1004h\x1b[?2027h` and querying `\x1b[16t` on the single-writer loop alongside `scr.EnterAltScreen()`, `scr.SetSynchronizedUpdates(true)`, `scr.EnableBracketedPaste()`, `scr.SetMouseEncoding(uv.MouseEncodingSGR)`, `scr.SetMouseMode(uv.MouseModeDrag)` (when `cfg.Mouse`), and `scr.SetKeyboardEnhancements(&uv.KeyboardEnhancements{DisambiguateEscapeCodes: true, ReportEventTypes: true, ReportAlternateKeys: true})`.
   - `outerCaps` records the startup DECRPM replies for `?1016` and `?2027` (`ModeReportEvent`):
     - On hosts reporting `?2027` as unsupported (`ModeNotRecognized` or `ModePermanentlyReset`, e.g. Alacritty), `outerCompositor` emits targeted `\x1b7\x1b[?7l...\x1b[?7h\x1b8` CUP re-anchors after drift-prone emoji clusters (ZWJ, skin-tone, VS16, keycap, flags, or `WcWidth != Width`) on changed rows so right borders stay aligned (zero bytes on unchanged rows or `?2027`-supporting hosts).
   - On clean detach/shutdown, `App.Run` waits (up to `500ms`) for any in-flight `DocSet` goroutines to complete and apply `MarkSaved`, performs one final synchronous `DocSet` flush for remaining `DirtyMachines()`, and only **then** cancels `bgCtx()`.
   - A `defer` guard in `App.Run` catches panics, closes all `paneRuntime` instances (`Stream.Close()`, `PaneVT.Close()`), cleans up any remaining local `/dev/shm` probe or dropped shm segments via `vt.CleanupDroppedShm`, resets `\x1b[?1004l` (and emits `\x1b[?2027l` **only** when the startup DECRPM report for `?2027` was `ModeReset`, leaving Ghostty/foot with `?2027` enabled and Alacritty/unanswered hosts untouched) + deletes host Kitty graphics (`\x1b_Ga=d,d=A,q=2\x1b\\` when outer Kitty graphics were confirmed), calls **`scr.ShowCursor()` before `scr.Reset()`**, calls `scr.Flush()` and `Backend.Stop()`, and re-panics if recovering a panic.
4. **Dynamic Outer Mouse, Cell Pixel Geometry & Kitty Keyboard Upgrade:**
   - Queries outer cell pixel geometry with `CSI 16 t` (`\x1b[16t`) on startup (`App.Run`) and every `handleWindowResize`, initializing `outerCompositor.cellPxW`/`cellPxH` from `GetWinsize()` (`Xpixel/Col`, `Ypixel/Row`, fallback `8x16`). On `uv.CellSizeEvent` (or `uv.PixelSizeEvent` fallback), updates `cellPxW`/`cellPxH`, calls `rt.vt.SetCellPixels(w, h)` and `stream.SendFacts(envDisplay(&a.pal, w, h))` on every attached runtime, clears `prevPlacements`, and marks the UI dirty.
   - When the currently focused `PaneVT` enables `?1003h` (`MouseAnyMotionEnabled()`), `App` upgrades the outer `scr` from `uv.MouseModeDrag` to `uv.MouseModeMotion`; when `?1016h` (`MousePixelEnabled()`) is active **and** the outer host confirmed `?1016` support via DECRPM (`ModeSet`, `ModeReset`, or `ModePermanentlySet`), `App` upgrades the outer mouse encoding to `uv.MouseEncodingSGRPixel` (converting outer pixel coordinates to cell coords for `HitMap`/chrome and forwarding exact pane-local pixels via `EncodeMousePixel`). On hosts that do not confirm `?1016` (unanswered, `ModeNotRecognized`, or `ModePermanentlyReset`, e.g. Alacritty), `App` stays on `uv.MouseEncodingSGR` and `encodePaneMouse` forwards cell-center coordinates. Forwards horizontal wheel (`MouseWheelLeft`/`MouseWheelRight`) when mouse tracking is active, and suppresses stray `KeyReleaseEvent`s matching the chord key pressed while `prefixArmed` (clearing any pending suppressed key on the next `KeyPressEvent`).
   - Baseline outer `KeyboardEnhancements` enables `DisambiguateEscapeCodes` and `ReportAlternateKeys` only (keeping `ReportEventTypes` off during normal shell typing so outer terminals do not double every keystroke with key-release escapes); `App` dynamically enables `ReportEventTypes` (`kittyFlags & 0x02 != 0`) and `ReportAllKeysAsEscapeCodes` + `ReportAssociatedText` (`kittyFlags & 0x08 != 0`) to match the currently focused `PaneVT`.

---

## 3. Atomic Outer-TTY Frame & Kitty Graphics Pipeline (`tui/graphics.go`)

1. **Per-pane `GraphicsSink` wrapper & `hostGraphics` (`vt.GraphicsSink` contract):**
   - `vt.HostGraphicBatch` carries `HostID uint32`, `PayloadBytes int`, and `DroppedShm []string`, and `vt.DirectPlacement` carries `ImgW, ImgH int` (source image pixel dimensions for accurate scaled-image cropping).
   - Each attached `PaneVT` receives a lightweight per-pane `paneGraphicsSink` wrapper binding `(hostGraphics, paneAddr, *vt.PaneVT)` so `hostGraphics` maps every uploaded `HostID` and byte count to its owning `*vt.PaneVT`.
   - `AllocHostID() uint32`: lock-free `atomic.Uint32` cycling through `1 .. 0x00FFFFFD` (`0x00FFFFFE` and `0x00FFFFFF` are reserved for the outer-host `t=d` and `t=s` startup capability probes). Safe to invoke while `PaneVT.mu` is held; never calls back into `PaneVT`.
   - `SendGraphics(batch vt.HostGraphicBatch)`: protected by `hostGraphics.mu` (never acquired while calling into `PaneVT`). Schedules dropped source `/dev/shm` names via a per-pane coalesced `200ms` grace queue (flushing only the owning pane's entries on `ClearAll` / `d=A`, and all entries on teardown, so a 2nd local viewer can hard-link before source unlink); unlinks any unflushed `batch.HostShmName` private hard-link immediately if dropped/unconfirmed or discarded on teardown (`CleanupOwnHostShm()` sweeps any remaining self-PID links after `backend.Stop()`); separates upload bytes (`preGfxBytes`) from image-free delete bytes (`delGfxBytes`, deleting `owners[id]` on `d=I`) for atomic put-before-delete ordering; enforces a global **512 MiB** live-placement-aware outer-host LRU budget (evicting unplaced images before placed direct or `U=1` virtual images); and marks the frame dirty.
2. **Dual Outer-Host Kitty Capability Probes (`t=d` + `t=s`) & Deferred Pane Activation:**
   - On startup when `cfg.KittyGraphics` is true, runs `vt.SweepDeadShmFiles()` to remove stale UID-owned `ship-p-<deadpid>-*`, legacy `ship-shm-probe-<deadpid>-*`, and `ship-k-<deadpid>-*` files.
   - **Keep pane Kitty graphics disabled (`KittyGraphics: false`) until `hostKittyConfirmed` is proven!** That prevents panes from falsely answering `OK` to inner Kitty graphics queries on non-Kitty hosts and prevents unbounded `preGfxBytes` buffering when no `KittyGraphicsEvent` arrives.
   - When `cfg.KittyGraphics` is true, startup emits two separate probes:
     1. Direct-payload probe `i=16777214` (`0xFFFFFE`): `\x1b_Gi=16777214,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\`. On `uv.KittyGraphicsEvent` `OK` for `i=16777214`, sets `hostKittyConfirmed = true` and calls `pane.VT.SetGraphicsConfig(true, paneSink)` on all attached panes.
     2. Separate POSIX `/dev/shm` probe `i=16777215` (`0xFFFFFF`, per `004-vt-engine` spec): creates a tiny 1×1 PNG shm object via `vt.CreateLocalShmProbe(probeName, png1x1)` and emits `\x1b_Gi=16777215,a=q,t=s,f=100;<b64(probeName)>\x1b\\` (scheduling `vt.CleanupDroppedShm(probeName)` after probe reply or `2s` timeout). Only when `uv.KittyGraphicsEvent` replies `OK` for `i=16777215` (`hostShmConfirmed = true`) does `App` enable `pane.VT.SetGraphicsShmEnabled(true)` **strictly on local panes (`machine == ""`)** — never on remote panes (`machine != ""`) and never when running over SSH where `t=d` passes but `t=s` fails!
3. **Ghost-Free Direct-Placement (`a=p`) Clipping, Natural Size, Resize Reset & Non-Destructive Occlusion:**
   - **Outer resize reset:** Because `scr.Resize(w, h)` calls `rend.Erase()` (emitting `ESC[2J` on the next `Render()`, which clears all Kitty direct placements on the outer terminal), `hostGraphics` MUST clear `prevPlacements` on every `scr.Resize` so all visible direct placements re-emit cleanly on the resized frame.
   - For every visible pane blitted in the current frame, `App` reads `pane.VT.DirectPlacementsSnapshot()` and `pane.VT.ScrollOffset()`:
     - Shifts live-screen `dp.Row` by `+scrollOffset` (on primary screen). Uses `clipNatural` (pixel-exact `SrcX/SrcY/SrcW/SrcH` + `OffsetX/OffsetY` cropping preserving `Natural: true`, omitting `c=`/`r=`) for natural-size placements, and proportional cell cropping for scaled placements.
     - Subtracts modal occluders geometrically (`tui/graphics_clip.go`), splitting partially occluded placements into non-overlapping clipped strips (up to 64 across stacked modals) with deterministic 24-bit sub-placement IDs pruned to active keys each frame instead of dropping the whole viewport on a 1-cell overlap. Toasts render on the bottom status bar row when present so they stay off pane inner rects.
     - Uses each placement's stable `vt` `SynthID` when `dp.PlacementID == 0` (falling back to `0x400000 + slotIndex`) so repeated `a=p` updates replace in place without churning sibling panes, and compares `DirectPlacement.Gen` so same-`(hostID, placementID)` delete+re-put in one frame re-emits `a=p`.
     - Compares the frame's active placements map against `prevPlacements`: vanished `(HostID, EffectivePlacementID)` entries append `vt.AppendHostDirectPlacementDeleteSeq` to `preGfxBytes` (before `scr.Render()`), while newly visible or moved placements append `\x1b[<row>;<col>H` + `vt.AppendHostDirectPutSeq` to `postGfxBytes`. Image-free deletes (`d=I`/`d=A`/evict) stay in `delGfxBytes` (emitted **after** `postGfxBytes`).
4. **Single-Write Mode 2026 Flush Order (`uv.TerminalScreen`):**
   - Draws `TabBar`, `Sidebar`/`Drawer` (when visible), `PaneLayer`, `StatusBar` (when enabled), `Modal` stack (with dimmed backdrop), and `Toast` (on bottom status bar row when visible) into `scr` (`*uv.TerminalScreen`), filling background regions with non-zero `uv.Cell`s (`Content: " ", Width: 1`) so `TerminalScreen.Render()` overwrites stale cells cleanly.
   - Keeps `scr.HideCursor()` set on `TerminalScreen` (bypassing `ultraviolet`'s un-flushed `s.rend.MoveTo` in `TerminalScreen.Flush()`) and emits explicit `DECRC`/`DECSC` (`\x1b8` before `Render()`, `\x1b7` after `Render()`) plus explicit `\x1b[<Y+1>;<X+1>H` (`CUP`) and diffed style/color/`?25h`/`?25l` directly into `scr.Write` after `scr.Render()`, `postGfxBytes`, and `delGfxBytes` so the outer cursor never lingers on background animated cells (e.g. Claude Code `/snow`).
   - Executes in exact buffer order inside one outer `?2026h..l` flush:
     1. `if hostKittyConfirmed && len(preGfxBytes) > 0 { _, _ = scr.Write(preGfxBytes) }` (uploads only)
     2. `scr.Render()` (writes minimal cell diff into `scr`'s internal buffer)
     3. `\x1b7` (save post-Render cursor/SGR)
     4. `if hostKittyConfirmed && len(postGfxBytes) > 0 { _, _ = scr.Write(postGfxBytes) }` (new/moved placements)
     5. `if hostKittyConfirmed && len(delGfxBytes) > 0 { _, _ = scr.Write(delGfxBytes) }` (placement & image deletes after puts)
     6. `writeOuterCursor(cur)` + `_ = scr.Flush()` (commits in a single Mode 2026 write).

---

## 4. `herdr-core` Synchronization, CAS Persistence & Stream Lifecycle (`tui/sync.go`, `tui/pane_runtime.go`)

1. **Race-Free Startup Bootstrap, Late Peer Discovery & Disconnect Recovery (`sync.go`):**
   - Subscribes via unfiltered `Client.Subscribe(ctx)` first so both terminal and `doc` events buffer from `InitialSeq()`.
   - Applies `session.ApplyInitial(es.InitialSeq(), es.InitialTerminals())`.
   - Fetches `Client.ListMachines(ctx)` → `session.ApplyMachines(machines)`.
   - Tracks `maxSeenDocVersion map[string]uint64` updated by every `DocNotice` emitted from `session.ApplyEvent(&ev)`, **resetting `maxSeenDocVersion[machine] = 0` whenever a peer `Machine.ID` changes or is forgotten** and capping follow-up `DocGet` refetches to `3` per burst so a replaced remote host with a lower doc version never loops infinitely.
   - Fetches `Client.DocGet(ctx, session.DocName(), machine)` for `""` and every `"connected"` peer machine. When a `DocGet` reply arrives on `a.post`, drains any queued `EventStream` notifications, calls `session.ApplyRemoteDoc(machine, snap)`, and if `snap.Version < maxSeenDocVersion[machine]` (within the 3-retry cap), schedules a follow-up `DocGet`.
   - **Late-connecting peers:** Because `herdr-core` emits `"created"`/`"doc"` events for newly connected peers without a separate machine event, whenever any incoming `ship.Event` references a non-empty machine (`ev.Machine` or `SplitAddr(ev.Terminal)`) whose `session.Doc(machine).Loaded` is `false`, `App` asynchronously triggers `Client.ListMachines` + `Client.DocGet` for that machine.
   - **Core disconnect path:** When `EventStream.Done()` closes while `ctx.Err() == nil`, `App` closes active `Stream`s (keeping `PaneVT` scrollback visible). If `opts.Reconnect != nil`, `App` displays a reconnecting toast and retries `opts.Reconnect` with capped exponential backoff (`250ms..2s`), re-running bootstrap and re-attaching live panes on success; if `opts.Reconnect == nil`, `App.Run` restores the outer terminal and returns `EventStream.Err()` cleanly.
   - **Two-phase spawn mount & placement labels:** `Client.RunTerminal` spawns terminals without pre-setting `herdr.space`/`herdr.tab`/`where` labels so passive viewers never pre-adopt `"created"` into a wrong pane/axis or blank tab before the initiating viewer commits its authoritative `LayoutDoc` (`SplitTarget`/`StackTarget` anchored on the active node and terminal ID, re-applied across concurrent CAS `ErrConflict` reloads while preserving focus on any pane the user switched to during the save); `PendingLabelSyncs` dispatches `SetLabels` (`herdr.space`, `herdr.tab`, `where`) once `DocSet` commits cleanly (`!md.Dirty`). If a target tab or space vanished while `RunTerminal` was in flight, mounting falls back to creating a fresh tab or space so the shell is never orphaned. Conflict retry exhaustion preserves `pendingSpawns` so a subsequent reload/save still mounts and commits the spawn. On shutdown, `waitInFlightDocSavesAndFlush` sends best-effort fallback `SetLabels` for any already-mounted uncommitted spawns so the next `ship` adopts them on startup; quitting while `RunTerminal` itself is still in flight leaves the terminal unlabelled (still accessible in `HERD`) until mounted.
2. **Optimistic-CAS `DocSet` Backoff & `PendingLabelSyncs`:**
   - Debounces `session.DirtyMachines()` writes (`50ms` timer) using `session.SnapshotForSave(machine)` → async `Client.DocSet`.
   - On success: `notice := session.MarkSaved(machine, saveGen, newVer)`, resets backoff to `50ms`, refetches if `notice != nil`, and re-arms save if newer local mutations kept `Dirty == true`.
   - On `ship.IsErrorKind(err, ship.ErrConflict)` (up to 3 consecutive retries per burst): fetches authoritative `Client.DocGet` and applies `session.ForceApplyRemoteDoc(machine, snap)` (preserving viewer-local `FocusOrder` and re-running orphan adoption), surfacing a toast if conflicts persist beyond 3 retries.
   - On non-conflict RPC errors: calls `session.AbortSave(machine, saveGen)` (which leaves `Dirty == true` so remote docs remain safely deferred), displays an error toast on the initial failure, and **re-arms the save timer with capped exponential backoff (`250ms` → `500ms` → `1s` → `2s` → `5s`)** until `DocSet` succeeds.
   - Deduplicates in-flight `session.PendingLabelSyncs()` per terminal address before dispatching async `Client.SetLabels`.
3. **Stream Attachment, Self-Attach `ErrRefused`, Hidden-Pane Credits & `'size'` Event Sync (`pane_runtime.go`):**
   - Attaches live, non-lost mounted terminals via `Client.Attach` (`ResizeNotifications: true`, `History: uint32(cfg.ScrollbackLines)`, `Caller: opts.Caller`, `Display: &display`).
   - **Self-attach `ErrRefused` guard:** Root `error.go` defines `ErrRefused ErrorKind = "refused"`. When `Client.Attach` returns `ship.IsErrorKind(err, ship.ErrRefused)` (e.g. a layout tile points at `opts.Caller`), `App` marks that pane permanently self-refused (no retry loop) and renders a clean placeholder (`"[current ship host terminal — self-attach suppressed]"`).
   - Wires `pane.VT.DrainReplies` to `stream.SendAutomaticInput` (when `stream.SupportsAutomaticInput()`, else drops without resetting `draft_wait`) and `pane.VT.SetGraphicsReplyHandler` to `stream.SendAutomaticInput` (falling back to `stream.SendInput` only on older cores lacking automatic input).
   - **Hidden/stacked pane credit rule:** Attached panes on inactive tabs or inactive `NodeStack` slots keep their stream reader goroutine active (`pane.VT.Write(ev.Data)` + `stream.SendCredit(uint32(len(ev.Data)))`) while skipping `Blit`, ensuring `herdr-core` never stalls PTY output or withholds exit `FrameClose` frames.
   - **Empty-reason `FrameClose` & remote `"removed"` reconciliation:** Refreshes `Client.ListMachines(ctx)` asynchronously whenever a remote terminal emits `"removed"` or an empty-reason `FrameClose` so `Session` only flushes `pendingRemotePrunes` when the host is confirmed `"connected"` with matching `Machine.ID`. Re-attaches automatically (`Resumed: true`) upon `"restarted"` events.
   - **Authoritative `'size'` event & multi-viewer PTY resize:** Because `herdr-core` (`0.1.23`) lets the last-active viewer set PTY size and broadcasts changes via `Event{Type: "size", Terminal: addr, Data: {cols, rows}}` rather than `FrameResize`, whenever a `"size"` event (or `FrameResize`) reports `(cols, rows)` differing from `pane.VT.Size()`, `App` resizes **only** the local emulator (`pane.VT.FreezeForResize()` + `pane.VT.ResizeWithFreeze(int(cols), int(rows))`, **never** echoing `stream.Resize` back on an incoming size event, which would feedback-loop with in-flight resizes). Conversely, when the viewer owns size (`outerFocused == true`, or unfocused and not yielded to another peer) and the layout resizes/splits/closes/zooms (or the user actively types while focused), `App` claims the tile's inner dimensions via `FreezeForPendingResize(innerCols, innerRows)` + `stream.Resize(uint16(innerCols), uint16(innerRows))` + `ResizeWithFreeze(innerCols, innerRows)`. Unfocused viewers that have yielded to another peer (`ownedByOther || remoteSizeYielded`) suppress local reflow and remote `stream.Resize` until focused again.

---

## 5. Composable Surfaces, `HitMap`, Input Modes & `ship.Controller` (`tui/surface.go` .. `tui/controller.go`)

### 5.1 `Surface`, `Modal` & `HitMap` Contracts (`tui/surface.go`, `tui/hitmap.go`)

```go
type Surface interface {
	Draw(scr uv.Screen, area uv.Rectangle, hits *HitMap) *uv.Cursor
}

type Modal interface {
	Surface
	ID() string
	HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool)
	HandlePaste(ev uv.PasteEvent) bool
}
```

- **`HitMap`:** Cleared before every frame's `Draw` pass. Surfaces register `OnClick`, `OnWheel`, `OnDrag` (`OnMove`/`OnEnd` latched across the pointer drag lifetime), and `OnPaneBody`. Hit lookup walks registered regions in **reverse registration order** (topmost Z first); pushing a `Modal` registers a full-screen backdrop hit region before calling `modal.Draw`, automatically isolating underlying surfaces from stray clicks/scrolls.

### 5.2 Bento Card Chrome Surfaces (`tui/topbar.go`, `tui/sidebar.go`, `tui/herd.go`, `tui/drawer.go`, `tui/panes.go`, `tui/statusbar.go`)

1. **`TabBar` (3-row rounded Bento box at `Y = 0..2`, collapsing to 1 row in ultra-short windows):**
   - Left: `<<` / `>>` left-sidebar toggle (no vertical `│` separator wall), sliding active-visible window of tabs (active tab highlighted on its 1-row label background with clickable `×` close button, `[Z]` suffix when zoomed), and `+` new-tab button.
   - Right: `<<` / `>>` right-drawer toggle (no vertical separator wall; mode and triage badges live on the bottom `StatusBar`).
2. **Left Accordion Column — `SPACES` & `HERD` (`W = cfg.SidebarWidth` at `X = 0`, 2-col right drag gutter resizing within `[18, 60]`):**
   - Independent rounded cards aligned with `TabBar` at `Y = 0`, with no horizontal `├───┤` divider below card headers and 1-row top/bottom (omitted below 20 rows) plus 1-column left/right inner padding. Active and cursor rows use `ActiveRowBg` and `CursorRowBg` fills (`>= 18` RGB distance, zero left `▎` bars).
   - **`SPACES` (`SPACES N + <`):** workspace pinning via `toggle_pin_space` / `*` (persisted on `ship.Space.Pinned`). When `>= 1` space is pinned, renders collapsible `PINNED (N)` (with `★`) and `OTHERS (M)` headers; ungrouped when none are pinned. 3-level expandable tree (`Group` → `Workspace` → `Tab` → `Pane`, each nested level `+2` cols, backed by `spacesTreeState`): clicking `▸`/`▾` toggles expansion in place, `l`/`Right` expands or steps into the first child (previewing leaves), `h`/`Left` collapses or jumps to parent (folding the box on desktop at root collapsed rows), `Enter` toggles groups or activates space/tab/pane and exits to the pane (`SHIP` on mobile), and `*` pins/unpins the owning workspace. Highlights the active pane or its closest collapsed ancestor with `ActiveRowBg`. `panelModeHints(panelSpaces)` includes `{"*", "pin"}`.
   - **`HERD` (`HERD N <`):** collapsible `PINNED (N)`, `AGENTS (N)`, and `TERMINALS (N)` sections with inline parenthesized muted counts (no far-right duplicate group count; category icon aligned above item triage glyphs, right-aligned collapsed `! N` alert rollup, active-section highlight when collapsed without horizontal `───` leader rules, and sub-agent tree nesting). Clicking or pressing `Enter` focuses or mounts the terminal and advances `herdr.seen`.
3. **Right Accordion Column — `FILES` & `CHANGES` Drawer (toggled via `prefix+f`, `prefix+d`, `prefix+e`, or Tab Bar `<<`/`>>`):**
   - **`FILES`:** async `os.OpenRoot`-confined workspace file tree for the active local pane's `cwd` (including decoded local `file://` OSC 7 paths), supporting folder expand/collapse, wheel/keyboard navigation, `@` file referencing, `e` editor spawn, `Shift+O` OS opener, and live master-detail preview into the in-app **`FILES` Viewer** (`fileViewerState` on `drawerState`, powered by `preview/`):
     - **Desktop (`>= 110` cols):** `[SHIP Panes] | [FILES list] | [FILE VIEWER]` (`SPACES`/`HERD` stays visible at `>= 140` cols and auto-tucks at `110..139` cols without mutating `cfg.SidebarVisible`).
     - **Tablet (`80..109` cols):** `[FILES list (24–26 cols)] | [FILE VIEWER]` across the body; `Esc` closes viewer and restores `SHIP` panes + PTY sizes.
     - **Mobile (`< 80` cols or `layout_mode = "mobile"`):** full-screen single viewer with clickable `[← Back]` pill (`Esc`/`Backspace`/`h` returns to `FILES`).
     - Supports inline `/` filtering in `FILES` and `CHANGES` (independent per-panel case-insensitive substring queries over `relPath`/`name` and `path`/`code`; captures all keys/pastes while editing before prefix/direct binds; `Enter` locks filter while clicks, `hjkl`, `Enter`, `l`, `@`, `e`, `Shift+O`, reveal, and scroll operate on the filtered slice; live RHS preview when viewer is open; clickable `×` clear button; first `Esc` clears filter, second leaves panel; cleared on folder/remote switch) and inline `/` content search in `FILE VIEWER` Source/Text/Code/Dir modes (toast in Rendered mode or on Image/Binary; live case-insensitive grapheme-column match highlights cached by `(gen, wrapW, wrapOn, sourceMode, query)` with `>= 4.5` active contrast and `>= 3.0` other-match contrast; auto-jump from pre-search cursor; `Enter` locks for `n`/`N` wrap-around navigation; clickable `×` clear; first `Esc` clears search, second closes viewer; recomputes on `w` wrap toggle; clears on `v` into Rendered mode or file switch).
     - **`CHANGES` diff reviewer & multi-file review comments (`005h`):**
       - Runs `git --no-optional-locks -c core.fsmonitor=false -C <cwd> status --porcelain=v1 -b -z -uall` (`128 KiB`, `200` entries, `2s` timeout, `WaitDelay=200ms`) with `repoRoot` (`--show-toplevel`) and `prefix` (`--show-prefix`), tracking 2-byte `XY` status (`hasStaged`, `hasUnstaged`, `oldPath` for `R`/`C`).
       - Renders uncommitted files and collapsible parent folders (expanded by default; root files stay at depth `0`; dirs sorted first; green `??` when all descendants untracked; `(N)` count and aggregated comment badge). Folder rows toggle/preview summaries on `Enter`/click and open externally on `Shift+O`; file rows open the `DIFF` viewer on `Enter`/`l`/click, live-preview on `j`/`k`/`g`/`G`, reveal in `FILES` on `f`, send `@<displayPath> ` on `@`, open editor on `e`, open externally on `Shift+O`, and send collected comments on `Shift+S`.
       - `preview.ReadGitDiff` runs `git --literal-pathspecs --no-optional-locks -c core.fsmonitor=false -C <repoRoot> diff --no-ext-diff --no-textconv --no-color --unified=3 [--cached]` (`256 KiB` / `4000` lines / `2s` timeout / `WaitDelay=200ms`), splitting strictly on `\n` (never bare `\r`, dropping the single trailing newline), resetting `inHunk` on new `diff --git`/`diff --cc`/`diff --combined` boundaries, detecting binary diffs strictly on pre-hunk headers, rendering mode-only changes, CRLF indicators, `UU` combined diffs (`@@@`), and untracked files (synthesized `+` diff via `ConfinedPath`, symlinks/FIFOs/trailing-slash nested repos refused cleanly), normalizing invalid UTF-8 to `U+FFFD` before stripping ASCII/C1 control chars and expanding tabs.
       - `DIFF` viewer (`panelDiffViewer`, mutually exclusive with `FILE VIEWER`, reusing `computeLayoutWithViewer` across Desktop/Tablet/Mobile with compact clickable `[←]`/`[+]`/`[Send N]` pills on narrow `<= 60` col headers) lands on the first hunk/change line, provides dual old/new gutters, `GreenSubtle`/`RedSubtle` chroma lines with `ensureContrast >= 4.5` (and visible `>= 12` RGB tint separation from `CanvasBg`), `>= 3.0` footer contrast, `]`/`[` hunk jumps, `w` wrap preserving line metadata, `/` in-diff grapheme-safe search (invalidated on comment mutations), `V`/`Space`/drag selection, `@` exact new-file refs (subfolder `../` relative paths, never `:L0`, `ValidateRefPath`), `e` editor (`+newLine`; closes diff viewer and exposes panes on mobile/tablet), `Shift+O` external opener, `r` refreshing git status + diff, and single-flight 1-slot `loadSem` loading.
       - Multi-file `diffCommentStore` is keyed by `repoRoot` so review comments persist across file switches, `cd` within/between repos, tab/pane switches, and temporary remote workspace switches (`c`/`[+Comment]` add/edit up to `500` sanitized runes on commentable diff lines only, refusing meta headers with a toast; unfinished drafts survive click-away until saved or `Esc`-canceled; `d` delete; wrapped inline comment cards; header `[Send N]`/`[Clear]` pills; `CHANGES` per-file/folder badges). `[Send N]`/`Shift+S` (supporting both legacy `'S'` and Ghostty/Kitty `'s'+ModShift`) requires a live active pane with an active stream and **bracketed paste (`?2004h`) enabled** before sending all comments deterministically sorted in one `EncodePaste` call (never `:L0`), clearing only that `repoRoot`'s store on success, moving focus to `panelNone` (closing mobile/tablet viewer), and toasting confirmation; otherwise refuses with an error toast and keeps comments intact.
     - Supports `v` (`[Rendered | Source]`) for Markdown (`charm.land/glamour/v2` rendered asynchronously off-loop with zero raw `#`/` ``` ` syntax, no line-number gutter, cached by `(gen, width, dark)`; `v` toggles raw line-numbered source) and HTML (converted via `HTMLToMarkdown` into GFM Markdown and rendered through the same `glamour/v2` pipeline with emoji disabled, Markdown punctuation escaped, SVG/canvas-only notice suggesting `b`/`Shift+O`, table caps of `32` cols / `4096` cells, `128 KiB` Markdown output cap, and a `2s` decoupled render timeout / pre-glamour wide-table guard that releases `loadSem` and falls back to Source mode with a toast; SGR parsing strips ASCII/C1 control chars and expands `\t`), `b` (`[Browser]`) for local HTML when `terminal-browser` is in `PATH` (re-verified via `ConfinedPath`), `w` (`[Wrap]`, default ON on mobile, wrap-cached by `(gen, width, wrap, sourceMode)`), **unwrapped horizontal scrolling & interactive 1-row scrollbar** in both `FILE VIEWER` and `DIFF VIEWER` (`tui/viewer_hscroll.go`, `hScrollState` on `viewerCache`/`diffCache`: shown directly above the footer when unwrapped, not Rendered/Image/Binary, `maxLineWidth > viewWidth`, and `inner.Dy() >= 5` — at short heights `< 5` the scrollbar hides while keyboard horizontal scrolling still works; reserves `bodyRows = inner.Dy() - 2` so `G` stays visible above scrollbar/footer and hitboxes never collide; `◂`/`▸` ±4 cols, track click page left/right and thumb grab-without-jump/drag scrub via `OnDrag`, `HitMap.OnHWheel` over body and scrollbar row for `MouseWheelLeft`/`Right` and `Shift+WheelUp/Down` preserving pane passthrough for `terminal-browser`; keyboard `l`/`Right`, `h`/`Left` scrolling left while `offset > 0` before returning to list, `0`/`$`, `H`/`L` / `Shift+Left`/`Shift+Right` half-page; resets on wrap/source/staged/file switch/`close()`; grapheme-safe slicing with 1-cell padding for straddling wide glyphs, aligned search highlights, auto-scroll on `/` and `n`/`N` preferring `startCol` for matches wider than `viewWidth`, `Esc` restoring `originHOffset`, and `col +N` footer tag), `V`/`Space`/drag visual line selection + `@`/`[@Ref]` (plain `@<relPath> ` and no `+line` in Rendered mode; exact 1-based `@<relPath>:L<start>[-L<end>] ` and `+line` in Source/Code/Text modes; refuses control/C1 characters in filenames), `Tab`/`Shift+Tab` between `FILES` and `FILE VIEWER`, `G`/`End` bottom jump, `r` reload, Kitty PNG image rendering via `hostGraphics` (aspect-preserving, clipped/occluded/deleted/rehydrated) with 24-bit half-block `'▀'` fallback, `e`/`b` spawning a new tab and moving keyboard focus to `panelNone` (closing viewer on mobile/tablet), `Shift+O` detached OS opener (`Setsid: true`), and automatic close/clear on folder change or remote workspace switch. Every span enforces `>= 3.0` WCAG contrast against its actual row background.
   - **`CHANGES`:** async bounded `git --no-optional-locks -c core.fsmonitor=false -C <cwd> status --porcelain=v1 -b -z` list with `Enter` reveal-in-`FILES`.
4. **`PaneLayer` (`SolveActiveTabSeam` rounded cards) & Shell Exit Lifecycle:**
   - **Tab labels & program detection:** Tabs 1–9 display compact `index:name` (no space after colon, e.g. `1:agy`, `2:ship2-dev`, `3:bash`; empty fallback shows `1`, not `1:1`; tabs 10+ omit the index prefix). Resolution order: explicit non-digit `tb.Name` → shared `resolvePaneShortLabel` (`herdr.title` / `term.Name` → detected program short name → `DisplayName()`) → tab number.
   - **Scrollback mode & Kitty alternate keys:** `keyEventCandidates` applies `ShiftedCode` only when `ModShift` is held so Kitty `ReportAlternateKeys` unshifted keys (`prefix+[`, `prefix+/`, `prefix+5`/`8`/`9`) never collide with shifted chords (`prefix+{`, `prefix+?`, `prefix+%`/`*`/`(`). Entering `scroll_mode` clears `panelFocus`, refuses alt-screen/nil panes with a toast (`"Scrollback unavailable in alternate screen"`), renders a `SCROLL` / `SCROLL +N` badge on the active pane card's top border (visible even with `status_bar = false` or on mobile), accepts `Ctrl+U`/`Ctrl+D` alongside `u`/`d`/`PgUp`/`PgDn`/`j`/`k`/`g`/`G`, and always routes mouse wheel to `rt.vt.ScrollBy` while active.
   - Renders each visible pane inside a 4-sided rounded card (`Palette.Focus` border when focused, `Palette.Accent` when a side panel holds focus) with top-left program icon/name, top-right terminal address, draggable shared-seam borders (`HitMap.OnDrag` → `session.ResizeDivider`), and clickable `NodeStack` union tab strips with compact `s<index>:<label>` pills (explicit node `Title` → `resolvePaneShortLabel` → local terminal ID, e.g. `s1:agy`, `s2:ship2-dev`, `s3:bash`, rendered only for stacks with `>= 2` members; 1-child `NodeStack` containers stay preserved in `tree.go` `Flatten` for `herdr-app` compatibility while omitting the header strip and returning the top row to the pane card and PTY height).
   - Blits `PaneVT.Blit` into the card's inner `uv.Rectangle` with `DimInactive: cfg.DimInactivePanes && !isFocused`.
   - When a mounted non-`Keep` terminal finishes via clean exit (`exit 0`), interactive login shell exit (`exit`/`Ctrl+D`, where arguments after `argv[0]` are only `-l`/`-i`/`-il`/`-li`/`--login`), or external kill/signal/close, `App` auto-closes its mounted pane (calling `RemoveTerminal` only for mounted interactive shells so unmounted background `hc` jobs and `Rm: false` layout persistence across daemon restarts remain intact), deletes any `Space` whose last tab closed, and exits `ship` cleanly when the very last `Space` closes.
   - Non-shell commands exiting non-zero (or `Keep == true` terminals) stay mounted and overlay a non-destructive 1-row recovery banner at the bottom of `IsLost()` or `"finished"` panes (`Enter`: respawn shell in place; `x`: close pane) without obscuring scrollback.
5. **`StatusBar` (1-row full-width bottom bar when `cfg.StatusBar` is true; always visible on mobile when `height >= 5`):**
   - Desktop: displays active mode pill (`PREFIX`, `RESIZE`, `SCROLL +N`, `SPACES`, `HERD`, `FILES`, `CHANGES`), dynamic bound-key hints clipped only on whole-hint boundaries, active workspace/cwd path, and global `HERD` attention badges (`! N` clickable via `actionJumpAttention`).
   - Mobile (`layout_mode = "mobile"`, or `"auto"` when `width < 80`): shows 6 clickable filled-background menu pills (`[⠖ N] [! N] [● N] [SEARCH] [FILES] [CHANGES]`, using a 4-tier width-fit cascade down to color-coded numeric `[N]` + `SRC`/`FIL`/`CHG` and `gap = 0` fallback; active pill uses `Focus` bg + `modePillFg(Focus)` bold `>= 4.5` contrast, non-zero inactive triage pills use bold `Blue`/`Red`/`GreenOnSubtle` on `Blue`/`Red`/`GreenSubtle` `>= 4.5`, zero-count triage pills use `pal.Blue`/`pal.Red`/`pal.Green` on `ChipBg` `>= 4.5` bold in compact numeric Tiers 3–4 / `>= 3.0` in glyph Tiers 1–2, inactive panels use `ChipBg` + `>= 3.0`). All 6 pills are strictly mutually exclusive (at most one active pill at any time): the matching triage pill highlights active only when `boardModal` is the topmost modal on that bucket (none active on `IDLE`) and `[SEARCH]` highlights active when `*hubModal` is open; tapping a triage pill expands and jumps to the top of that section (clearing any filter text/focus, dismissing modals covering a buried `boardModal`, and toggling closed only when `boardModal` is topmost on that expanded bucket). `SPACES` remains reachable via `prefix+w`, `prefix+(`/`)`, `[SEARCH]`, and `Tab`/`Shift+Tab`. When `prefixArmed`, `resizeMode`, or `scrollMode` is active, temporarily displays the mode bar and restores the menu bar on exit.

### 5.2b Mobile Responsive Single-View Mode (`layout_mode`, `tui/mobile.go`)

- `ship.Config.LayoutMode` (`layout_mode` TOML key, validated in `Decode`/`Encode`): `"auto"` (default: mobile when `0 < width < 80`), `"desktop"`, or `"mobile"`. Adjustable live via the `set_layout_mode` action (`mode` arg, or cycle `auto -> mobile -> desktop`).
- Driven directly by `panels.focus` (zero duplicate state) with **only one view** shown above the bottom mobile menu bar:
  - `panelNone` → **`SHIP`**: compact Tab Bar (omitting desktop `<<`/`>>` sidebar/drawer toggles) + full-width active pane card. Walks the active tab's `tb.Root` tree in-order across all leaves (including stacked, zoom-hidden, and short-screen-clipped panes), projects only the active leaf full-width without mutating `LayoutDoc` or `zoomNodeByTab`, sizes the focused pane PTY to that full-width rect, displays a clickable `1/N` pane-cycle badge in the card header, and makes `prefix+h/j/k/l` cycle sibling leaves + resize PTY (`prefix+h/k` previous, `prefix+j/l` next).
  - `panelSpaces`, `panelHerd`, `panelFiles`, `panelChanges` → full-height unfolded rounded card (no fold chevron; `h`/`Left` never collapses the card itself, while `FILES` directory collapse/parent nav stays intact; `drawer.maybeRefresh()` runs whenever `drawerOpen` OR mobile shows `FILES`/`CHANGES`). Whenever `panels.focus != panelNone` (on desktop or mobile), paste is ignored so bytes never execute in an unfocused or hidden pane. On mobile while a panel has focus (pane hidden), `prefix+x` (`close_pane`) and `prefix+shift+x` (`close_tab`) return to `SHIP` instead of closing the hidden pane or tab; toasts drawn over the bottom menu bar absorb clicks.
- Switching away from `SHIP` skips `drawPaneLayer` so `hostGraphics.computePlacementDiff` clears visible Kitty placements and restores them when returning to `SHIP`.
- `prefix+w/a/f/d` (and `toggle_sidebar` → `SPACES`) toggle the panel vs. `SHIP` and `prefix+e` toggles `FILES` vs. `SHIP` without mutating desktop `SidebarVisible`, `drawerOpen`, or fold flags; `resize_mode` is ignored on mobile and any active `resizeMode` auto-exits when entering mobile mode (via window resize, `set_layout_mode`, or config reload); `Tab`/`Shift+Tab` rotates across `SPACES → AGENTS → Search → Keybinds → Settings → FILES → CHANGES → SPACES` (keeping `SPACES` directly reachable alongside `prefix+w`; `Ctrl+Tab`/`Ctrl+Shift+Tab`/`Alt+1..3` stay inside the 3 hub tabs, and key capture still blocks `Tab`); `Esc`/`q` returns to `SHIP`; clicking/`Enter` on a `SPACES` or `HERD` row returns to `SHIP`; `CHANGES` reveal switches to `FILES`. Resizing back to `>= 80` cols restores the untouched desktop Bento layout and split PTY sizes (and widening from mobile `FILES`/`CHANGES` when desktop `drawerOpen == false` returns focus to `panelNone`).

### 5.3 Keyboard Modes, Kitty/Legacy Parity, Mouse Selection & `close_pane` Rules (`tui/input.go`, `tui/actions.go`)

1. **Kitty vs. Legacy Shifted Key Parity:**
   - Keymap matching normalizes `uv.KeyPressEvent` across both Kitty keyboard protocol (`Code: 'r', Mod: ModShift, ShiftedCode: 'R'`) and legacy xterm input (`Code: 'R', Text: "R", Mod: 0`, or shifted punctuation `?`, `{`, `}`, `"`, `%`, `*`) so `prefix+shift+r`, `prefix+?`, `prefix+{`, and `prefix+}` match identically in every terminal.
2. **Input Dispatch & 64-Key Burst Coalescing:**
   - Priority order: topmost `Modal` → armed `prefix+` chord (`prefix+<prefix>` sends literal prefix key; `Esc` cancels) → sticky `ResizeMode` (`h/j/k/l`/arrows resize `±2` cells, `Shift+` `±6` cells, `=` equalizes, `Esc`/`Enter`/`q` exits) → `ScrollMode` (`j/k`/arrows/`u`/`d`/`PgUp`/`PgDn`/`g`/`G`, `q`/`Esc` snaps to bottom and exits) → `SidebarFocus` (`j/k`/arrows, `Tab` section toggle, `Enter` select, `*` pin, `u` mark seen; **`005i` dismiss rules:** on desktop/tablet, `Esc` in `FILES`/`CHANGES` peels one layer at a time — cancel active filter edit → clear locked `/` filter → close open `FILE VIEWER`/`DIFF` viewer keeping panel focus & resizing panes → hide right drawer (`drawerOpen = false`) & focus `panelNone`; `Esc` in `SPACES`/`HERD` hides left sidebar (`SidebarVisible = false`) & focuses `panelNone`; plain `q` (no active modifier beyond lock bits `CapsLock`/`NumLock`/`ScrollLock`, ignoring `Shift`/`Ctrl`/`Alt`/`Super`/`Meta`/`Hyper`) immediately closes any open viewer/diff & hides that sidebar/drawer in a single PTY resize and focuses `panelNone`; on mobile, after clearing any active filter layer, `Esc`/`q` on all 4 panels close any open/hidden viewer or diff and return directly to `panelNone` in one press without mutating desktop `SidebarVisible`/`drawerOpen`; the same plain `q` rule (ignoring lock bits `CapsLock`/`NumLock`/`ScrollLock`) also applies in `FILE VIEWER` and `DIFF`; status bar shows context-aware `Esc clear` / `Esc close` / `Esc/q hide`) → direct global keybinds → active `PaneVT`.
   - Consecutive pane keystrokes queued in `Backend.Events()` coalesce (up to 64 events / 4 KiB) into a single `Stream.SendInput` call; typing into a scrolled-up primary-screen pane snaps `ScrollToBottom()` first.
   - Focusing a terminal or sending human input to it checks `term.ShouldAdvanceSeen(term.Turn)` and asynchronously updates `LabelSeen` via `Client.SetLabels`.
3. **Mouse Forwarding vs. Scrollback & OSC 52 Copy:**
   - Inside a pane's inner viewport, left-click focuses the pane. When `!Shift` and `pane.VT.MouseTrackingEnabled()` (or wheel under alt-screen `?1007h`), forwards `pane.VT.EncodeMouse(ev, col, row)` via `Stream.SendInput`.
   - Otherwise, wheel scrolls `pane.VT.ScrollBy(±3)`, and left-drag selects text (`WordBoundsAt` on double-click, `LineBoundsAt` on triple-click), copying non-empty `ExtractSelection` text to the outer terminal clipboard via OSC 52 (`\x1b]52;c;<base64>\x07`) on release.
4. **Safe `close_pane` / `close_tab` / `delete_space` Terminal Disposition:**
   - Unmounts target node(s) from `Session` (recording `dismissed` and dirtying `LayoutDoc`) and closes attached `paneRuntime` streams.
   - For each closed terminal `addr`:
     - If `addr == opts.Caller` (our own host terminal in the same session!): **never kills** the process — defers clearing placement labels (`herdr.space: ""`, `herdr.tab: ""`, `where: ""`) via `Client.SetLabels` until after the machine's `DocSet` commits (canceling the clear if re-mounted before commit, and re-applying pending closes across CAS conflicts) so peer viewers never race ahead and re-label it. `Session.PendingLabelSyncs()` skips any machine with `md.Dirty || md.inFlightGen != 0 || md.knownRemoteVersion > md.Version`.
     - Otherwise (including `term.Keep == true`): when `term.Keep && term.IsLive() && !term.IsLost()`, calls `Client.SetKeep(ctx, addr, false)` best-effort first so `herdr-core` does not auto-recover it on signal death, then unconditionally calls `Client.KillTerminal` (if `IsLive() && !IsLost()`) followed by `Client.RemoveTerminal` using a non-canceled short shutdown-safe timeout (`disposeRPCTimeout`) so closing the last pane still completes cleanly during quit. (`shouldAutoCloseFinished` still keeps crashed/finished `Keep == true` panes mounted with their recovery banner when not explicitly closed.)
   - **Target space selection when mounting unmounted live terminals (`focusOrMountTerminal`):**
     1. Exact clean folder match (`filepath.Clean(sp.Folder) == filepath.Clean(cwd)`, non-empty): prefer the active space on `machine` (`activeM == machine`) if it matches, else the first matching space on `machine`.
     2. Otherwise, if the active space is on `machine` (`activeM == machine && activeSpaceID != ""`) and exists in `md.Doc.Spaces`, mount into `activeSpaceID`.
     3. Otherwise fall back to `md.Doc.Spaces[0].ID` (or create a `"herd"` space if empty).

### 5.4 Live `ship.Controller` Contract (`tui/controller.go`)

`App.Execute(ctx, req)` marshals `ship.ControlRequest` onto the single-writer event loop and returns:
- `Op == "ping"`: `map[string]any{"ok": true}`
- `Op == "status"`: deterministic `StatusSnapshot` struct (`ActiveMachine`, `ActiveSpaceID`, `ActiveTabID`, `ActiveNodeID`, `ActiveTerminal`, `Zoomed`, `SidebarVisible`, `Theme`, `SpaceCount`, `TerminalCount`)
- `Op == "do"`: executes `req.Action` with `req.Args` through the same action dispatcher used by keybindings (`split_right`, `split_down`, `stack_pane`, `unstack_pane`, `new_tab`, `close_tab`, `select_tab`, `new_space`, `select_space`, `focus_left/down/up/right`, `focus_terminal`, `toggle_zoom`, `equalize_panes`, `toggle_sidebar`, `close_pane`, `reload_config`, `toast`, `detach`), returning `*ship.Error{Kind: ship.ErrInvalid}` on unknown ops/actions.

---

## 6. Initial Binary Entrypoint (`cmd/ship/main.go` → `bin/ship2`)

```text
bin/ship2 [--session <name>] [--socket <path>] [--config <path>] [--theme <name>] [--doc <name>] [--version]
```

1. **Flags & Environment Isolation:**
   - `--session` / `-s`: target `HC_SESSION` passed to `hc.ConnectOptions.Session` (e.g. `bin/ship2 --session ship-v2-dev`).
   - `--socket`: explicit Unix socket path passed to `hc.ConnectOptions.Socket`.
   - `--config` / `-c`: config file path (defaults to `toml.DefaultPath()`).
   - `--theme`: runtime theme override passed to `toml.ResolvePalette`.
   - `--doc`: layout document key (`herdr-app` default, or `ship-layout`).
   - `--version` / `-v`: prints `ship <version>` (`v2.0.0-dev` default; stamped builds with `-ldflags "-X main.version=... -X main.commit=... -X main.buildDate=..."` print `ship <version> (<commit>, <buildDate>)`) and exits `0`.
2. **Verified Cross-Session `Caller` Guard (`resolveCaller`):**
   - Matching `herdr-core`'s own `client.rs` (`terminal_id()`), `resolveCaller` compares the target core socket (from `--socket`, `--session`, `$HC_SOCKET`, `$HC_SESSION`, or ambient default) against `$HC_TERMINAL_SOCKET`, retaining `$HC_TERMINAL_ID` **only** when the target socket resolves to `$HC_TERMINAL_SOCKET` (and `GetTerminal` confirms ownership), and stripping `Caller` to `""` whenever `--session`, `HC_SESSION`, `--socket`, or `HC_SOCKET` redirects `ship` to another daemon.
3. **Startup, Reconnect Wiring & Live Config Watch:**
   - Loads `toml.Load` (on `ErrInvalid` at startup, prints a formatted error + hint to `stderr` and exits `2`), resolves `toml.ResolvePalette`, dials `hc.Connect` with a `10s` handshake timeout, passes a `Reconnect` closure calling `hc.Connect` into `tui.Options`, launches `toml.Watch` in a background goroutine wired to `app.ReloadConfig` / `app.ShowToast`, and runs `app.Run(sigCtx)`.

---

## 7. Verification Criteria

1. **`toml/` Unit Suite (`toml/toml_test.go`):**
   - Missing `config.toml` default fallback; round-trip `Save` (`0700` dir, `0600` file) + `Load`; unknown TOML key & invalid chord `*ship.Error{Kind: ship.ErrInvalid}`; partial `[[keybinds]]` override & `action = "none"` unbind; all built-in palettes non-nil RGB + contrast `AccentFg`; `LoadOmarchyPaletteFrom` (modern semantic + legacy `color0`..`color15` + light/dark auto-detection + distinct `Focus`); and `Watch` live reload across atomic symlink swaps and invalid-edit error recovery without goroutine leaks.
2. **`tui/` Headless Deterministic Suites (`app_test.go`, `render_test.go`, `input_test.go`):**
   - `HeadlessBackend` (`*uv.TerminalScreen` over capture buffer) + `mock.CoreClient`:
     - Race-free bootstrap when `EventStream` emits a newer `"doc"` version while initial `DocGet` is in flight; first-run empty-session space/shell bootstrap; `ErrConflict` CAS `DocSet` reload-retry via `ForceApplyRemoteDoc`; and `PendingLabelSyncs` deduplication.
     - Hidden-tab and inactive-`NodeStack` attached panes continue draining `FrameData` and sending `SendCredit` while off-screen.
     - Mode 2026 atomic frame output verification: unconfirmed outer host suppresses `\x1b_G` APCs; `uv.KittyGraphicsEvent` confirms host support, rehydrates retained images, enables `/dev/shm` `t=s` only on local (`machine == ""`) panes, assigns non-zero synthetic `p=` IDs to unnamed direct `a=p` placements, clips/suppresses direct placements under modals, and wraps `\x1b7` + `postGfxBytes` + `\x1b8` cleanly inside `\x1b[?2026h ... \x1b[?2026l`.
     - `PaneVT` post-resize collapse freeze stays intact across `> 100ms` (not broken prematurely before `1500ms`) and releases cleanly on dense redraw or after the `1550ms` one-shot watchdog; zero-idle-CPU spinner ticker stops when working count hits `0`.
     - `NodeStack` containing a split `NodeRow` subtree renders a single union stack tab strip across `unionRect.Y`; `HitMap` routes tab clicks, sidebar clicks, split-divider drags, scrollback wheel, double/triple-click selection + OSC 52 copy, Kitty vs. legacy shifted prefix chords (`prefix+shift+r`, `prefix+?`, `prefix+{`), and `close_pane` `Keep`/`Caller` safety (`Caller` and `Keep == true` terminals are never killed).
     - `App.Execute` (`ping`, `status`, `do`) exercises `ship.Controller` concurrently under `-race`.
3. **Isolated Live `herdr-core` End-to-End Test (`tui/live_hc_test.go`) & `cmd/ship` Tests (`cmd/ship/main_test.go`):**
   - Spins up a dedicated temporary `HC_SESSION` (`ship-v2-tui-test-<pid>` with isolated temp `XDG_STATE_HOME`/`XDG_RUNTIME_DIR` and `HC_SOCKET=""`, leaving the user's `default` session untouched), boots `tui.App` with a real `hc.Client`, verifies initial shell spawn + PTY output blitting into `TerminalScreen`, splits a second pane via `Execute("do", "split_right")`, sends keystrokes, verifies persisted `herdr-app` `LayoutDoc` via `DocGet`, detaches cleanly, and stops only the temporary test daemon.
   - `mise exec -- task build` produces `bin/ship2`, `mise exec -- task check` (including `arch_test.go` AST struct/method budgets and `.golangci.yml` structural guards) passes with `0` issues across Linux and `darwin/arm64`, and `mise exec -- task test:e2e` verifies real Ghostty Kitty graphics, multi-viewer resize stability, and agent TUI rendering inside an isolated headless Wayland session.
