# 003: `herdr-core` Framed Wire Client (`hc/`) & Contract Mocks (`mock/`)

## Objective

Implement the multiplexed 9-byte framed `herdr-core` wire protocol and JSON-RPC 2.0 client subpackage (`hc/`, implementing `ship.CoreClient`, `ship.Stream`, and `ship.EventStream`), alongside deterministic in-memory test doubles (`mock/`, implementing `ship.CoreClient`, `ship.Stream`, `ship.EventStream`, and `ship.Controller`).

Both subpackages depend **only on the Go standard library and root `package ship`** (`go.mod` continues to carry zero external `require` directives), and every `.go` file stays `<= 800` LOC.

This specification builds on **[001-core-domain/spec.md](../001-core-domain/spec.md)** and **[002-i3-layout-tree/spec.md](../002-i3-layout-tree/spec.md)** and follows the inward dependency DAG in **[project-layout.md](../project-layout.md)**. For the protocol handshake, early-frame race handling, and credit flow-control sequence, see **[diagram.html](./diagram.html)**.

---

## Scope & Files to Create

```text
/home/jmmaranan/workspace/ship/
├── taskfile.yaml           (extend layout:check to enforce subpackage import DAG for hc/ and mock/)
├── hc/
│   ├── wire.go             (9-byte frame header codecs, zero-alloc control frames, resize/credit LE helpers)
│   ├── error.go            (JSON-RPC error envelope & transport/protocol/context -> *ship.Error translation)
│   ├── connect.go          (ConnectOptions, Unix socket dial, `hc connect` bridge, ResolveBinary, stderr cap)
│   ├── client.go           (Client, plain->framed hello handshake, channel-0 RPCs, readLoop demux, earlyFrames)
│   ├── stream.go           (Stream & EventStream non-blocking FIFO pumpLoops, credit conservation, teardown)
│   ├── rpc.go              (all 24 ship.CoreClient RPC methods verified against hc-schema.json)
│   ├── wire_test.go        (unit tests for frame boundaries, MaxPayload, zero-alloc control frames, LE codecs)
│   ├── client_test.go      (fake framed server tests: handshake, earlyFrames, orphan close, backpressure, RPCs)
│   └── live_test.go        (optional scratch HC_SESSION integration smoke test when `hc` binary is installed)
└── mock/
    ├── core.go             (stateful + hook-overridable mock.CoreClient with CAS docs & null-rejection parity)
    ├── stream.go           (mock.Stream, mock.EventStream, and mock.Controller obeying service.go contracts)
    └── mock_test.go        (contract parity tests verifying every service.go invariant on mock doubles)
```

### Package & Dependency Rules

1. **Inward-only imports (`task layout:check`):**
   - Root `package ship` imports Go stdlib only.
   - `github.com/jmmaranan/ship/hc` and `github.com/jmmaranan/ship/mock` (and their tests) import **only** Go stdlib packages and `github.com/jmmaranan/ship` (neither imports the other or any future sibling subpackage).
2. **Typed domain errors everywhere:**
   - Every non-nil `error` returned by `hc/` (`Connect`, `NewClient`, `CoreClient` methods, `Stream` methods, `Stream.Err()`, `EventStream.Err()`) MUST be a `*ship.Error` (wrapping underlying `ctx.Err()` or I/O causes so `errors.Is` / `ship.ErrorKindOf` work seamlessly). Raw wire errors, `io.EOF`, or untyped `fmt.Errorf` values never leak across the `hc/` boundary.
3. **No auto-installer network execution in `hc/`:**
   - Unlike v1's `install.go`, `hc/` is strictly a local IPC/subprocess transport adapter and MUST NOT download or pipe remote shell scripts (`net/http` + `sh`). Missing `hc` binaries surface cleanly as `*ship.Error{Kind: ship.ErrHCMissing}` with an installation hint.

---

## 1. Framed Wire Protocol (`hc/wire.go`)

After the initial 1-line JSON `hello` exchange switches the transport into framed mode, both directions of the byte stream carry 9-byte little-endian frames matching `herdr-core/src/wire.rs`:

```text
+-------------------+---------------+-------------------+-------------------------+
| channel (uint32)  | kind (uint8)  | length (uint32)   | payload (length bytes)  |
| bytes 0..3 (LE)   | byte 4        | bytes 5..8 (LE)   | bytes 9..9+length       |
+-------------------+---------------+-------------------+-------------------------+
```

