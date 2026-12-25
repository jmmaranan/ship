# Implementation Plan — `003-hc-client` (`hc/` Wire Client, `mock/` & `HC_SESSION` Isolation)

## Goal

Implement the 9-byte framed `herdr-core` wire transport and OpenRPC 1.3.2 JSON-RPC client (`hc/`) alongside deterministic in-memory contract doubles (`mock/`), verified against both an in-process framed fake server and an isolated scratch `HC_SESSION` per [spec.md](file:///home/jmmaranan/workspace/ship/specs/003-hc-client/spec.md) ([sequence diagram](file:///home/jmmaranan/workspace/ship/specs/003-hc-client/diagram.html), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md)).

> [!IMPORTANT]
> **Hard `HC_SESSION` Isolation Policy (003 Onward):** Tests and dogfood runs must **never** touch the user's live `default` `herdr-core` session. `hc.Connect` will pass `hc connect --session <name>` and strip inherited `HC_TERMINAL_SOCKET`, `HC_TERMINAL_ID`, and `HC_SCOPE` whenever targeting a non-ambient session; `task test` will scrub ambient `HC_*` variables and pin `HC_SESSION=ship-v2-test`; `hc/live_test.go` will spin up a per-test `ship-v2-test-<rand8>` inside an isolated `0700` `/tmp/sh-hc-*` `XDG_RUNTIME_DIR`/`XDG_CONFIG_HOME` and tear it down via `server.stop`; and `taskfile.yaml` will establish `HC_DEV_SESSION=ship-v2-dev` (`task hc:stop-dev`) for all manual/agent E2E testing going forward. Zero Git commits will be created until `t9v` stamps **FINAL LGTM** and the Commander approves.

---

## File & Dependency Topology

```mermaid
flowchart LR
  subgraph Root["Root Domain (package ship)"]
    SVC["service.go (CoreClient, Stream, EventStream, Controller)"]
    TERM["terminal.go (Terminal, Machine, Template, Display)"]
    ERR["error.go (Error, ErrorKind)"]
  end

  subgraph HC["hc/ Subpackage (stdlib + ship)"]
    WIRE["hc/wire.go (~130 LOC)"]
    HERR["hc/error.go (~110 LOC)"]
    CONN["hc/connect.go (~180 LOC)"]
    CLI["hc/client.go (~360 LOC)"]
    STR["hc/stream.go (~380 LOC)"]
    RPC["hc/rpc.go (~330 LOC)"]
  end

  subgraph Mock["mock/ Subpackage (stdlib + ship)"]
    MCORE["mock/core.go (~420 LOC)"]
    MSTR["mock/stream.go (~260 LOC)"]
  end

  subgraph Tests["Verification & Isolated HC_SESSION Harness"]
    WT["hc/wire_test.go (~160 LOC)"]
    CT["hc/client_test.go (~560 LOC)"]
    LT["hc/live_test.go (~210 LOC)"]
    MT["mock/mock_test.go (~280 LOC)"]
  end

  WIRE --> ERR
  HERR --> ERR
  CONN --> CLI
  CONN --> HERR
  CLI --> WIRE
  CLI --> STR
  CLI --> SVC
  STR --> WIRE
  STR --> SVC
  RPC --> CLI
  RPC --> TERM
  MCORE --> SVC
  MSTR --> SVC
  WT --> WIRE
  CT --> RPC
  LT --> CONN
  LT --> RPC
  MT --> MCORE
  MT --> MSTR
```

| File | Est. LOC | Responsibility | Allowed Imports |
| :--- | ---: | :--- | :--- |
| `taskfile.yaml` | ~155 | Set `BIN: bin/ship2`; extend `layout:check` for `hc/` & `mock/`; scrub `HC_SOCKET` + `HC_*` in `task test`; add `HC_DEV_SESSION=ship-v2-dev` (`hc server status`/`stop`) | — |
| `hc/wire.go` | ~130 | `HeaderSize=9`, `MaxPayload=16MiB`, `InitialWindow=256KiB`, `EncodeFrame` (no panic), zero-alloc stack control writes, `ReadFrame`, resize/credit LE codecs | stdlib + `ship` |
| `hc/error.go` | ~110 | JSON-RPC `error.data.kind`/`hint` → `*ship.Error`, fallback JSON-RPC code mapping, transport/framing/context error wrappers | stdlib + `ship` |
| `hc/connect.go` | ~180 | `ConnectOptions`, `ResolveBinary`, Unix socket dial, `hc connect [--session S]` bridge, cross-session `HC_TERMINAL_*`/`HC_SCOPE` env scrubbing, 64 KiB stderr cap, clean child reap | stdlib + `ship` |
| `hc/client.go` | ~360 | `Client`, single-`bufio.Reader` `hello` handshake (`1 MiB` line cap), channel-`0` `Call`, `readLoop` demux, bounded `earlyFrames`, cancelled-`Attach`/`Subscribe` orphaned-channel `FrameClose`, `Close` | stdlib + `ship` |
| `hc/stream.go` | ~380 | `Stream` & `EventStream` non-blocking FIFO `pumpLoop`s, `close(Events())` strictly before `close(Done())`, `Err()`, `EventStream` partial-line + post-delivery credit conservation, defensive clones | stdlib + `ship` |
| `hc/rpc.go` | ~330 | All 24 `ship.CoreClient` methods (`Subscribe`, `Attach`, `Terminal.*`, single & `>1 MiB` chunked `PutFile` + `put_abort`, `Templates`, `Machine.*`, `DocGet`/`DocSet` null guard/`DocDelete`) | stdlib + `ship` |
| `hc/wire_test.go` | ~160 | Frame round-trips, `>MaxPayload` `ErrInvalid`, truncated header/payload `ErrIO`, `testing.AllocsPerRun == 0` on fixed control frames | stdlib + `ship` + `hc` |
| `hc/client_test.go` | ~560 | Fake framed server (`net.Pipe` + `/tmp/sh-hc-*` Unix socket): `hello` edge cases, coalesced post-`hello` frame, `earlyFrames`, orphaned-channel close, unknown kind `7`, backpressure & `>256 KiB` `"missed"` line, all 24 RPCs & error kinds | stdlib + `ship` + `hc` |
| `hc/live_test.go` | ~210 | Isolated scratch `HC_SESSION` (`ship-v2-test-<rand8>`) + `/tmp/sh-hc-*` (`0700`) `XDG_RUNTIME_DIR`/`XDG_CONFIG_HOME`, anti-`default` guard, `server.stop` teardown, live `hc` E2E smoke test | stdlib + `ship` + `hc` |
| `mock/core.go` | ~420 | Race-safe stateful + hook-overridable `mock.CoreClient` (in-memory terminals, machines, templates, CAS docs + null/`>1 MiB` `ErrInvalid`, defensive clones) | stdlib + `ship` |
| `mock/stream.go` | ~260 | `mock.Stream`, `mock.EventStream`, and `mock.Controller` matching `Events()`-before-`Done()`, `Err()`, non-blocking unread `Close()`, and frame recording | stdlib + `ship` |
| `mock/mock_test.go` | ~280 | Contract parity tests exercising `mock.*` against every `service.go` behavioral invariant | stdlib + `ship` + `mock` |

---

## Implementation Steps

### Step 0 — Harden `taskfile.yaml` (`layout:check` DAG & `HC_SESSION` Test/Dev Isolation)
- Extend `task layout:check` so `./hc` and `./mock` (and their tests) are mechanically verified to import **only** Go stdlib and `github.com/jmmaranan/ship` (no cross-imports between `hc` and `mock`, and zero external module dependencies).
- Configure `HC_SESSION` safety guardrails in `taskfile.yaml` for `003` and all future milestones:
  - Set `env:` on `task test`: `HC_SESSION: ship-v2-test`, `HC_TERMINAL_SOCKET: ""`, `HC_TERMINAL_ID: ""`, `HC_SCOPE: ""` so test runs launched from inside a live `ship-herdr` agent pane (`t9s`/`t9v`) can never fall back to `/run/user/$UID/herdr-core/default.sock`.
  - Add `vars: HC_DEV_SESSION: '{{.HC_DEV_SESSION | default "ship-v2-dev"}}'` and helper tasks `hc:status-dev` / `hc:stop-dev` (`HC_TERMINAL_SOCKET="" HC_TERMINAL_ID="" HC_SCOPE="" hc -- ...` / `HC_SESSION={{.HC_DEV_SESSION}} hc server stop`) for isolated interactive/agent testing going forward.

### Step 1 — Framed Wire Codecs & Error Translation (`hc/wire.go`, `hc/error.go`)
- Implement 9-byte little-endian `[u32 channel][u8 kind][u32 length]` encoding/decoding in `hc/wire.go`:
  - Return `*ship.Error{Kind: ship.ErrInvalid}` on `len(payload) > MaxPayload` (`16 MiB`) — never panic.
  - Provide stack-buffer (`[13]byte`) zero-allocation writer helpers for `FrameCredit` (`4B`), `FrameResize` (`4B`), `FrameFocus` (`1B`), and empty `FrameClose` (`0B`).
  - Map clean between-frame `io.EOF` to `*ship.Error{Kind: ship.ErrUnavailable, Err: io.EOF}` and truncated headers/payloads or `length > MaxPayload` to `*ship.Error{Kind: ship.ErrIO}`.
- Implement `hc/error.go`:
  - Decode JSON-RPC `error` (`code`, `message`, `data.kind`, `data.hint`) into `*ship.Error` (`Kind: ship.ErrorKind(data.kind)` with JSON-RPC code fallback when `data.kind == ""`).
  - Provide `wrapContextErr`, `wrapUnavailableErr`, `wrapIOErr`, and `invalidErr` helpers ensuring every error leaving `hc/` is a `*ship.Error`.

### Step 2 — Subprocess/Socket Connection & `hello` Upgrade (`hc/connect.go`, `hc/client.go`)
- Implement `ResolveBinary` (`PATH` first, then `~/.local/bin/hc`, `/opt/homebrew/bin/hc`, `/usr/local/bin/hc` for `"hc"`; missing binary → `ship.ErrHCMissing` with hint) and `Connect(ctx, ConnectOptions)`:
  - Direct Unix socket dial when `opts.Socket != ""`.
  - Managed `exec.Command(bin, args...)` bridge when `opts.Socket == ""`: pass `["connect", "--session", opts.Session]` when `opts.Session != ""`, set `HC_SESSION=<opts.Session>`, **strip inherited `HC_TERMINAL_SOCKET`, `HC_TERMINAL_ID`, and `HC_SCOPE`** whenever `opts.Session` differs from ambient `os.Getenv("HC_SESSION")`, apply `opts.ExtraEnv` overrides, cap `Stderr` at `64 KiB`, and reap the child inside a `sync.Once` `closer`.
- Implement `NewClient(ctx, r, w, closer)` and multiplexed `Client`:
  - Create a single `*bufio.Reader` (`64 KiB`) shared across `hello` and `readLoop()` so binary frames coalesced immediately behind the `hello` `\n` are preserved.
  - Negotiate `hello` (`generation: 1, framed: true, features: ["resize_notifications", "automatic_input"]`) with a `1 MiB` line cap and immediate `closer()` abort on `ctx.Done()`; return `ship.ErrNeedsFramed` if `!hello.Framed`.
  - Implement channel-`0` `Call`, `readLoop` demuxer (ignoring unknown future frame kinds `>= 7`), bounded `earlyFrames` (`<= 4096` frames and `<= 512 KiB` per channel), and `abandonedOpen` tracking so a `ctx`-cancelled `Attach` or `Subscribe` automatically sends `FrameClose` if `herdr-core` subsequently allocates a channel for that request ID.

### Step 3 — Non-Blocking `Stream` & `EventStream` Pumps (`hc/stream.go`)
- Implement `hc.Stream` (`ship.Stream`):
  - Mutex-guarded FIFO queue `q` fed by `readLoop` + dedicated `pumpLoop` goroutine whose `defer` finalizes `err`, calls `close(s.events)` **first**, and `close(s.done)` **second**.
  - Idempotent, non-blocking `Close()` closing `s.stopCh`, sending empty `FrameClose` once if needed, and awaiting `<-s.done` without requiring any reader on `Events()`.
  - Deep-cloned `TerminalSnapshot()`, `FrameAutomaticInput` fallback to `FrameData` when `!SupportsAutomaticInput()`, `ErrInvalid` on `0` cols/rows `Resize`, and `ErrUnavailable` on writes after close.
- Implement `hc.EventStream` (`ship.EventStream`):
  - Newline-JSON parser over `FrameData` (`MaxEventLineBytes = 8 MiB` guard → `ErrIO` + `FrameClose`).
  - 1:1 byte-credit conservation: immediately credits incomplete trailing multi-frame bytes and blank lines (so `> 256 KiB` `"missed"` snapshots never stall mid-line), while crediting completed event lines in `pumpLoop` **after** `es.events <- ev` succeeds (so stalled consumers trigger `herdr-core` `"missed"` backpressure rather than unbounded queue growth).
  - Deep-cloned `InitialTerminals()` and identical `close(Events())`-before-`close(Done())` teardown.

### Step 4 — All 24 `ship.CoreClient` RPC Methods (`hc/rpc.go`)
- Implement every `CoreClient` method per Section 5 of [spec.md](file:///home/jmmaranan/workspace/ship/specs/003-hc-client/spec.md):
  - `HelloInfo`, `Subscribe` (unfiltered `{}`), `ListTerminals`, `GetTerminal`, `RunTerminal`, `ReadTerminal`, `Attach`, `Send`, `SendKeys` (non-nil `keys`, returns `Turn`), `Interrupt`, `KillTerminal`, `RemoveTerminal`, `SetKeep` (explicit `keep` bool), `SetLabels` (non-nil `labels` map).
  - `PutFile`: validates non-empty `terminal` and `len(data) <= 8 MiB` (`ErrInvalid`), sanitizes basename, uses single `terminal.put` for `<= 1 MiB` or remote `<machine>/<id>`, and uses `1 MiB` chunked `put_begin`/`put_chunk`/`put_finish` with best-effort `2s` `put_abort` on failure for local `> 1 MiB` payloads.
  - `ListTemplates`, `ListMachines`, `AddMachine`, `ConnectMachine`, `RenameMachine`, `RemoveMachine`.
  - `DocGet`, `DocSet` (pre-marshals `value`, rejecting `nil`, JSON `null`, or `> 1 MiB` locally with `ship.ErrInvalid` before touching the wire; marshals `version: 0` without `omitempty`), and `DocDelete` (`"value": null` at `version`).

### Step 5 — Deterministic Contract Doubles (`mock/core.go`, `mock/stream.go`)
- Implement `mock.CoreClient` with thread-safe in-memory state (terminals, machines, templates, subscribers, streams, and per-`(machine, name)` versioned docs enforcing CAS `ship.ErrConflict` and null/`> 1 MiB` `ship.ErrInvalid`) plus per-method `*Func` override hooks and defensive cloning across all inputs/outputs.
- Implement `mock.Stream`, `mock.EventStream`, and `mock.Controller` obeying the identical `Events()`-before-`Done()`, `Err()`, non-blocking unread `Close()`, and frame-inspection contracts.

### Step 6 — Unit, Fake-Server, Isolated Live `HC_SESSION` & Mock Parity Tests
- **`hc/wire_test.go`:** Frame boundary tests, `MaxPayload` rejection, truncated reads, LE codecs, and `0`-alloc check on fixed control frames.
- **`hc/client_test.go`:** Deterministic fake server over `net.Pipe()` and short `/tmp/sh-hc-*` Unix sockets (never `t.TempDir()`, avoiding macOS's 104-byte `sun_path` limit) testing handshake errors, coalesced post-`hello` frames, `earlyFrames`, cancelled-`Attach` orphaned-channel `FrameClose`, unknown frame kind `7`, unread full-buffer `Stream.Close()`, `EventStream` credit stall + `> 256 KiB` `"missed"` line, chunked `PutFile` + `put_abort`, `DocSet` null rejection, and all 24 RPC methods & error kinds.
- **`hc/live_test.go`:** Skips cleanly only if `hc` is not installed; otherwise creates an isolated `0700` `/tmp/sh-hc-*` directory for `XDG_RUNTIME_DIR` and `XDG_CONFIG_HOME`, connects with `Session: "ship-v2-test-" + randHex`, **fatals immediately if session is `"default"` or matches ambient `HC_SESSION`**, exercises `Subscribe`, `RunTerminal`, `Attach` I/O + credit + resize + close, `DocGet`/`DocSet`/`DocDelete` + `ErrConflict`, and `ListTemplates`, and stops the scratch daemon via `server.stop` + removes `/tmp/sh-hc-*` in `t.Cleanup`.
- **`mock/mock_test.go`:** Verifies `mock.CoreClient`, `mock.Stream`, `mock.EventStream`, and `mock.Controller` against the identical `service.go` contract assertions.

### Step 7 (Optional / Deviation Sync) — Reconcile Specs & Design Diagram
- Sync [spec.md](file:///home/jmmaranan/workspace/ship/specs/003-hc-client/spec.md), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md), `plans/003-hc-client/plan.md`, and [diagram.html](file:///home/jmmaranan/workspace/ship/specs/003-hc-client/diagram.html) if any signature or invariant is refined during implementation or `t9v` peer review.

---

## Verification Gate

All checks run via `taskfile.yaml` (with `HC_SESSION` isolated from `default`) and must exit `0`:

```sh
mise exec -- task check
```
