# wire: the editor's control channel

Written 2026-11-20 (control-channel builder). How a host (a host application, a terminal's `dt
open`, `cmd/miniharness`, a test) asks the editor to show things and receives what the editor
hands back. Rulings: R26 (three routes to an agent), R25; note 11 §4; note 09 §2 and §6.

## The interface

```go
type Editor interface {
    Show(ctx, ShowRequest) (ViewInfo, error)       // open/focus a view: file at lines, refs, review
    Resolve(ctx, ResolveRequest) (Resolution, error) // what PATH[:LINE[-LINE]] points at; no view
    Comment(ctx, CommentRequest) (CommentInfo, error) // a draft comment (kgz comment); never sent
    Subscribe(ctx, SubscribeRequest, fn func(Event)) (cancel func(), error) // state first, then changes
    Ack(ctx, Ack) error                    // host: what it did with an EvBatch
    Taken(ctx, TakenRequest) error         // host: the person submitted the last batch
}
```

In-process the host calls the editor's implementation (`ui.Control`) directly. Across a stream
it holds a `*wire.Client` and the editor runs `wire.Serve` (or `ServeListener`). A host that
relays (later: the remote server half forwarding a terminal's `kgz open` to the client half) is
a `Client` on one side and `Serve` on the other; nothing in the protocol names a machine.

## Decisions

1. **The library takes a transport.** `Serve(ctx, io.ReadWriteCloser, Editor, Options)` and
   `NewClient(ctx, io.ReadWriteCloser, Options)`: the host supplies the stream (its own
   multiplexed substream, a socket, a pipe). `wire/sock` (one Unix socket per instance, mode
   0600 in a 0700 per-user directory, stale sockets replaced, live ones refused) and
   `wire/inproc` (`net.Pipe`: bytes copied, writes wait for the reader) are ours, for standalone
   `kgz` and tests. The tests run every operation over both (`each`), and cannot name a carrier
   inside an operation.
2. **One frame layer; JSON bodies; content only as DATA** (front ruling 3, note 09 §2.2 as
   changed). `len:u32le kind:u8 id:uvarint body`, note 09's kind numbers (HELLO 1, REQ 2,
   RES 3, DATA 4, CANCEL 7, EVENT 8, GOAWAY 10), bound 1 MiB by default. Every body is JSON
   except DATA's, which is raw bytes; file content never goes inside JSON. There is no
   hand-written field codec, here or planned. The control channel takes no DATA (a server
   answers it with GOAWAY); the file protocol will use this layer. Unknown JSON fields are
   ignored (forward compatible); an unknown op is answered `unsupported` naming the op.
   Measured for the file protocol's largest answer: 200,000 walk entries are 34.5 MiB of JSON,
   31 ms to encode and 250 ms to decode (note 09 §2.2).
3. **Handshake: magic, then HELLO with a version.** Each side writes `\x00dtw\r\n\x1a\n` and
   `HELLO{v, peer}` and checks the other's. Not note 09's build hash: `kgz open` in a terminal
   and the editor window may be different builds, and they only need to agree on the protocol.
   A mismatch is refused on both sides with a message naming both versions and both peers.
   The magic must be the first bytes (no skipping of noise as note 09 does for ssh rc output):
   the host supplies a clean stream.
3a. **HELLO names the workspace; a mismatch refuses the attach** (front ruling 2, note 09
   second attack F1). One stream is one workspace, so frames carry none. HELLO carries
   `ws{id, worktree, base}`: the host's workspace id (`DT_WORKSPACE`), the worktree root's
   identity (not its path: two containers mount `/work`, a recreated worktree has the old
   path; `ui.Control` hashes host, real path, device and inode of the root), and the base
   manifest id (the session snapshot's id, else a full commit hash). The rule: every field the
   host states, the editor must state equal; one it does not state cannot be confirmed and is
   a mismatch too; what the host leaves empty it accepts (a first attach, `kgz open` outside a
   harness). Both ends apply it to the same two HELLOs and refuse on their own side
   (`ErrWorkspace`, naming both workspaces and both peers); no request is read, so nothing
   reaches the wrong editor and nothing held by the host is dropped. A reattach passes the
   earlier client's `Workspace()` as `Options.Workspace`. The editor states
   `Options.Workspace`, else its Editor's if it is `wire.Identified` (`ui.Control` is).
4. **Failure handling.** A stream that ends inside a frame is `ErrTruncated`; a stated length
   over the bound is refused before any body byte is read; garbage before the magic is
   `ErrNotDT`; an unknown frame kind, or a kind the server does not take (RES, EVENT, a second
   HELLO), gets a GOAWAY with the reason and the stream is closed, since what follows cannot be
   trusted to be aligned. A malformed body of a known kind is answered `bad-request` and the
   stream goes on. Errors cross as `{code, msg}`; `errors.Is(err, wire.ErrNotFound)` works on
   both ends. `busy` is transient (retry later); `cancelled` is final: the person cancelled a
   `Show` (esc on its note) before its file was shown, and a retry would open what they
   turned down.
   *A late Show does not take the pane* (R96, which replaced slow-load review 5's stall rule
   and the `superseded` code): one read per path; every asked file becomes a tab in asked
   order; a file is shown when it lands unless something newer is already on screen; a late
   file never takes the screen or the keys from what he is using. So a `Show` that lands
   when something asked later is on screen (a newer Show, the person's open, a tab clicked,
   a jump), or after the person typed, pasted or moved the keys since it was asked, answers
   ok with `ViewInfo.Background` true: its file is open in a tab at its asked place, not
   shown, no `focus` event is published, and the strip tells the person how to show it
   (ctrl-alt-shift-O). A caller must not retry it to force the pane; one that wants the
   person to look says so in its own words. Otherwise it is shown (`Background` false,
   absent on the wire). A late `Show` of the file already in front (t3/kept-not-background,
   2026-12-13) is not in the background: `Background` false, `Lines` nil, `Note` "not moved
   to line N: screen in use" when lines were asked (then, with unsaved edits, "; " and the
   unsaved-lines note in editor's words: round 1's fix), no `focus` event; for a late open of the file in front, embed's Event.Lines is what was asked and the wire's ViewInfo.Lines is where the view is (nil: not moved). Every `Show` of a file ends with one answer: shown, background, or
   failed (the read failed, cancelled, the editor closed, the caller's own deadline:
   `busy`); never "superseded", never "wait and retry".
5. **Requests run concurrently; one writer goroutine behind one bounded queue** (front ruling
   1, note 09 second attack F5). Each REQ runs on its own guarded goroutine
   (`internal/safego`; a panic in the editor's handler becomes an `internal` answer), at most 64
   at once per stream (more: `busy`). CANCEL cancels the request's context; the RES still comes.
   Every outgoing frame after the handshake goes through `link.send` into one FIFO queue
   (`Options.MaxQueued`, default 256 frames) that one writer goroutine drains; nothing else
   writes, and the reader never waits on a write. How a frame enters says who may wait:
   a host's call never waits (a full queue is `ErrBusy` at once: "not draining"); a call whose
   ctx has ended sends nothing; one whose ctx ends while its REQ still waits takes it back
   (no byte written), else it queues CANCEL and returns; the editor's answers and event
   writers wait for room on their own goroutines, under the stream's (or subscription's)
   context; CANCEL and GOAWAY go past the bound (their number is bounded by frames already
   queued). So every call returns by its deadline on a stream the other end stopped reading
   (`TestStalledStreamHonoursDeadlines`), and the editor's Publish never waits for a host
   (`TestStalledHostDoesNotHoldTheEditor`). No priority classes: control traffic has no bulk.
6. **Events are state; one rule for a subscription's lifetime.** Every subscription, on both
   ends and in the hub, has its own queue and goroutine (`evq`), so whoever publishes never
   waits and `fn` may call back into the Editor (Ack from inside fn is fine). The rule, in
   `evq`: a subscription ends either because its owner cancelled (`stop`: no call after it,
   no EvEnd; the owner knows), or with an `EvEnd{reason}` as the last call, which nothing can
   remove once queued (`end`, or overflow, which appends it even to a full queue). Every other
   path uses `end`: a subscriber 1024 events behind (on either end: the host's own client
   overflowing tells the host too, and cancels the editor's side), an event that cannot be
   carried (larger than a frame: `EvEnd` with the reason instead of silence), the stream or the
   editor going away. The editor's side stops feeding a queue that overflowed at once, even
   while its EvEnd waits for a host that is not reading. The host resubscribes and gets the
   current state first. A Subscribe cancelled (CANCEL) while the editor was still setting it
   up is cancelled when set up, never registered (CANCEL and registration are ordered under
   one lock). The hub registers a new subscriber before taking the state; what is published
   meanwhile is queued after the state, so a change is never lost behind it. The server writes
   the Subscribe answer before any of its events.
7. **Batches to a terminal (R26 text-sink route).** A subscriber that names `Terminals` offers
   to type into them. `wire.TextRoute(hub)` is an `agentport.Port`: `textsink.Port` over
   `wire.Typist`, whose `Type` sends `EvBatch{key, session, text}` to that subscriber and waits
   for its `Ack`. Promises kept from textsink: no subscriber for the session → `ErrNoSession`
   (nothing typed); `Ack{NotTyped}` → `ErrDisconnected`; the host vanishing or not answering in
   30 s after the batch went out, or `Ack{Partly}` → uncertain. Success is `HandedOver`, never
   Delivered. One at a time: after a hand-over the session waits until `Ack.Submitted` (the host
   pressed enter) or a later `Taken` (the person did). When several subscribers offer one
   session (a host that subscribed again before its old stream died), the newest gets the
   batch and describes the terminal.
7a. **Every request with a side effect is keyed for retries.** A host whose answer was lost
   may send the same request again; it must do nothing twice. `Show` has `ID` (same ID
   focuses the same view); `Comment` has `ID` (`ui.Control` remembers the last 1024: a retry
   answers the first comment, the ID reused for another comment is `bad-request`; `dt
   comment` sends one per invocation); `Ack` has the batch's `Key` (a second Ack finds nothing
   waiting: `not-found`, nothing typed or released); `Taken` has the batch's `Key`: it
   releases the session only while that batch is the last handed to it, so a retried Taken
   cannot release a later batch. `Taken` without a key (older hosts: `cmd/miniharness`)
   still releases the current batch. `Resolve` has no side effect; a repeated `Subscribe`
   is a second subscription, and the newest wins (7).
8. **Which terminal is active.** One offered terminal is active; with several, the one whose
   `DT_SESSION` made the latest request (`Origin.Session`), counting only sessions some
   subscriber offers: a request from a stale or unknown DT_SESSION changes nothing. The editor
   never guesses beyond that (`agentport.Active` then says ambiguous).
9. **Untrusted text.** Everything that crosses is a claim. Paths are resolved by the editor
   (`ui.Control.resolve`: confined to the workspace root after symlinks, regular files only,
   32 MiB cap, lines must exist); references found in text are strict `PATH:LINE[-LINE]`
   only, at most 500. Text shown in the window or printed by `kgz` goes through
   `display.Safe`. The miniharness strips every control character from a batch before typing
   it inside a bracketed paste, so a batch cannot end the paste and type keys.
10. **Discovery.** `DT_SOCKET` names the socket; `DT_SESSION` the terminal; `DT_WORKSPACE`
    the workspace (3a). Without `DT_SOCKET`, `sock.Discover` takes the one live socket in the
    user's socket directory (`$XDG_RUNTIME_DIR/kaagaz`, else `$TMPDIR/kaagaz-UID`); none or
    several is an error that says what to do. A socket path longer than an address holds
    (macOS 103 bytes; a deeper or symlinked spelling of the editor's path) is dialled by its
    real path when that fits, else refused with an error naming the length, never "closed".
11. **Nothing assumes a keyboard, pointer, window or local disk.** No operation carries keys,
    coordinates or window geometry. Paths are strings the editor resolves where its files are;
    `kgz` makes a relative path absolute against the terminal's directory, which is on the
    machine that has the files. `TestImportRules`: wire/ imports no toolkit, `ui`, `view`,
    `port` or `backend`; only `cmd/miniharness` imports Fyne.
12. **Lookups: `search`, `refs`, `def`** (note 17 §11, stream A, 2026-11-21). An
    optional interface, `wire.Lookups`, beside `Editor`: an editor that does not implement it
    answers these ops `unsupported` and the stream goes on. `cmd/kgz` serves the control and a
    `wire.Lookups` side by side (one struct embedding both); the answering half is
    `index/lookup/lookupwire` over a `lookup.Service`, so wire imports nothing of `index`. No
    op has a side effect, so none has a retry key (7a); none names a root (3a). JSON names:
    search `{pattern, regexp, ignore_case, limit}`; refs/def `{name, limit, budget_ms}` (R68: by
    name only; positions are cmd-click's, in-process, never on the wire); answer `{layer, fallback, timed_out, build, groups[{group,
    count, hits[]}], stale, partial, truncated, changed, dropped,
    not_covered, notes[], checked}` (`not_covered` a count, R49b), every field always present; hit `{path, line, col,
    text, group, test, classified, stale, external, cols_unconverted}`. Every layer
    failure is a `fallback` in the answer, never an error. *One answer is one frame:* an answer
    larger than the frame bound keeps 300 hits per group, or none if that is still too large
    (fixed caps, R49b; the binary search was deleted), `truncated` set, counts kept, and a note saying how many hits were not sent. The `fetch` op (an external file's
    text) was deleted under R49b: no `kgz` command called it; an external hit carries its line.

13. **Bidirectional Peer, bulk DATA, PING/PONG, and HELLO negotiation** (remote Cut 1A, 2026-11-25).
    - `KindEnd (5)`, `KindCredit (6)`, and `KindPing (9)` extend the frame layer (`wire/frame.go`).
      Existing `Client` and `Serve` stay 100% backward compatible and reject unexpected kinds with
      `GOAWAY`.
    - `HELLO` adds optional `min`, `max`, and `max_frame` fields (`wire/conn.go`). Legacy `{v: 1}`
      peers (zero `min`/`max`/`max_frame`) negotiate version 1 with default `MaxFrame`. Overlapping
      ranges negotiate `min(myMax, peerMax)`; disjoint ranges fail with `ErrVersion`. `MaxFrame`
      negotiates `min(myMaxFrame, peerMaxFrame)` when the peer states one (> 0). `V` is sent as
      `myMin` so a v1..N peer still connects cleanly to a legacy v1 peer.
    - `Workspace.Machine` and `Workspace.BaseLabel` (`json:"base_label,omitempty"`, 2026-12-04) are
      carried in `HELLO` and escaped via `display.Safe` in `String()`. Both are informational only
      (exposed on `Peer.RemoteWorkspace()` and `Client.Workspace()`) and are NOT checked in
      `Workspace.mismatch`: `Machine` lets a recreated worktree still connect and prompt the user
      (note 09 attack F1), and `BaseLabel` states how `Base` was chosen (or `"not resolved yet"`
      while `Base` is empty because HELLO never spawns git).
    - `Peer` (`wire/peer.go`, `wire/bulk.go`) provides bidirectional concurrent RPCs (`Call`,
      `PeerHandler`), one-way notifications (`Notify`/`KindEvent`), bulk transfers (`CallBulkOut`,
      `CallBulkIn`, `Request.ReadBulk`, `Request.WriteBulk`), and `PING`/`PONG` liveness with RTT
      tracking and injectable `PeerClock`.
    - One writer goroutine drains outgoing frames in strict priority: coalescing control
      (`PONG` latest token, `CREDIT` summed bytes — never blocking the reader) > control
      (`PING`, `CANCEL`, `GOAWAY`) > RPC/EVENT (`REQ`, `RES`, `EVENT`) > bulk (`DATA`, `END`).
    - Bulk transfers allow one active bulk stream per direction at a time under a single link-wide
      credit window starting at 64 KiB, adapting to `rate * RTT` clamped to `[64 KiB, 4 MiB]` once
      RTT and rate are measured. Un-credited `DATA` is a protocol error (`GOAWAY` + close).
      `KindEnd` carries `{size, sha256}`; any mismatch discards the buffer and returns an error.
      Bulk response frames (`CallBulkIn`) set bit 62 (`bulkRespBit`) on their frame ID so
      simultaneous bidirectional `CallBulkOut` and `CallBulkIn` with matching request IDs never
      collide.

## Not built

- The remote server half, and forwarding (a relay is Client + Serve; not written).
- Note 11's `Ref.Rev`, `Origin` byte spans, `Order`, `Where`, the `Tour` kind, `ReviewScope`
  (review shows the window's one review), `ReviewProgress` and `BatchState` events,
  `ViewClosed` (declared, never sent: views are not closed yet).
- Symbol references (`Resolve` answers `unsupported`), fuzzy extraction.
- The harness route (R26 route 2) over the channel: a harness that holds sessions would answer
  an `EvBatch` with Acceptance-like outcomes (recorded / started) and could say what became of a
  prompt (agentport's `Tracker`, deleted 2026-11-24 while unused, would come back).
  Only the text-sink route is carried now.
- Peer credentials on the socket (`getpeereid`): the 0700 directory and 0600 socket are the
  only guard; any process of the same user can drive the editor (R25: sloppiness, not malice).
- Note 09 §6's latency-injecting test carrier.
- Wire behaviour as scenario files: `testdata/scenarios` drives the window only and has no
  control-channel commands; the tests here are Go tests over both transports.

## Doubts

- **Doubt**: `Show` waits for the next frame of the window (requests run on the UI goroutine).
  A window that draws no frames (hidden, display asleep) leaves `kgz open` waiting until its
  15 s timeout. Gio still runs frames on invalidate when occluded on macOS as far as seen in
  tests; not checked on a real hidden window.
- **Doubt**: a host that never acks holds the outbox's send for 30 s (`HandOverWait`), and the
  batch then ends uncertain although typically nothing was typed.
- **Doubt**: JSON makes a 200,000-entry walk 34.5 MiB against 20.6 MiB for the dropped field
  codec (1.4 s more at 10 MiB/s). Fine for the control channel; for the file protocol's walk
  over a far link, compression (10.1 MiB at flate level 1) or hashes as DATA will be needed.
- **Doubt**: the worktree identity `ui.Control` states (host, real path, device, inode of the
  root) changes when the root is restored from a backup or moved to another volume; a host
  that knows better (an id stored beside the worktree at creation, as F1 proposes) should pass
  its own in `Options.Workspace`. A host that reattaches must state the old identity; a host
  that states nothing is not protected.
- **Doubt**: an event larger than a frame (a batch of text over 1 MiB) ends the subscription
  said, but `HandOver` still answers "may have been typed" for text that never left: the hub
  does not know the frame bound of the stream behind its subscriber.
- **Doubt**: `cmd/miniharness` (not in this change's directories) sends `Taken` without the
  batch key; its retries are not safe until it sends the key of the batch it typed.
- **Doubt**: held batches are not re-sent when a host subscribes later (no session event from
  the text route when terminals appear); the person sends again.
- **Doubt** (lookups, 12): a refs/def answer with thousands of hits is cut to fit a frame; the
  default per-group limit (2000) with 400-byte lines can exceed 1 MiB. `kgz` says so in the
  footer ("truncated") and a note, but a smaller default limit for agents may be kinder.

## The review text in pages (review-text-off-frame, 2026-11-26)

- `ShowRequest{AsText}` answers a page: `ViewInfo.Text` is page `Page` of `Pages` of the text whose
  `Version` (first 16 hex of its SHA-256, `TextVersion`) is given; pages 1..Pages of one version
  put together are the text byte for byte. `ShowRequest.Page` (from 1; 0 is 1) asks for one,
  `ShowRequest.Version` refuses a text that changed since ("ask again from page 1").
- A page is as much as fits one answer frame of the request's stream: `Serve` puts the negotiated
  bound in the request's context (`WithFrameMax`, `FrameMax`; the remote peer's ctrl requests put
  `Request.MaxFrame`), and `PageText` measures the answer around the text and counts each
  character's JSON cost (never less than encoding/json's, HTML-safe), so an answer is never
  refused as larger than a frame after the editor built it. A page ends after a newline when one
  is in reach, else at a character boundary (a line longer than a frame) that splits nothing:
  never before a combining mark (display.Safe judges a mark by the rune before it, so a page
  escaped alone would differ from the whole text escaped), a zero-width joiner or a variation
  selector, and never between \r and \n (`clusterCut`).
- A relay pages for its caller: the remote server's dt socket sets `ShowRequest.FrameMax` to its
  caller's frame bound, and the editor pages to the smaller of that and its own link
  (`ShowFrameMax`): a dt client with 4 KiB frames gets 4 KiB pages, not "larger than a frame".
- An old client sends no Page and reads Text: it gets page 1, the whole text whenever it fits a
  frame, as before. A frame too small for any text (a few hundred bytes go around it) is refused at
  once with the sizes.
- (2026-11-26, host round 5) `PageRoom`, `JSONCost`, `ClusterCut`, `CheckVersion` and
  `PageOutOfRange` are exported so the editor cuts a streamed text (ui reviewpages.go) exactly as
  `PageText` cuts a whole one. `MaxAllPages` (64) is the most `kgz review text --all` prints.

## Tours: `ShowTour`, `TourPart`, `ParseTour` (2026-11-28; notes/design/22-tours.md)

`ShowRequest{Kind: "tour", Title, Tour: []TourPart}`: each part a paragraph (`Lines`) or a stop
(`Stop`, its sentence in `Text`), in the order written. The format has one rule (`ParseTour`): a
line that is only `PATH:FIRST-LAST` (or `PATH:LINE`), in the strict form `ExtractRefs` finds, is a
stop, and the lines just above it with no blank line between are its sentence; the first non-blank
line is `# TITLE`; no other line starts with `# `. CRLF reads as LF. Limits (`CheckTour`, every
number a guess): 12 stops, 24 other paragraphs, 2000 bytes a paragraph, sentence or title; 80
words a sentence, 60 a paragraph, 40 the title (2026-12-12; were 40 each; a review order keeps
40), 60 lines a stop; kgz reads at most 4 MiB. Over any limit the tour is refused whole with
every reason and its numbers (`TourProblems`, at most 20 listed, then counted): never cut. The
client parses and checks where the file is; the editor checks the parts again. A paragraph keeps
its lines (lists stay lists); a sentence's lines are joined by a space.

Amended after review (2026-11-28, manager ruling 2): one shape test decides stop-ness
(`stopShape`: a line with no space ending in `:N` or `:N-M`). Every such line is a stop or a
refusal with its reason (backwards, 0, a number that does not fit, an absolute path: "use a path
relative to the worktree"), so no prose rule can swallow a stop and show a tour in part. Totals:
200 rows of words (title, paragraph lines, sentences) and 64 KiB of words in all; a paragraph
with no lines or an empty line is refused (a client other than kgz could send 36k empty lines).