### Constants & Types

```go
package hc

const (
	// HeaderSize is the fixed 9-byte little-endian frame header length.
	HeaderSize = 9
	// MaxPayload caps a single wire frame payload at 16 MiB (matching herdr-core).
	MaxPayload = 16 << 20
	// InitialWindow is herdr-core's initial per-channel byte credit grant (256 KiB).
	InitialWindow = 256 << 10
	// MaxPutBytes is herdr-core's maximum raw upload size for terminal.put* (8 MiB).
	MaxPutBytes = 8 << 20
	// MaxPutChunkBytes is herdr-core's maximum raw chunk size for terminal.put_chunk (1 MiB).
	MaxPutChunkBytes = 1 << 20
	// MaxDocBytes is herdr-core's maximum serialized JSON value size for doc.set (1 MiB).
	MaxDocBytes = 1 << 20
	// MaxEventLineBytes bounds a single incomplete JSON event line in EventStream (8 MiB).
	MaxEventLineBytes = 8 << 20
)

// Frame is one decoded wire message on channel (0 = JSON-RPC control, >=1 = stream/events).
type Frame struct {
	Channel uint32
	Kind    uint8
	Payload []byte
}
```

### Framing Functions & Hot-Path Rules

- `EncodeFrame(channel uint32, kind uint8, payload []byte) ([]byte, error)` — Rejects `len(payload) > MaxPayload` with `*ship.Error{Kind: ship.ErrInvalid, Op: "hc.EncodeFrame"}` (**never panics**). Allocates a single `HeaderSize + len(payload)` buffer and writes `[u32 LE channel][u8 kind][u32 LE length][payload]`.
- **Zero-allocation fixed control frames:** Writing `ship.FrameCredit` (`4` bytes), `ship.FrameResize` (`4` bytes), `ship.FrameFocus` (`1` byte), or an empty `ship.FrameClose` (`0` bytes) formats directly into a stack `[13]byte` array under `writeMu` and issues a single `w.Write(buf[:9+n])` call with zero heap allocations.
- `ReadFrame(r io.Reader) (Frame, error)` — Reads the 9-byte header via `io.ReadFull`:
  - Clean `io.EOF` before byte `0` of a header returns a `*ship.Error{Kind: ship.ErrUnavailable, Op: "hc.ReadFrame", Err: io.EOF}`.
  - Mid-header `io.ErrUnexpectedEOF`, `length > MaxPayload`, or mid-payload `io.ErrUnexpectedEOF` returns `*ship.Error{Kind: ship.ErrIO, Op: "hc.ReadFrame", Err: err}`.
  - Allocates a dedicated `payload := make([]byte, length)` per non-empty `FrameData` so downstream `StreamEvent.Data` receivers own their slice without aliasing.
- `EncodeResizePayload(cols, rows uint16) [4]byte` & `DecodeResizePayload(payload []byte) (cols, rows uint16, err error)` — Little-endian `[u16 cols][u16 rows]`.
- `EncodeCreditPayload(n uint32) [4]byte` & `DecodeCreditPayload(payload []byte) (uint32, error)` — Little-endian `uint32`.
- **Forward-compatible frame kinds:** Any unknown `frame.Kind` (e.g. future `7 = SIZE_CONTROL`) on channel `0` or an attached channel `>= 1` MUST be silently ignored without closing the stream or failing `readLoop`.

---

## 2. Connection, Subprocess Bridge & `hello` Handshake (`hc/connect.go`, `hc/client.go`)

### Connection Options & `ResolveBinary`

```go
// ConnectOptions configures how Connect reaches a herdr-core daemon.
type ConnectOptions struct {
	// Socket dials an explicit Unix domain socket path instead of spawning `hc connect`.
	Socket string
	// Session sets HC_SESSION when spawning `hc connect` (starting the session daemon if needed).
	Session string
	// HCBinary overrides the `hc` executable path or name (defaults to "hc").
	HCBinary string
	// ExtraEnv appends KEY=VALUE overrides when spawning `hc connect`.
	ExtraEnv []string
}

func ResolveBinary(bin string) (string, bool)
func Connect(ctx context.Context, opts ConnectOptions) (*Client, error)
func NewClient(ctx context.Context, r io.Reader, w io.Writer, closer func() error) (*Client, error)
```

