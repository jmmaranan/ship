# Security Policy

## Supported Versions

Security fixes are applied to the latest release series on `main`.

| Version | Supported |
| --- | --- |
| `main` / latest `v0.x` release | Yes |
| Older releases | No |

## Reporting a Vulnerability

Please **do not** report security vulnerabilities through public GitHub issues, pull requests, or discussions.

Instead, report vulnerabilities privately via **GitHub Private Vulnerability Reporting**:

- Open a private security advisory at: <https://github.com/jmmaranan/ship/security/advisories/new>

Include as much of the following as you can to help us reproduce and assess the issue:
- Affected component (`vt/`, `tui/`, `hc/`, `control/`, `termbrowser/`, `preview/`, `toml/`, or `cmd/ship/`)
- Affected commit SHA or `ship --version` output
- OS, architecture, and host terminal (if relevant)
- Minimal proof-of-concept steps or input sequence and observed impact

## Response & Disclosure Process

- We aim to acknowledge private reports within **72 hours** and provide an initial triage assessment once reproduced.
- We coordinate fixes privately via the security advisory before publishing a release and advisory notice.

## Security Boundaries & Threat Model Notes

- **Untrusted terminal output (PTY bytes):** Programs running inside panes (including `cat`, `curl`, `ssh`, and coding agents) are treated as untrusted output producers; the VT engine (`vt/`) and preview parsers (`preview/`) enforce bounded allocations, cluster lengths, and Kitty graphics memory budgets.
- **Local control & `termbrowser` IPC:** Unix control sockets (`control/`, `termbrowser/`) and local state/activity logs (`$XDG_STATE_HOME/ship/`) are restricted to private user-owned directories (`0700`) and files (`0600`) under a same-user trust boundary.
