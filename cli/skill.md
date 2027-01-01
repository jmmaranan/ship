# ship v2 — Runtime Workspace Controller

Use `ship` to inspect, focus, split, organize, and notify panes inside the active `ship` TUI session.

## Rules
- Prefer `ship` subcommands over raw socket calls.
- Output defaults to JSON when stdout is piped; pass `--text` for human output or `--json` to force JSON on a TTY.
- Exit codes: `0` ok, `1` runtime/unavailable, `2` usage/invalid arguments.

## Common Commands
- `ship ls` — List spaces, tabs, panes, and unmounted live terminals (works headless when no TUI is attached).
- `ship status` — Show active space, tab, pane, layout mode, zoom, modal, and socket state.
- `ship focus <target>` — Focus a terminal (`t7`, `host/t7`), pane ID, `ws:<target>`, `tab:<target>`, agent name, or `alert`.
- `ship split [-v|-h|--left|--right|--up|--down] [--size 0.2..0.95] [--cwd dir] [--no-focus] [--] [cmd...]` — Split the caller/active pane.
- `ship tab [--name label] [--cwd dir] [--space target] [--no-focus] [--] [cmd...]` — Open a new tab.
- `ship ws <new|ls|select|rename|pin|close> ...` — Manage workspaces (alias: `workspace`).
- `ship toast [--error] <message>` — Show a toast banner in the live TUI.
- `ship do <action> [--k v ...] ['{...}']` — Run any TUI action directly (e.g. `toggle_zoom`, `open_notifications`, `open_errors`, `set_layout_mode`, `reload_config`).
- `ship commands` — List supported `ship do` actions and arguments offline.
- `ship completion <bash|zsh|fish>` — Emit shell completion script.
- `ship skill` / `ship --skill` — Print this embedded runtime guide.