1. **Direct Unix Socket (`opts.Socket != ""`):**
   - Dials via `net.Dialer{}.DialContext(ctx, "unix", opts.Socket)`. Dial errors map to `ship.ErrCancelled` when `ctx.Err() != nil`, or `ship.ErrUnavailable` otherwise.
2. **Managed `hc connect` Subprocess (`opts.Socket == ""`):**
   - Resolves `opts.HCBinary` (default `"hc"`) via `exec.LookPath`; when `bin == "hc"`, falls back to executable regular files in `~/.local/bin/hc`, `/opt/homebrew/bin/hc`, and `/usr/local/bin/hc`. If not found, returns `*ship.Error{Kind: ship.ErrHCMissing, Op: "hc.Connect", Hint: "install herdr-core (hc) or add ~/.local/bin to PATH"}`.
   - Uses `exec.Command(resolvedBin, args...)` where `args` is `["connect"]` by default or `["connect", "--session", opts.Session]` when `opts.Session != ""` (NOT `exec.CommandContext(ctx, ...)`, because `ctx` bounds only the dial/handshake phase whereas the bridge process must stay alive until `Client.Close()`).
   - **Cross-session isolation when `opts.Session != ""`:** Builds `cmd.Env` from `os.Environ()`. Whenever `opts.Session != ""`, strips any inherited `HC_SESSION=` and **`HC_SOCKET=`** (`HC_SOCKET` takes precedence over `--session` in `herdr-core`) before setting `"HC_SESSION=" + opts.Session`; furthermore, when `opts.Session != os.Getenv("HC_SESSION")`, **strips inherited `HC_TERMINAL_SOCKET=`, `HC_TERMINAL_ID=`, and `HC_SCOPE=`** so launching `ship2` or test suites from inside a pane of the user's live `herdr-core` session can never leak back into or mutate the ambient session. Applies `opts.ExtraEnv` last (replacing matching keys).
   - Captures `cmd.Stderr` into a thread-safe bounded buffer (`64 KiB` cap). If handshake fails, includes any captured stderr message in the returned `*ship.Error`.
   - Sets `cmd.WaitDelay = 2 * time.Second`, and `closer` runs inside `sync.Once`: closes `stdin` first and allows a brief graceful drain before terminating `cmd.Process`, closing `stdout`, and calling `cmd.Wait()` so outbound frames flush cleanly and zero zombie processes leak.
