# ship

A fast Go terminal UI and CLI workspace controller for [`herdr-core`](https://github.com/herdrdev/herdr-core) (`hc`).

`ship` arranges persistent local and remote `herdr-core` terminals into workspaces (`SPACES`), tabs, split and stacked panes, an agent triage sidebar (`HERD`) and Kanban board (`AGENTS`), a built-in code/diff reviewer (`FILES` / `CHANGES`), and a scriptable per-session CLI.

---

## Features

- **Persistent multi-machine workspaces:** Interoperates directly with `herdr-core` (`hc`) layouts (`herdr-app` schema), multi-viewer attachment (`--takeover` and automatic standby promotion), and remote SSH peer machines (`prefix+m`).
- **i3-style pane layouts & Kitty graphics:** Splits, stacks, zoom, resize mode, synchronized output (DEC Mode 2026), Kitty graphics virtualization with zero-copy Linux `/dev/shm` hard-links, SGR-Pixel mouse (`?1016h`), and native `terminal-browser --split` host socket integration (`TERMINAL_BROWSER_TERMINAL_SOCKET`).
- **Agent triage & Board (`prefix+i`):** Live OSC 7501 status tracking across `BLOCKED`, `WORKING`, `DONE`, and `IDLE` agents in a Desktop 4-column Kanban, Tablet 2×2 grid, or Mobile Vertical Accordion, with `/` search, seen/unseen toggle (`u` / `Shift+U`), and pinning (`*`).
- **Built-in `FILES` & `CHANGES` reviewer:** Confined file tree and Markdown/HTML/syntax/image previewer (`FILE VIEWER`), plus uncommitted `git` diff reviewer (`DIFF VIEWER`) with multi-file review comments delivered safely via bracketed paste (`?2004h`).
- **Unified Tabbed Dialog (`prefix+ctrl+p` / `prefix+?` / `prefix+,`):** `[ Search ]`, `[ Keybinds ]` (live chord capture and alternate bindings), and `[ Settings ]` (13 built-in themes + live Omarchy theme sync).
- **Responsive Mobile mode:** Automatic `< 80`-column or forced mobile layout with `[SPACES] [AGENTS] [SEARCH] [FILES] [CHANGES]` bottom menu bar and full `Tab` / `Shift+Tab` rotation.
- **Scriptable CLI & shell completions:** `ship ls` (with headless `hc` fallback), `status`, `do`, `commands`, `focus`, `split`, `tab`, `ws`, `toast`, `completion {bash,zsh,fish}`, and `--skill`.

---

## Requirements

- [`herdr-core`](https://github.com/herdrdev/herdr-core) (`hc`) installed on `PATH` (or `~/.local/bin/hc`)
- Linux or macOS terminal emulator (tested with Ghostty, foot, and Alacritty)
- Go 1.27+ (if building from source)

---

## Installation

### Prebuilt Release Archives

Download the latest tarball for your platform (`linux`/`darwin`, `amd64`/`arm64`) and `checksums.txt` from [GitHub Releases](https://github.com/jmmaranan/ship/releases), verify the SHA-256 checksum, and place `ship` on your `PATH`.

### Build from Source

```sh
go install github.com/jmmaranan/ship/cmd/ship@latest
```

Or from a local checkout:

```sh
git clone https://github.com/jmmaranan/ship.git
cd ship
go build -trimpath -o ship ./cmd/ship
```

---

## Quick Start

```sh
# Launch the TUI against the default herdr-core session
ship

# Launch against a named session
ship --session dev

# Take over control-socket ownership from another viewer on the same session
ship --session dev --takeover
```

### Common Keybindings (default prefix: `Ctrl+Space`)

| Chord | Action |
| :--- | :--- |
| `prefix+ctrl+p` | Open Search & Commands tab |
| `prefix+?` | Open Keybinds tab |
| `prefix+,` | Open Settings tab |
| `prefix+i` | Toggle Agent Board |
| `prefix+t` | Launch `hc` template or shell |
| `prefix+m` | Open Machines (connect / add / rename / remove) |
| `prefix+c` / `prefix+n` / `prefix+p` | New / next / previous tab |
| `prefix+1`..`9` | Switch to tab 1–9 |
| `prefix+\|` / `prefix+-` | Split right / split down |
| `prefix+z` | Toggle pane zoom |
| `prefix+r` | Enter resize mode |
| `prefix+[` / `prefix+/` | Enter scroll mode / scrollback search |
| `prefix+w` / `prefix+a` / `prefix+f` / `prefix+d` | Toggle `SPACES` / `HERD` / `FILES` / `CHANGES` |
| `prefix+q` | Detach (terminals keep running in `hc`) |

### CLI Examples

```sh
ship ls                                    # Spaces, tabs, panes (headless fallback if no TUI)
ship status                                # Active space/tab/pane and control socket info
ship split -v -- htop                      # Split right and run a command
ship tab --name work                       # Open a new tab in the caller/active space
ship ws new api --cwd ~/code/api           # Create a new space
ship focus t7                              # Focus terminal t7 (or ws:<name>, tab:<idx>, alert)
ship toast "Build finished"                # Show a floating toast in the live TUI
ship completion zsh                        # Generate shell completions (bash, zsh, fish)
ship --skill                               # Print the embedded runtime guide for coding agents
```

---

## Configuration

Configuration lives at `~/.config/ship/config.toml` (override with `--config <path>`) and reloads automatically on save. Theme palettes, prefix key, sidebar/layout preferences, and keybindings can also be edited live inside `prefix+,` (**Settings**) and `prefix+?` (**Keybinds**).

---

## Development

See [AGENTS.md](./AGENTS.md) and [specs/](./specs/README.md) for architecture rules, TUI design specifications, and verification gates:

```sh
mise exec -- task build     # Build local binary to bin/ship2
mise exec -- task check     # fmt, layout/AST budgets, vet, lint, gosec, govulncheck, race tests, cross-builds
mise exec -- task test:e2e  # Isolated headless Sway + Ghostty E2E suite
```

---

## License

Licensed under the [Apache License, Version 2.0](./LICENSE).