3. **Plain-to-Framed `hello` Handshake (`NewClient`):**
   - Wraps `r` in a single `*bufio.Reader` (`64 KiB` buffer) **once** and reuses that exact `*bufio.Reader` for `readLoop()` after handshake so binary frames coalesced immediately behind the `hello` `\n` are never lost.
   - Arms handshake cancellation via `stop := context.AfterFunc(ctx, func() { _ = closer() })` during the `hello` exchange and verifies `stop()` returns `true` before returning `*Client` (preventing a caller's `defer cancel()` after `Connect` from tearing down a healthy connection). If writing `hello` fails, invokes `closer()` before returning.
   - Sends newline-terminated JSON-RPC request `id: 0`:
     ```json
     {"jsonrpc":"2.0","id":0,"method":"hello","params":{"generation":1,"framed":true,"features":["resize_notifications","automatic_input"]}}
     ```
   - Reads the single `\n`-terminated JSON reply line with a `1 MiB` line-length cap (`ErrIO` if exceeded) while monitoring `ctx.Done()`:
     - If `ctx` cancels during write or read, invokes `closer()` immediately to unblock I/O and returns `*ship.Error{Kind: ship.ErrCancelled, Op: "hello", Err: ctx.Err()}`.
     - If `resp.Error != nil`, invokes `closer()` and returns the translated `*ship.Error` (e.g. `ship.ErrUnsupportedGeneration`).
     - If `!hello.Framed`, invokes `closer()` and returns `*ship.Error{Kind: ship.ErrNeedsFramed, Op: "hello", Message: "herdr-core refused framed mode"}`.
   - Stores negotiated `HelloResult` (`Generation`, `Version`, `Core`, `Features`, `Methods`) and launches `go c.readLoop()`.

---

## 3. Error Translation Taxonomy (`hc/error.go`)

Every failure in `hc/` maps deterministically onto `*ship.Error`:

| Failure Source | `ship.Error.Kind` | `Op` / `Code` / `Hint` Rules |
| :--- | :--- | :--- |
| JSON-RPC `error` with `data.kind != ""` | `"unknown_method"` → `ErrNeedsUpdate`; `"parse_error"`/`"invalid_request"`/`"invalid_params"` → `ErrInvalid`; all other schema `data.kind` values → `ship.ErrorKind(data.kind)` | `Op = method`, `Code = error.code`, `Message = error.message`, `Hint = data.hint` |
| JSON-RPC `error` without `data.kind` | `-32602`/`-32700`/`-32600` → `ErrInvalid`; `-32601` → `ErrNeedsUpdate`; else `ErrInternal` | `Op = method`, `Code = error.code`, `Message = error.message` |
| `ctx.Canceled` / `ctx.DeadlineExceeded` | `ship.ErrCancelled` | `Op = method`, wraps `ctx.Err()` |
| Missing `hc` executable | `ship.ErrHCMissing` | `Op = "hc.Connect"`, actionable `PATH` / install `Hint` |
| `hello` returned `framed: false` or `Subscribe` returned `channel: null` | `ship.ErrNeedsFramed` | `Op = "hello"` or `"events.subscribe"` |
| Socket dial error, clean `io.EOF`, broken pipe, or call on closed `Client`/`Stream` | `ship.ErrUnavailable` | Wraps underlying network/pipe error |
| Truncated frame, `length > MaxPayload`, invalid control JSON, or `> 8 MiB` event line | `ship.ErrIO` | Wraps underlying framing/unmarshal error |
| Local argument rejection (`DocSet` null/`>1 MiB`, `PutFile` `>8 MiB`/empty addr, `Resize(0, _)`) | `ship.ErrInvalid` | Fails fast locally without writing to wire |

---

## 4. Multiplexing, Early Frames & Non-Blocking Stream Pumps (`hc/client.go`, `hc/stream.go`)

### Channel-0 RPC Dispatch & Early-Frame / Orphaned-Channel Handling

1. **Concurrent Channel-0 RPCs & `$/cancelRequest`:**
   - Monotonic `atomic.Uint64` request IDs (`1, 2, ...`) registered in `pending map[uint64]pendingCall` before writing `FrameData` on channel `0`.
   - When `ctx.Done()` aborts an in-flight RPC on an open client, `Call` sends a best-effort JSON-RPC notification `{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id": id}}` on channel `0` so `herdr-core` immediately cancels held operations (such as a `terminal.send` waiting up to `60s` behind an unfinished draft).
   - If `c.done` closes simultaneously with a buffered response on `respCh`, `Call` prefers the buffered response over `c.closedErr()`; if `Attach` or `Subscribe` registers a stream after `c.done` has already closed, it drains `earlyFrames[ch]`, records `c.closedErr()` (unless a clean `FrameClose` arrived), and finishes the queue so `Done()` closes promptly without hanging.
2. **Early-Frame Buffering (`earlyFrames`):**
   - `herdr-core` flushes initial `FrameData`, `FrameResize`, or `FrameClose` frames on newly allocated channel `N` (`>= 1`) immediately behind the channel-`0` `terminal.attach` or `events.subscribe` response, so `readLoop` can read channel `N` frames *before* the calling goroutine wakes from `Call` and registers the stream in `c.streams[N]`.
   - Unregistered channel frames (not in `closedCh`) buffer in `earlyFrames[ch]` up to `maxEarlyFramesPerChannel = 4096` and `maxEarlyBytesPerChannel = 512 << 10` (`2 × InitialWindow`, across at most `256` pending channels). If a channel exceeds those bounds, `earlyOverflow[ch]` is marked and the stream fails cleanly with `ship.ErrIO` + `FrameClose` on registration rather than silently dropping PTY bytes.
3. **Orphaned-Channel Cleanup on Cancelled `Attach` / `Subscribe`:**
   - If `ctx` cancels while `terminal.attach` or `events.subscribe` is in flight on channel `0`, `Call` either marks that request ID in `abandonedOpen` (if still in `pending`) or drains any simultaneous reply already delivered to `respCh` and closes its channel directly.
   - When `handleControl` receives a successful JSON-RPC result for an `abandonedOpen` ID carrying `"channel": N` (`N > 0`), `Client` deletes `earlyFrames[N]`, records `closedCh[N]` (deleted once the echoed `FrameClose` arrives), and sends `FrameClose` on channel `N` so `herdr-core` immediately detaches the orphaned viewer slot.

### `hc.Stream` (`ship.Stream` Implementation)

- **Non-blocking `readLoop` → FIFO `pumpLoop`:**
  - `readLoop` never sends directly on `s.events`; it appends to an internal mutex-guarded slice `s.q []ship.StreamEvent` and signals `s.qWake` (1-buffered).
  - Flow control bounds `s.q` naturally: `herdr-core` sends at most `InitialWindow` (`256 KiB`) of `FrameData` until the **consumer** calls `Stream.SendCredit(n)`. Control frames (`FrameResize`, `FrameClose`) in `s.q` are additionally guarded by a `4096`-event sanity cap.
- **Strict `close(Events())` before `close(Done())` & `Err()` guarantee:**
  - `s.done` is closed **exclusively** inside `pumpLoop()`'s `defer`, **after** `s.err` is finalized and `close(s.events)` has executed:
    ```go
    defer func() {
        close(s.events)
        close(s.done)
    }()
    ```
  - **Remote `FrameClose`:** `readLoop` decodes optional JSON `{"reason","exit_code","signal"}` into `ship.StreamEvent{Kind: ship.FrameClose, Reason: ..., ExitCode: ..., Signal: ...}`, enqueues it, and marks `qClosed = true` (leaving `s.err = nil`). `pumpLoop` drains all prior frames plus the `FrameClose` event into `s.events`, then closes `s.events` and `s.done`.
  - **Local `s.Close()`:** Idempotent (`nil` on repeat calls) and **non-blocking even when no goroutine reads `Events()`**. Closes internal `s.stopCh` (causing `pumpLoop` to immediately abort any blocked send on `s.events` and run its `defer`), unregisters `s.channel`, sends an empty `FrameClose` frame once if remote `FrameClose` was not already received and client is open, and waits on `<-s.done` (microseconds, deadlock-free because `pumpLoop` performs zero I/O or lock waits once `stopCh` closes).
  - **Transport drop:** `readLoop` records `connErr` (`*ship.Error`) on every active stream (`s.setErrIfNil(connErr)`) and marks `qClosed = true` (closing `stopCh` if `Client.Close()` was invoked). Once `Done()` closes, `s.Err()` returns `connErr`.
- **Method contracts:**
  - `TerminalSnapshot() ship.Terminal` returns `s.terminal.Clone()`.
  - `SupportsResizeNotifications()` returns `s.resizeNotifications && c.hasFeature("resize_notifications")`.
  - `SupportsAutomaticInput()` returns `s.automaticInput && c.hasFeature("automatic_input")`.
  - `SendAutomaticInput(data)` sends `ship.FrameAutomaticInput` (`kind = 6`) when `SupportsAutomaticInput()` is true, falling back to `ship.FrameData` (`kind = 0`) otherwise.
  - `SendInput(nil)` / `SendAutomaticInput(nil)` / `SendCredit(0)` return `nil` while open; `Resize(0, r)` or `Resize(c, 0)` returns `*ship.Error{Kind: ship.ErrInvalid}`.
  - Calling `SendInput`, `SendAutomaticInput`, `SendCredit`, `Resize`, `Focus`, or `SendFacts` after the stream has closed returns `*ship.Error{Kind: ship.ErrUnavailable}`.

### `hc.EventStream` (`ship.EventStream` Implementation)

- **Line framing & exact 1:1 byte-credit conservation with backpressure:**
  - `events.subscribe` streams newline-delimited JSON notifications over `FrameData` chunks inside a `256 KiB` byte-credit window.
  - To prevent **both** (a) unbounded memory growth when a consumer stalls and (b) deadlocks when a single `"missed"` snapshot JSON line exceeds `InitialWindow` (`256 KiB`):
    1. `deliverEventFrame` appends incoming `FrameData` bytes to `lineBuf` (failing the `EventStream` with `ship.ErrIO` and sending `FrameClose` if `lineBuf.Len() > MaxEventLineBytes` = `8 MiB`).
    2. If a `FrameData` chunk leaves partial bytes without a `\n` (and `0` complete events were extracted from those trailing bytes) or contains blank/ignored lines, those wire bytes are credited immediately so a multi-frame `> 256 KiB` JSON line never stalls mid-line.
    3. Every parsed `ship.Event` (`"event"`, `"missed"`, `"heartbeat"`) carries the remaining uncredited wire byte count `creditBytes` consumed to complete its line; after delivering that `ship.Event` into `es.events`, `pumpLoop` adds `creditBytes` to an `atomic.Uint32` accumulator and wakes a lightweight credit-flusher goroutine (exiting on `es.stopCh` / `c.done`) so `pumpLoop` itself performs zero socket I/O and `es.Close()` never blocks even on a wedged socket. When the consumer pauses and `es.events` (`cap = 256`) fills, credit replenishment pauses automatically, engaging `herdr-core`'s built-in `"missed"` snapshot coalescing without blocking `readLoop`.
- **Defensive state & lifecycle:**
  - `InitialSeq()` returns `res.Seq`; `InitialTerminals()` returns a fresh slice of `.Clone()`d `ship.Terminal` values.
  - Obeys the identical `close(Events())`-strictly-before-`close(Done())`, `Err()`, and non-blocking idempotent `Close()` contract as `hc.Stream`.

---

## 5. `ship.CoreClient` RPC Mapping (`hc/rpc.go`)

Every `CoreClient` method maps onto the exact OpenRPC 1.3.2 method, parameter names, and result schema in `hc-schema.json`:

| `CoreClient` Method | `herdr-core` RPC | Request Parameters | Response Decoding & Edge Cases |
| :--- | :--- | :--- | :--- |
| `HelloInfo()` | _(cached from `hello`)_ | — | Returns `(hello.Version, hello.Core, slices.Clone(hello.Features))` |
| `Subscribe(ctx)` | `events.subscribe` | `{}` (unfiltered so both terminal & `doc` events arrive) | `SubscribeResult{Seq, Terminals, Channel}`; `Channel == nil` → `ErrNeedsFramed` |
| `ListTerminals(ctx, all, labels)` | `terminal.list` | `{"all": all, "labels": labels}` (`omitempty`) | `ListResult{Terminals, Machines}` (returns non-nil slices) |
| `GetTerminal(ctx, terminal)` | `terminal.get` | `{"terminal": terminal}` | `ship.Terminal` |
| `RunTerminal(ctx, req)` | `terminal.run` | `ship.RunRequest` | `RunResult` decoded directly into `ship.Terminal` |
| `ReadTerminal(ctx, terminal, lines)` | `terminal.read` | `{"terminal": terminal, "lines": lines}` (`lines,omitempty`) | `ship.ReadResult` |
| `Attach(ctx, req)` | `terminal.attach` | `ship.AttachRequest` (`cols`, `rows`, `terminal` required; `display,omitempty`) | `AttachResult{Channel, Terminal, ResizeNotifications, AutomaticInput}` → `*hc.Stream` |
| `Send(ctx, req)` | `terminal.send` | `ship.SendRequest` | `ship.SendResult` (`Turn`, `Started`, `Status`, `Wait`) |
| `SendKeys(ctx, terminal, keys)` | `terminal.keys` | `{"terminal": terminal, "keys": nonNilKeys}` | `KeysResult{Turn}` → `uint64` |
| `Interrupt(ctx, terminal, timeoutSec)` | `terminal.interrupt` | `{"terminal": terminal, "timeout": timeoutSec}` (`timeout,omitempty`) | `InterruptResult{Outcome, Key}` |
| `KillTerminal(ctx, terminal)` | `terminal.kill` | `{"terminal": terminal}` | `ship.Terminal` |
| `RemoveTerminal(ctx, terminal)` | `terminal.rm` | `{"terminal": terminal}` | `RemoveResult{Removed}` → `nil` |
| `SetKeep(ctx, terminal, keep)` | `terminal.keep` | `{"terminal": terminal, "keep": keep}` (`keep` always marshaled) | `ship.Terminal` |
| `SetLabels(ctx, terminal, labels)` | `terminal.label` | `{"terminal": terminal, "labels": nonNilMap}` | `ship.Terminal` |
| `PutFile(ctx, terminal, name, data)` | `terminal.put` or `put_begin`/`put_chunk`/`put_finish` (+ `put_abort`) | Sanitized `path.Base(name)` (fallback `"file"`), base64 `data`; rejects empty `terminal` or `len(data) > 8 MiB` with `ErrInvalid` | Uses single `terminal.put` for `<= 1 MiB` or remote `<machine>/<id>`; uses `1 MiB` chunked local upload (raw 32-char `crypto/rand` hex ID matching `herdr-core`'s `16..64` hex-digit rule + best-effort `2s` `put_abort` on failure) for local `> 1 MiB` |
| `ListTemplates(ctx)` | `templates.list` | `{}` | `TemplatesResult{Templates}` (non-nil slice) |
| `ListMachines(ctx)` | `machine.list` | `{}` | `MachineListResult{Machines}` (non-nil slice) |
| `AddMachine(ctx, req)` | `machine.add` | `ship.MachineAddRequest` | `ship.Machine` (`State == ""` profile) |
| `ConnectMachine(ctx, machine)` | `machine.connect` | `{"machine": machine}` | `ship.Machine` (`MachineView` with live `State`) |
| `RenameMachine(ctx, machine, newName)` | `machine.rename` | `{"machine": machine, "new_name": newName}` | `ship.Machine` (`State == ""` profile) |
| `RemoveMachine(ctx, machine)` | `machine.rm` | `{"machine": machine}` | `RemoveResult{Removed}` → `nil` |
| `DocGet(ctx, name, machine)` | `doc.get` | `{"name": name, "on": machine}` (`on,omitempty`) | `ship.DocSnapshot{Value, Version}` |
| `DocSet(ctx, name, machine, value, version)` | `doc.set` | Pre-marshals `value` with `SetEscapeHTML(false)` (preventing `<`/`>`/`&` 6× size inflation); rejects `nil`, JSON `null`, or `> 1 MiB` locally with `ErrInvalid`; sends `version` without `omitempty` | `DocSetResult{Version}` → `uint64` |
| `DocDelete(ctx, name, machine, version)` | `doc.set` | `{"name": name, "on": machine, "value": null, "version": version}` | `DocSetResult{Version}` → `uint64` |
| `Close()` | — | — | Idempotent transport teardown |

---

## 6. Deterministic In-Memory Test Doubles (`mock/`)

`package mock` provides zero-socket, race-safe test doubles implementing `ship.CoreClient`, `ship.Stream`, `ship.EventStream`, and `ship.Controller` for downstream `tui/`, `control/`, and `cli/` unit tests:

1. **`mock.CoreClient` (`mock/core.go`):**
   - Combines **in-memory stateful behavior by default** (seeded terminals, templates, machines, monotonic sequence counter, live `EventStream` subscribers, attachable `*mock.Stream` channels, and per-`(machine, name)` versioned JSON documents enforcing real CAS `ship.ErrConflict` and null/`> 1 MiB` `ship.ErrInvalid` on `DocSet`) with **optional `Func` hook fields** (e.g. `DocSetFunc`, `AttachFunc`, `RunTerminalFunc`) so tests can inject transient errors (`ErrConflict`, `ErrUnavailable`, `ErrBlocked`) on demand without writing 24-method stubs.
   - Records calls (or exposes thread-safe state snapshots) and clones `ship.Terminal`, `ship.Machine`, `ship.Template`, and `json.RawMessage` across caller boundaries so `-race` tests catch any aliasing bugs.
2. **`mock.Stream`, `mock.EventStream` & `mock.Controller` (`mock/stream.go`):**
   - `mock.Stream` provides test helpers (`PushData([]byte)`, `PushResize(cols, rows)`, `PushRemoteClose(reason, exitCode, signal)`, `Fail(err)`, `SentInputs()`, `SentAutoInputs()`, `Credits()`, `Resizes()`, `Focused()`, `Facts()`) while strictly enforcing `close(Events())` before `close(Done())`, valid `Err()`, defensive `TerminalSnapshot()`, and non-blocking `Close()` with no active `Events()` reader.
   - `mock.EventStream` provides `PushEvent(ship.Event)` and `Fail(err)` with the same channel-ordering and defensive `InitialTerminals()` guarantees.
   - `mock.Controller` implements `ship.Controller` with thread-safe call recording and an optional `ExecuteFunc` hook.

---

## 7. Verification Criteria

- **Framing & boundary unit tests (`hc/wire_test.go`):**
  - Round-trip encoding/decoding across empty, standard, and large payloads; `len(payload) > MaxPayload` returns `ship.ErrInvalid` without panicking; truncated headers/payloads return `ship.ErrIO`; zero-allocation benchmark/alloc check (`testing.AllocsPerRun == 0`) on fixed control frame writes (`CREDIT`, `RESIZE`, `FOCUS`, empty `CLOSE`).
- **Fake framed server tests (`hc/client_test.go`):**
  - Uses `net.Pipe()` and short `/tmp/sh-hc-*` Unix domain sockets (**never** `t.TempDir()`, which exceeds macOS's 104-byte `sun_path` limit).
  - Covers `hello` handshake success, `unsupported_generation`, `framed: false` (`ErrNeedsFramed`), context cancellation during handshake, coalesced binary frame immediately following `hello` `\n`, and `hc connect` missing-binary `ErrHCMissing`.
  - Covers `earlyFrames` ordering (`FrameData` + `FrameClose` arriving on `ch=2` before `ch=0` `AttachResult`), cancelled `Attach`/`Subscribe` orphaned-channel `FrameClose` cleanup, unknown future frame kind `7` ignored cleanly, `close(Events())` strictly before `close(Done())`, non-blocking `Stream.Close()` when `Events()` is unread and full, `EventStream` credit backpressure when consumer stalls, and multi-frame `> 256 KiB` `"missed"` JSON line delivery without deadlock.
  - Covers all 24 `CoreClient` methods, single-RPC and chunked `> 1 MiB` `PutFile` (plus `put_abort` on mid-chunk error), `DocSet` `nil`/`null`/`> 1 MiB` `ErrInvalid` local rejection, `DocDelete` JSON `null` wire payload, and JSON-RPC `error.data.kind` → `ship.ErrorKind` translation across all error kinds.
- **Isolated live `herdr-core` integration harness (`hc/live_test.go` & `taskfile.yaml`):**
  - **Standing `HC_SESSION` isolation policy (003 onward):** Automated tests and manual/agent smoke runs MUST NEVER connect to or mutate the developer's ambient `default` `herdr-core` session:
    1. `taskfile.yaml` sets `BIN: bin/ship2`, pins `HC_SESSION=ship-v2-test` and clears `HC_SOCKET`, `HC_TERMINAL_SOCKET`, `HC_TERMINAL_ID`, and `HC_SCOPE` on `task test` (and defines `HC_DEV_SESSION=ship-v2-dev` + `task hc:status-dev` / `task hc:stop-dev` using `hc server status` / `hc server stop` via `HC_SESSION` for interactive/agent dogfood testing going forward across `003`–`007`).
    2. `hc/live_test.go` runs automatically when `hc.ResolveBinary("hc")` succeeds (skipping cleanly when `hc` is absent), allocating a per-test unique `Session: "ship-v2-test-" + randHex` **plus** isolated `0700` short `/tmp/sh-hc-*` `HC_SOCKET` (cleared), `XDG_STATE_HOME`, `XDG_RUNTIME_DIR`, and `XDG_CONFIG_HOME` directories via `ConnectOptions.ExtraEnv`. Before issuing any mutating RPCs or `server.stop`, it reads `core.json` from the temporary `XDG_STATE_HOME` and asserts `HelloInfo()`'s `Core.ID` matches that throwaway daemon's `id`, then calls `server.stop` + removes `/tmp/sh-hc-*` in `t.Cleanup`.
  - Exercises real `Connect`, `Subscribe`, `RunTerminal`, `Attach` (`FrameData`, `SendInput`, `SendCredit`, `Resize`, `Close`), `DocGet`/`DocSet`/`DocDelete` + `ErrConflict`, and `ListTemplates` end-to-end against `herdr-core`.
- **Mock contract parity (`mock/mock_test.go`):**
  - Exercises `mock.CoreClient`, `mock.Stream`, `mock.EventStream`, and `mock.Controller` against the identical `service.go` behavioral assertions (`Events()`-before-`Done()`, `Err()`, non-blocking unread `Close()`, defensive clones, `DocSet` null rejection, CAS `ErrConflict`).
- **Full workspace gate:**
  - `mise exec -- task check` (`fmt:check`, `layout:check` including subpackage import DAG + `<= 800` LOC cap, `go vet`, `golangci-lint`, `gosec`/`bidichk`, `govulncheck`, `go test -race -shuffle=on -cover ./...`, and Linux/macOS cross-compilation) exits `0`.
