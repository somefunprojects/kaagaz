# agentport: decisions

Written 2026-11-19. Design: `notes/design/03-comments-and-agent-sessions.md` (§1, §3.4 to §3.6,
§5) and the Sending row of `notes/design/ARCHITECTURE.md`. The promises a reviewer can hold the
packages to are numbered in `agentport/doc.go` and `agentport/acp/client.go`.

## What is here

| Package | Contents |
|---|---|
| `agentport` | `Port` (sessions, send, events), optional `Answerer`, `Render` and `ParseReplies`, `Outbox` (adopt, hold, order, at-most-once), `Sink` |
| `agentport/fake` | a scriptable `Port`: accept, queue, reject, busy, disconnected, drop mid-send (arrived or not), wait on a gate; then `Say`, `Reply`, `EndTurn` as often and as late as a test likes |
| `agentport/acp` | `Port` over ACP protocol version 1 (JSON-RPC, one message per line) on any `io.ReadWriteCloser`, or on a child process (`Start`) |
| `agentport/acp/acptest` | a fake ACP agent for tests, over pipes or as a child process |
| `agentport` `Route` | the three route names of R26 (`acp`, `harness`, `text`), `Routed` and `RouteOf`; no `Port` over several routes (`Routes` deleted 2026-11-24: "Unused agent-wire code removed") |
| `agentport/harness/fakeharness` | a fake harness for tests: held sessions (over `fake`), terminals it types into (the text route's `Typist`), a clipboard |
| `agentport/textsink` | the text route: `Typist` (harness) or `Clipboard`; ends `HandedOver`, never Delivered |

## Decisions

1. **Nothing assumes who holds the connection.** `Port` has three methods: `Sessions`, `Send`,
   `Subscribe`. It names no process, socket or protocol. The ACP adapter is the "editor holds
   it" case; a harness client would be another implementation; the Outbox, the renderer and
   package `comments` do not change either way.

2. **`Port` cannot interrupt.** There is no cancel, stop or steer method anywhere in these
   packages, so "queue, never interrupt" does not depend on the Outbox being careful: there is
   nothing to call. A `Port` that could only deliver by interrupting must return `ErrBusy`.

3. **The editor holds what the agent cannot queue.** The Outbox sends when the session is idle,
   or running/unknown with `Caps.Queue`. In every other state (running without queue, waiting
   on a question even with queue, disconnected, unknown) the batch stays `held` with a reason
   the UI can show. Delivery is retried on the session's next state event or on `Kick`; there
   are no timers and no polling.

4. **A batch is bound to its session at the click.** `Outbox.Send(batch, session)`; the session
   id is recorded in the sidecar (`Batch.Target`). It is never rerouted. Which session is "the
   active one" is not decided here: `agentport.Active` returns the one session a `Port` marks
   active, `ErrNoSession` for none and `ErrAmbiguous` for several.

5. **Exactly-once is not claimed. Delivery is at most once unless a human retries.**
   `Port.Send`'s error says what is known: `ErrBusy`, `ErrDisconnected`, `ErrNoSession` mean the
   agent definitely does not have the prompt (the batch goes back to `held`); `ErrRejected` is
   final; every other error means it may or may not have arrived, and the batch becomes
   `uncertain`. So does a batch whose connection is lost during the turn. An uncertain batch is
   shown as such, blocks later batches for the same session, and is never resent by the Outbox
   on its own. The human chooses `Retry` (it may arrive twice: at-least-once by choice, logged
   as its own event) or `Abandon` (failed; comments return to open). Evidence that it did
   arrive (an answer or turn end carrying its key) resolves it without the human.

6. **Recorded before sent.** The Outbox asks the `Sink` to record `sending` and calls
   `Port.Send` only if that succeeded. With `comments.Book` as the sink, a crash during the
   send leaves `sending` in the sidecar, which the next start turns into `uncertain`; a fresh
   Outbox cannot send that batch again because the Book refuses `uncertain -> held` except by
   `RetryDelivery`.

7. **Single worker, sink calls in order.** One goroutine handles events and sends. State
   changes and their `Sink` calls happen under one lock, so the sidecar sees them in the order
   they happened. `Port.Send` is called without the lock, so `Outbox.Send`, `Withdraw`, `Retry`
   and `Abandon` never wait for the agent.

8. **Events are attributed by key.** `Prompt.Key` is the batch id; a `Port` echoes it when it
   can. An event without a key belongs only to the batch whose turn this Outbox's own `Send`
   started and that is still running (changed after review 1, F8); otherwise it is dropped and
   counted. Late answers are passed to the sink, which accepts
   them only while the comment still waits on that batch; duplicates are counted in
   `Delivery.Ignored`.

9. **Outcomes are never guessed.** They come from `EvReply` or from `ParseReplies` on the tail
   of the agent's message, and the tail is read only when the turn ended normally.

10. **Prompt format** (`Render`, golden files in `testdata/`; amended by 13). One text: a short preamble;
    `<review id comments note>`; per comment `<comment id file lines was_lines status>` with
    `<code_as_commented>` (fenced, language from the extension, the fence longer than any
    backtick run inside; a cut quote shows head, `[N bytes not shown]`, tail), `<now lines>`
    when the text changed, a one-line `[bracketed]` editor note when the anchor is lost or unchecked,
    `<thread>` for earlier notes, `<ask>`; optional `<my_edits_since_last_turn>`;
    `<how_to_answer>` listing the three answer forms and the comment ids. Attribute values are
    entity-escaped; in free text a backslash is put after the `<` of anything that looks like
    one of the prompt's own tags, so a comment body cannot close its `<ask>` or open a fake
    `<comment>`. `Prompt.Files` lists each file once for `resource_link` blocks.

11. **ACP adapter: version 1 only.** `initialize` with `protocolVersion: 1`; an agent answering
    anything else is refused (`ErrVersion`). One session per client (`session/new`, or
    `session/load` when asked and advertised). `session/prompt` is written as one `Write`;
    `Send` returns when that `Write` does, because v1 gives no earlier acknowledgement.
    `Caps.Queue` is false, so the Outbox holds. The client offers the agent no `fs/*` and no
    `terminal/*` (refused with "method not found"), never answers a permission request by
    itself, and never sends `session/cancel`.

12. **Stdlib only** (plus this repository's `comments` and `internal/display`, and `text/*` in tests).

13. **Prompt fidelity and the text route** (R26, 2026-11-20; corpus in `testdata/corpus/`).
    *Corpus:* 18 batches made by a real `comments.Book` from files of this repository copied
    at the pinned commit 4db7e8e (plus two states of `render.go` from its history:
    54109b8, 8847bfd), described in `cases.json`: single line, part of a line, multi-line,
    whole function, changed (buffer edited hunk by hunk to the newer file), lost (file closed,
    changed on disk, reopened: quote-not-found), moved, CRLF file, shell script, Markdown
    with backtick runs and the prompt's own tags, a 71 KB whole-file quote (cut), a path with
    spaces, "&" and non-ASCII, a thread (agent reply + human follow-up), several comments in
    one file, across three files with a note, question + instruction, point + unchecked,
    own tags in Go code + an edit diff. One golden per case (`corpus/golden/`) shows what each
    route hands over; `TestPromptCorpusEveryRoute` sends every case through the ACP client
    (to `acptest`), the fake harness, a typed terminal and the clipboard and checks the
    bytes. *Fidelity:* `promptread_test.go` is the format written as a parser; from the text
    alone `TestPromptCorpus` recovers per comment the path, the lines (recounted from the
    pinned file), the exact quoted bytes (compared with the file as it was when commented),
    the code now (compared with the file at sending), the body, and the ids, and feeds them
    to `ParseReplies`. `TestPromptFidelityHostile` does the same for values no file holds.
    *What the old format got wrong* (run against it): (a) a quote not ending in a line break
    read the same as one that did (4 corpus cases: every part-of-line selection; a cut
    quote's head was off by one byte); (b) CR from a CRLF file went raw into the text, and
    so would ESC or a bidi override: on the text route that is a control character typed into
    a terminal (ESC can end a bracketed paste); (c) the `<\` escape was not injective (a
    value holding `<\/ask>` read back as `</ask>`); (d) numeric references in attributes
    were only for line breaks and tab, other controls went raw; (e) preamble lines of 139
    bytes and HTML comments `<!-- -->` that a Markdown view hides. *Changes:* every value that
    must map back to bytes (quote, text now, body, edit diff) is written in one of three
    forms, chosen over the whole value: as is (only runes safe to show by `display.Unsafe`,
    plus line break and tab); as LF when every line break is CR LF, announced by
    `[line breaks in the file are CR LF; ...]`; otherwise Go string literals, one per line,
    announced by `[written as Go string literals, ...]` and escaping `<` too. A fence whose
    text does not end with a line break is followed by `[no line break at the end]`. The
    tag escape adds one backslash after `<` before any run of backslashes and one of the
    prompt's tag names, and reading back removes one (a bijection); the preamble explains it
    only when it was used. Attributes escape `& " < >` and every unsafe rune as `&#xH;`,
    which stands for its code point. Editor notes are `[bracketed]` lines that stand only
    where no value can. Thread notes stay one line and shown-safe (`display.SafeLine`): they
    are context, not bytes to map back. *Text route:* the one rendering serves all routes
    (R26 decision 4 stands); it holds no control character but line break and tab, so a
    `Typist` must paste it as one bracketed paste (written on `textsink.Typist.Type`).
    *Line length:* lines of the renderer's own words are at most 100 bytes (tested);
    lines that carry a value (a path, a quoted line, a body line) are never wrapped, since
    that would change the bytes; they are bounded only by the quote cut (`MaxQuote`).
    **Doubt:** a value line can still be long (minified code); terminal agents take long
    pasted lines, but none was tried with a real TUI.

14. **Experiment: a cheap model as the agent** (2026-11-20, not a test). Corpus prompts 05
    (changed), 08 (CRLF, two comments) and 15 (three files, a note) were each given, with
    nothing else but a copy of the files as at sending, to a small-model subagent told it was
    nothing else but a copy of the files as at sending, to a Claude Sonnet subagent told it was
    a terminal coding agent. *Located:* 6 of 6 comments; it edited the commented lines only
    (05: it read the `<now>` block and saw the ask was already met; 08: kept CR LF; 15: put
    the text in the right doc comment though the selection began one line early). *Reply
    form:* every final message was the answer lines alone, and `ParseReplies` takes all of
    them (`TestParseRepliesRecordedAnswers`). *Failed:* in 15, "Rename HandedOver to
    TypedOrCopied? ..." was done (a rename across files), not answered. Wording changed: the
    how-to-answer section now says "A comment that asks a question gets an answer, not a
    change: reply, and edit nothing for it." A rerun of 15 with it still renamed: the model
    reads "Rename X?" with a reason as a request, which a human might too. Kept the line (it
    states the contract; 08's plain question was answered both times). **Doubt:** the
    question/instruction split is in the human's words, not the format; a per-comment
    "question" flag set in the editor would settle it, and is the owner's call. The third
    comment of 15 ("list the three routes") was declined because the copy held only three
    files; that is the experiment's limit, not the prompt's.

## Departures from note 03

| Note 03 | Here | Why |
|---|---|---|
| `Provider{Current, Watch}` and `Port{Send, Withdraw, Stop, Events, Answer, OpenTranscript}` | `Port{Sessions, Send, Subscribe}`, optional `Answerer`; `Active` helper | the smallest seam that carries the feature; `Stop` left out on purpose (decision 2) |
| `Events` returns a channel | `Subscribe` takes a callback | ordered delivery without a buffer-size decision |
| `Send(…, mode Queue|Steer)` | no mode; no steering | steering is an interruption the owner has not asked for |
| `Review{Text, …}` formatted by the editor, port stays dumb | `Render` lives in `agentport`, ports get a `Prompt` | the brief puts rendering here; ports are still dumb about comments |
| `Receipt` with `Queued/Delivered/Dropped` | delivery state lives on the batch in the sidecar (`comments.DeliveryState`, ten states) | it must survive a restart |
| `Withdraw` on the port | `Outbox.Withdraw`, only while the editor still holds the batch | pulling a prompt back out of an agent's queue is v2 work |
| Payload text of §3.5 | same structure; `status` is one of `current, moved, changed, orphaned, unchecked`; `was_lines` added; answer forms listed once with the ids | the note's example mixed "moved" with changed text |
| Reply tool (`review_reply` over MCP) | not here; `EvReply` is where it would arrive | needs the harness (note 03 Q5) |
| Dual v1/v2 ACP client | v1 only | below |
| `acpport` behind a build tag | plain package `agentport/acp` | it has no dependencies to hide |
| `Host` (editor offers buffers, context, comments to the harness) | not written | not needed to send a batch |
| fs/read_text_file served from unsaved buffers | refused | the brief forbids importing `view/`; and v2 removes fs/* |

## Doubts

- **Doubt: the ACP wire shapes are unverified.** There is no copy of the ACP schema in `refs/`.
  Method names and payloads in `acp/wire.go` come from note 03 §1 and from an earlier
  prototype's `wire.go`, which itself marks parts as unverified. The adapter is
  tested only against `acptest`, which I wrote from the same reading. A real agent may
  disagree; every shape is in that one file.
- **Doubt: ACP v2 is not implemented.** Note 03 calls v2 the line that matters (the agent
  queues; turn end arrives as a `state_update`) and also says its field names are alpha and may
  shift. Writing an adapter against guessed names and testing it against a fake built from the
  same guesses would prove nothing, so I did not. The neutral side is ready for it and tested
  with the fake: `Acceptance.Queued`, `Caps.Queue`, the `queued` state, keyed turn ends.
- **Doubt: "written" is not "received".** For v1, `Send` succeeds when the bytes are written.
  If the agent dies before reading them the user sees `delivered`, then `uncertain` when the
  connection is found closed. Nothing is lost or duplicated, but `delivered` can be optimistic
  for a moment.
- **Doubt: an uncertain batch blocks the ones behind it** until the human decides. That keeps
  order; it also means one bad send stops the line for that session.
- **Doubt: no reconnect.** After the connection drops an `acp.Client` stays disconnected. Held
  batches stay held in the sidecar; a new Outbox over a new client adopts them by itself (F2).
  Whether a reconnected agent still has the old session is the agent's affair.
- (`Tracker` deleted 2026-11-24, unused.) **Doubt: ACP v1 has no query by key**, so `acp.Client` is not a `Tracker` and an uncertain
  batch there always waits for the human. `Tracker` is exercised only by the fake.
- **Doubt: a queueing Port that does not key its events** leaves its queued batches `queued`
  until a human reopens the comments. That is the price of not guessing (F8); such a Port
  should not claim `Caps.Queue`.
- **Doubt: what was sent is not stored.** The prompt is rendered at send time from the current
  state (F3); the sidecar keeps the sealed batch, not the bytes that went out.
- **Doubt: answers on the reading goroutine.** The ACP client writes its replies to permission
  requests while holding its lock; an agent that stops reading its stdin would stall the
  client's event handling until the connection closes.
- **Doubt: reply parsing is strict.** Only the last unbroken run of `id: done|reply|declined`
  lines counts. An agent that adds a sign-off after them gets no outcomes (the batch is still
  `done`, comments stay `sent` with no outcome: the "no change" nudge of note 03).
- **Doubt: the fake peer and the real world.** `TestChildProcess` runs the test binary itself as
  the agent, so pipes and process reaping are real; the agent's behaviour is not.

## Fix round after review 1 (2026-11-19)

For each finding: what made the whole class possible, and what now makes it impossible.

**F2. After a restart the Outbox knew nothing.**
*Possible because* delivery state had two homes, the sidecar and each Outbox's memory, and a
new Outbox started empty and learned only what a caller chose to `Send` again.
*Impossible now because* `NewOutbox` adopts every unfinished, bound batch from the Sink
(`Sink.Batches`), in the recorded hand-over order (`comments.Batch.Order`) and state. Held
batches resume by themselves; an uncertain one blocks its session and can be retried or
abandoned; a batch the agent had is asked after (F13) or becomes uncertain. `Send` uses only the
batch id and reads the rest from the Sink.

**F3. A held batch went out as it stood when sealed.**
*Possible because* `Render` was given the sealed snapshot at any later time.
*Impossible now because* the Outbox renders `Sink.BatchNow(id)` at the moment of sending: status,
lines, the text now and the path are read then, and items that differ from what was sealed are
marked (`changed_while_waiting`, `sealed_as`, `sealed_lines`, `sealed_file`,
`discarded_since`) with one preamble line. Golden: `testdata/render_waited.golden`.

**F5. A value could change the prompt.**
*Possible because* each value was escaped, or not, where it was written; ids and the root were
written raw.
*Impossible now because* `Render` writes values only through `esc(value, place)` (attribute,
one line, free text, fenced code) or `token(id)`; ids not of the documented form are replaced
by a stand-in, statuses and reasons are printed only if known. Code and bodies also get the
own-tag backslash, so even a quoted `</review>` is not a `</review>`.
`TestRenderHoldsItsStructureAgainstEveryField` puts seven attacks into each of 26 fields of
each item and of the batch and options, and counts the prompt's own tags.

**F6. A callback could wait for the goroutine it ran on.**
*Possible because* `OnChange` ran on the worker, which `Close` and `Flush` wait for.
*Impossible now because* `OnChange` runs on a goroutine of its own that nothing waits for and
that holds no lock. `TestOnChangeMayCallEveryMethod` calls every method from it.

**F7. See comments F7:** the binding is the Sink's, so no Outbox can rebind.

**F8. An unkeyed event was given to the oldest batch.**
*Possible because* attribution by position assumed that the agent was working on our batch.
*Impossible now because* an unkeyed event can belong only to a batch whose turn this Outbox's
own `Send` started (accepted, not queued) and that is still `delivered`. Queued batches and
adopted ones move only on keyed events; `EvTurnStart` (keyed) was added so a queueing Port can
say when a queued batch begins. My own earlier test asserted the old behaviour
(`TestQueueingAgentTakesItWhileRunning`); it contradicted the reviewer's test and was rewritten
to assert the new rule.

**F12. The ACP suite was flaky.** Two real causes, each reproduced by slowing one goroutine and
gone with the fix:
1. `Outbox.Flush` returned while a session's first `EvSession` was still on its way (the ACP
   client delivers it from its event goroutine; the fake delivered it inside `Subscribe`, which
   hid this). A batch was then still "held: waiting to hear from the session" when the test
   looked. Now the Outbox is not idle while a session it subscribed to has not been heard from.
2. If the agent died right after a prompt was written, the reader could report
   `disconnected` before `Send` had decided that the turn was lost, so `turn-end(lost)` came
   after it. `onClose` now leaves the state to `Send` in that window.
The test's own timing assumptions went too: it waits for the peer (`acptest.Peer.WaitPrompts`)
and for events, not for a clock.

**F13. Nobody could ask what became of a prompt.**
*Possible because* `Port` only carried events forward in time.
*Then (deleted 2026-11-24: no Port of the product implemented it)* a `Port` could implement `Tracker` (`PromptStatus(session, key)`): not received, queued,
running, ended. The Outbox asks for uncertain batches and for batches adopted while the agent
had them, when their session reports in. "Not received" settles to `held` (sent once more: not
a duplicate by the agent side's own word); "running"/"queued" settle to that; "ended" finishes
the batch. The interface says nothing about who holds the connection.

## Fix round after review 2 (2026-11-19)

**R2-1. Two Outboxes over one Book both sent one Held batch.**
*Possible because* "recorded first" was a write, not a claim: the Book's table allowed
Sending -> Sending, so every Outbox that had adopted the batch could record Sending and call
`Port.Send`. *Impossible now because* Held -> Sending is a compare-and-set in
`comments.Book.SetDelivery` (check and record under the Book's lock; Sending -> Sending removed
from the table), the `Sink` contract says so (promise 9b), and the Outbox that loses the claim
(`ErrTransition`) marks the batch "being handled by another window" and leaves it. Across
processes the sidecar's exclusive lock means one Book per sidecar.

**R2-2. A Delivered batch of a vanished session had no way out.**
*Possible because* the restart check ran only once the session reported in, and a session that
no longer exists never does, while `Abandon` refuses a batch the agent has.
*Rule now (promise 9c):* every state that is not final has an exit the human can see. Held:
Withdraw/Abandon. Sending: one `Port.Send` call; crash or panic leaves Uncertain. Queued and
Delivered: the turn's end, or Uncertain as soon as the turn can no longer be followed: Subscribe
to its session fails (new), the session has not reported after a restart when the human Kicks
(new), the connection was lost, or the worker panicked on it (new). Uncertain: Retry/Abandon.

**R2-3. No goroutine of the Outbox or of acp had a recover.**
*Now* every goroutine under agentport/ starts through `internal/safego` (shared with ui since the
consolidation round; `Go`, `Run`, `Call`); `zz_nogo_test.go` fails on any other `go` statement
(acptest, a test-only peer, is exempt). The Outbox worker's loop recovers with its lock held:
the only places it lets go of the lock are Port calls, each guarded by `safego.Call` so a panic
in them becomes an error (a panic in `Port.Send` makes the batch Uncertain, never "not sent").
The batch it was on (`o.cur`) becomes Uncertain with the panic in Detail; a Held one is skipped
until Kick, so the same panic does not loop; `Outbox.Fault` reports the first one. Events are
taken one at a time so a panic loses only its own. acp: a panic in the reader ends the
connection as a close would (turn: StopLost, Detail naming the panic); a panic in a
subscriber's callback is recovered and counted (`Stats.Panics`); a panic during the prompt
write is "uncertain", never "not sent".

**R2-5. Agent control characters reached stored notes, Detail and permission titles.**
*Now* one function, `internal/display.Safe` (new small package), escapes C0/C1 controls,
invalid bytes, format and bidi characters and line/paragraph separators; it keeps newline and
tab and is idempotent, so every boundary may apply it. acp applies it to every string meant for
reading (message text, activity title/kind/status, question and option titles, error messages,
stop reasons, agent name); the Outbox to every Delivery.Detail; comments to every agent- or
port-reported text it stores. Data the editor acts on (activity Path, option ids) is passed
raw. The repo already had three printers (the dtreview command, since retired; cmd/dtdiff; review/reviewdoc), none
importable; reviewdoc's must stay injective, so it was not replaced.

**Doubts.**
- `Outbox.Fault` and `Stats.Panics` are new; nothing in ui shows them yet.
- A subscriber panic in acp loses that event for that subscriber only; the Outbox's own
  callback (`post`) only appends to a slice, so this is about other subscribers.
- (Settled in the consolidation round: a timer, `OutboxOptions.Silence`, below.)
- (Settled in the consolidation round: `ui/internal/safego` and `agentport/internal/safego` are
  now one package, root `internal/safego`; both source tests still ban a bare `go`.)
- Comment bodies typed by a human are not escaped by comments/; their display (view/ui) must.

## Consolidation round (2026-11-20)

**A silent session no longer waits for Kick.** `OutboxOptions.Silence` (default
`DefaultSilence` = **10 s**; negative turns it off): a batch adopted while the agent had it
(Queued, Delivered) whose session was subscribed but has not reported (no `EvSession`) for that
long becomes Uncertain, with the same "its session cannot be reached" detail as Kick. The timer
looks every Silence/4 (2.5 s), so the batch turns between 10 and 12.5 s after the subscription.
Why 10 s: a session that exists answers a subscription at once; 10 s covers a slow harness and
is short enough that "agent working" never stands for a vanished session for long. A session
that is gone outright (Subscribe fails) was already Uncertain at once. `SessionLost(detail)`
tells the editor which Uncertain batches are of this kind. A panic in the timer is kept for
`Fault`. Tests: `silence_test.go` (timer alone; timer off leaves it to Kick).

**One `safego`.** `internal/safego` at the module root (this package's version: `Go`, `Run`,
`Call`, `Error` with its stack); ui imports the same. `zz_nogo_test.go` is unchanged and still
bans a bare `go` under agentport/ (its exception now matches nothing: safego is outside the tree).

## Three routes (R26, 2026-11-20)

Piyush: "Agent connection is through ACP, TUI and/or harness." One interface (`Port`), three
routes, one Outbox, one renderer.

| Route | Package | States it can reach | Answers |
|---|---|---|---|
| `acp` | `agentport/acp` (unchanged) | Held, Sending, Delivered, Done/Failed; Uncertain | yes |
| `harness` | none yet (`agentport/harness` and its `Holder` = `Port` + `Tracker` deleted 2026-11-24, unused), fake in `harness/fakeharness` | Held, Sending, Queued (harness has it), Delivered (turn began), Done/Failed; Uncertain, settled by the harness's records | as the harness forwards them |
| `text` | `agentport/textsink` over a `Typist` (harness types into a terminal) and/or a `Clipboard` | Held, Sending, **HandedOver** (final); Uncertain if typing failed part way | never |

1. **The route is part of the session id.** `Routes` was one `Port` over the routes' Ports
   (deleted 2026-11-24, unused: the editor puts one route's Port under the Outbox); its
   session ids are `Routed(route, id)` = `"harness:abc"`. A batch's `Target` is bound once
   (comments 11a), so its route is bound with it: it survives restarts, shows on every
   `Delivery.Route` (from `RouteOf`), and no code path can send it by another route. `Routes`
   forwards to exactly the named route; a missing route is `ErrNoSession` (held, "cannot reach the
   session"). **No silent fallback:** falling back is a human abandoning or withdrawing the batch
   and sending its comments again to another route's session, both visible.
2. **`HandedOver` is a new final delivery state in `comments`** (outside this package: the one
   change there; Sending -> HandedOver only; comments stay Sent; no outcome is accepted). A
   `Port` says it with `Acceptance{HandedOver, Detail}`. A text sink can never say Delivered,
   and since it emits nothing but `EvSession`, nothing can move the batch on. A crash after the
   hand-over was recorded restarts as HandedOver (final, not adopted, not resent); a crash while
   typing leaves Sending, which the Book turns into Uncertain (never retyped without Retry).
3. **One at a time on the text route.** After a hand-over nothing tells when it was taken, and
   the clipboard would be overwritten by the next batch. The Outbox marks the session
   `StateHandedOver` at once (so it does not try the next batch before the Port's own event
   arrives) and holds the next batch ("waiting for you to say the previous batch was taken")
   until the session reports another state; `textsink.Port.Taken(session)` is the human's
   word for that.
4. **The text is `Prompt.Text`, unchanged** (amended by 16: the text route hands over
   `Prompt.Compact` by default, `Prompt.Text` when set to rich). The Outbox renders once with `Render` for every
   route; the text sink passes that string as is (`Files` are dropped: the text names every
   file). `TestRenderingIdenticalAcrossRoutes` compares the bytes the ACP peer, the harness, the
   terminal and the clipboard got.
5. **Text-sink errors say what is known.** Clipboard error: nothing handed over
   (`ErrDisconnected`, held). Typist `ErrNoSession`/`ErrDisconnected`: nothing typed (held). Any
   other typist error: part may have been typed (`ErrUncertain`).
6. **The harness implements `Port` + `Tracker`**, following note 11 §4.4 ("receive a batch" is
   `Send`). Departures: `Tracker` is required (the harness keeps records; without them an
   Uncertain batch waits for a human), and note 11's `Reveal`, `TaskControl`, `Output` are not
   here (delivery does not need them). The assumptions were written in `harness/harness.go` (deleted
   2026-11-24; read it at 6370abcc) as questions H1 to H9 for the harness side; the main one is H1: `Acceptance{Queued}` means "the
   harness recorded it", and only `Acceptance{}` means "the agent's turn on it began".

**Doubts.**
- **Doubt: the harness's real API is unknown.** `Holder` was `Port` + `Tracker` (deleted) because note 11
  says so; H1 to H9 may all be wrong. The fake harness reuses `agentport/fake`, so it proves the
  editor side against the editor's own reading.
- **Doubt: `Taken` is not wired.** Nothing in ui calls `textsink.Port.Taken` yet; the GUI needs a
  "taken" button next to a handed-over batch, and the real clipboard and a real `Typist`.
- (Settled in the routes fix round below: the "not yet taken" hold is now in the sidecar.)
- **Doubt: a terminal session's busy state is ignored.** Typing into a TUI agent mid-turn is what
  a human would do (most queue it); the text route reports idle unless its holder says
  disconnected.
- (Gone with `Routes`, 2026-11-24.) **Doubt: `Routes.Sessions` hides a route that fails to list**, so `Active` does not fail
  because one route is down; batches bound to that route's sessions show "cannot reach".
- HandedOver batches leave their comments Sent with no outcome until a human resolves or
  reopens them; the tray says "handed over: arrival cannot be confirmed · via text".

## Fix round after review 1c (2026-11-20)

Classes, not cases: no timer waits on an unbounded call; shutdown is ordered; a log the UI points
to exists.

1. **The worker never calls the Port** (amends decision 7). `Subscribe`, `Send` and
   `Tracker.PromptStatus` each run on a goroutine of their own (`portCall`); their results come
   back as closures the worker applies under the lock, at the place in its pass where `pump`
   used to see its `Send` return (after events, subscriptions and inquiries). So one session
   whose call does not return holds up no other, and the sidecar still sees changes in order
   from one goroutine. At most one call per session is in flight; that session's events wait
   (`session.held`) until the call's result is applied, as when the worker waited for the call.
2. **Calls with a context are bounded**: `OutboxOptions.CallTimeout` (default 30 s) cancels
   them; a `Send` that times out is Uncertain like any context error. **`Subscribe` has no
   context, so it is detached**: the silence timer counts from the start of the call (`subAt`),
   and `unheard` includes a session still being subscribed to. A `Subscribe` that never returns
   makes the adopted batch Uncertain after `Silence` (`TestZZReview1cHangingSubscribe...`).
3. **`Close` waits for everything it owns**: the worker (which first applies the results of the
   cancelled context calls), the silence timer, and the notifier, so every change made before
   `Close` has been through `OnChange` when it returns (the `TestOnChangePanic...` flake: 0 of
   500 after, about 11 in 300 before). Called from `OnChange`, `Close` does not wait for the
   notifier (its caller): it knows by the goroutine id the notifier recorded (`goid`, read from
   `runtime.Stack`). It does not wait for a `Subscribe` that has not returned; that one's
   subscription is cancelled when it returns, and nothing of it reaches the Sink.
4. **Every panic the Outbox recovers is logged** with its stack through `display.Logf` (`keep`
   for Fault, `guard` for Port calls), so "outbox: ... (see the terminal)" points at something.

- **Doubt: a Port that ignores its context** still holds its own session (and `Close`) for as
  long as it ignores it; the contract (port.go) says to honour it, and nothing else is held.
- **Doubt: `goid` parses `runtime.Stack`'s header**, which Go documents only by example. If it
  ever failed to parse, ids would read 0 and `Close` from `OnChange` would deadlock;
  `TestOnChangeMayCallEveryMethod` and `TestReview1_OnChangeCallingCloseDeadlocks` catch that.
- A stress run found the worker spinning with `o.mu` held after `Close` when events were still
  queued (the wait ignored them only while open); the closed worker now drops them. 500 runs of
  the `OnChange` and 1c tests under -race pass.

## Fix round after the routes review (2026-11-20)

**Not taken was lost on restart.** *Possible because* a fact that gates sending lived only in a
Port's memory (`textsink`'s waiting flag), while decision 6 had put the other one (`sending`) in
the sidecar. *Rule now:* every delivery fact that gates sending is in the sidecar.
`comments.Batch.Taken` (new; journal event `taken`; `SetDelivery` with `DeliveryUpdate.Taken`,
the one change a final state accepts, so the `Sink` interface did not change). The Outbox reads
the gate from the Sink: at start every HandedOver batch not Taken holds its session (and the
Outbox subscribes to that session even with nothing queued, to hear the human); after a
hand-over it holds the session itself instead of faking the Port's state. Only the human's word
releases it: new event `EvTaken` (keyed with the batch; unkeyed means "the hand-overs from before
this Port started", and releases only batches the Outbox adopted from the Sink, so a stale word
cannot release a batch handed over in this run). The Outbox records it Taken.

**Text route claims.** *Possible because* "is it waiting" and "mark it waiting" were two steps,
the mark came after typing, a partial hand-over released the session, and ids were passed to
the Typist unchecked. *Rule now* (textsink promises 3 to 6): `Send` looks the session up among
those the route lists (empty id, clipboard without clipboard, unlisted terminal:
`ErrNoSession`, nothing typed), then
checks and claims it in one step. The claim is held while typing, after a whole hand-over, and
after a partial one (or a panic in the Typist); a claimed session reports `StateHandedOver`,
never idle, and a second sender gets `ErrBusy`. `Taken` releases it (not while typing). Only a
whole hand-over is `Acceptance{HandedOver}`.

My own `TestTextSinkFailures` retried a half-typed batch without the human clearing the
terminal; it now says `Taken` first (the reviewer's test calls that retype a bug).

- **Doubt: after a restart a half-typed batch's claim is gone.** The batch is Uncertain in the
  sidecar and blocks its session, but a human Retry then types without anyone having said the
  terminal is clear. Retry is itself the human's act; a "terminal clear" record could join
  `Taken` if that is not enough.
- **Doubt: old sidecars.** HandedOver batches written before this round have no `taken`, so
  their sessions wait for one Taken after upgrading.
- **Doubt: two windows, unkeyed Taken.** After a restart a single unkeyed `EvTaken` releases
  every adopted untaken batch of that session, in every window that adopted them; correct for
  one-at-a-time (there is at most one), and only old sidecars can hold more.
- `wire`'s `TestImportRules` fails on `spikes/embed` (Fyne) before and after this round; not
  touched.

## Not done

- ACP v2; `session/list`, `session/resume`, `session/fork`; authentication (`authenticate`).
- Steering, cancel, stop.
- Agent edits (`tool_call` diffs) as buffer transactions; follow-along beyond `EvActivity`.
- `elicitation/create` questions (only `session/request_permission` is surfaced).
- A real harness client and `Typist`, the real clipboard (the interfaces and fakes exist: R26
  above), the `Host` interface.
- Mapping editor paths to another machine's paths (`SessionInfo.Root` is passed to `Render` and
  that is all).
- Resuming the watch of a `delivered` batch after an editor restart: it stays `delivered` in
  the sidecar until a human reopens or resolves its comments.

## Depends on the owner

| Behaviour | Waits on |
|---|---|
| Whether `agentport/acp` is used at all, or a harness client implements `Port` | ARCHITECTURE question 1, note 03 Q1: who holds the agent connection |
| How `SessionInfo.Active` is set, and so what "the active session" is | note 03 Q2 |
| Whether `Caps.Queue` is ever true (harness or v2 agent queues) or the editor always holds | ARCHITECTURE question 1, note 03 Q3 and Q7 |
| Whether send is one click or passes a review sheet first (`Outbox.Send` is the click either way) | note 03 D2 |
| Structured replies through a tool instead of answer lines | note 03 Q5 |
| Outcome `edited` inferred from the agent's edits, and reject returning a comment to open | ARCHITECTURE question 2, note 03 Q6: do agents write through the protocol or to disk |
| Path mapping when the agent runs on another machine | note 03 Q4 |
| Whether permission questions show in the editor at all | note 03 Q11 |
| Whether prompts (comment bodies, code quotes) may pass through harness logs | note 03 Q12 |
| Which ACP version and adapters to verify against | note 03 Q7 |
| Whether a Port should say what became of a prompt (`Tracker`, deleted 2026-11-24 unused; a harness could, from its own records; ACP v1 cannot) | ARCHITECTURE question 1 |
| Whether the bytes of each sent prompt should be kept for audit | not asked yet; see the doubt above |

## The silence timer has an injectable clock (2026-11-20, stream B)

`silenceClock` (a package variable) gives the Outbox its silence clock: now,
ticks and stop. Production uses `time.Now` and a ticker; `export_test.go`'s
`UseFakeSilence` swaps in a clock that moves only on `Advance`, which returns
after the timer has looked (it sends the tick twice; the second is taken only
once the first look is done). `TestSilenceMakesAVanishedSessionsBatchUncertain`
now proves the batch is still Delivered 1 ns before the silence is up and
Uncertain at it, instead of "within 5 s"; `TestSilenceOffLeavesItToKick`
counts that no silence timer starts, instead of sleeping 100 ms. `subAt` comes
from the same clock.

Waits for async work (`TestCrashWhileSendingIsUncertainAfterRestart`, the ACP
route) poll with no deadline: a hang shows as the test binary's timeout, not
a wall-clock failure. `TestOnChangeSeesEveryChangeInOrder` uses Close, which
waits for OnChange, instead of polling. The reviewer silence tests
(`zz_review1c_silence_test.go`) still run on the real clock.

## Comments on removed lines (stream B, 2026-11-20)

Amends 10 and 13. A batch item with `Base` (a comment on lines the change removed,
comments `AddBase`) is rendered with `side="removed" base="<label>" base_id="<full id>"` on
its `<comment>` line, then the editor note
`[on lines the change removed: quote and lines are of the file as in the base named above]`
before `<code_as_commented>`; the quote is written like any other (13), so it maps back to
the base's bytes. Its unchecked note is `[the base was not open in the editor; position not
checked]`. The preamble gains two lines saying what `side="removed"` means, only when such a
comment is present, so every golden of before is unchanged. Its path is not put in
`Prompt.Files`: the file now may not hold those lines, or may not exist. The test parser
(`promptread_test.go`) reads the new attributes and notes; `base_test.go` renders a CR LF
quote holding the prompt's own tags, attached and not, beside a file comment, and reads it
back exactly. **Doubt:** not tried on a real agent; whether "removed" is clear enough to stop
an agent from looking for the lines in the file is untested.

### Fix round after the review-pane review (stream B, 2026-11-20)

Class: every sentence the prompt says about a comment on removed lines names the base it is
true of, and is true.

- When the base the comment was checked against (`Item.NowBase`) is not the one it was made
  in, the comment line also gives `now_base_id="<id>"` and the note is
  `[on removed lines: quote and was_lines are of base_id; lines are of now_base_id]`; the
  preamble says what `now_base_id=` (and `sealed_now_base_id=`, for a batch that waited) is.
  Otherwise the note is as before.
- Orphaned: `[not found (<reason>) in the base the review shows now; quote and was_lines are
  of base_id]`, never "find the code by the quote" (the agent's files are not where removed
  code is).
- The preamble no longer says the lines "are not in the file now": nothing checked that (the
  editor may hold a file that has them back). It says they are as they were in the base named.
- The test parser reads both new notes.

## 15. Fix round after the prompt review (stream B, 2026-11-20)

Amends 13 and the routes section. Reviewer tests: `zz_review_prompt_routes_test.go`,
`zz_review_prompt_render_test.go`. Fixer tests: `fix_prompt_test.go`, comments
`fix_prompt_test.go`.

- **Every gate that blocks sending is read from the shared sidecar at the claim.** Two windows
  share one Book and have one Outbox and one text sink each; the sink's claim and the Outbox's
  `untaken` map were per window, so window B copied over window A's unpasted hand-over.
  `comments.Book` now refuses Held -> Sending (`ErrGated`, a `*GateError`) while another batch
  bound to the same session is HandedOver and not taken, Sending, or Uncertain, in the same
  step as the claim; `Book.SendGate` gives the same reading for the Outbox's `blocked`, which no
  longer reads its own `untaken` map (kept only to subscribe and for a Sink without
  `SendGate`). `Book.WatchDelivery` (deleted 2026-11-24, see "Unused agent-wire code removed") told every Outbox over the Book of each delivery record;
  an Outbox with a batch waiting on such a gate looks again (no timer, no polling). EvTaken
  also releases the sidecar's untaken hand-overs for the session that this Outbox did not make
  (another window's): the keyed one, or all of them when unkeyed (textsink promise 6).
  Order behind another window's held batch and an agent that cannot queue stay per Outbox
  (**Doubt**: two windows may still send to one harness session in either order; the harness
  answers ErrBusy, so nothing is lost or interleaved).
- (Deleted with `Routes`, 2026-11-24: the editor never put a Port under `Routes`, so honesty on
  the text route rests on `textsink.Port` itself, which only ever hands over.)
  **Route honesty is enforced by `Routes`, not by the Port under a route (R26).** On RouteText
  a nil-error acceptance becomes `HandedOver` whatever the Port says; only EvSession and
  EvTaken pass Subscribe; `PromptStatus` is not asked (PhaseUnknown) and `Answer` is refused.
- **One escaping contract per context, each a standard reader's.** Golden change: the root
  line only (`Paths are relative to `/w`.`), every corpus golden and `render_*.golden`.
  - *Attributes:* HTML character references, read back with `html.UnescapeString`; the test
    parser no longer has a private `unattr`. HTML cannot carry bytes that are not UTF-8, NUL or
    U+0080..U+009F (`&#x85;` reads as "…"), and the prompt may not hold them raw (13). Such a
    value is shown with U+FFFD in their place and followed by `name_go="..."`: the inside of a
    Go literal, HTML-escaped. The preamble explains `_go` when one is present. Nothing is
    silently replaced; `TestPromptFidelityHostile` now checks paths, notes and roots of every
    hostile value, invalid UTF-8 included.
  - *Prose (the root):* a CommonMark code span, or, when the root holds a rune not shown as is
    or one of the prompt's own tags, a Go literal in a code span with a sentence saying so.
    Never entities.
  - *`<ask>` bodies:* a body with a line that opens a Markdown block that runs to its own end
    marker (a backtick or tilde fence, an HTML block of types 1-5 such as `<!--`) is written
    as a fenced block on the lines after a bare `<ask>`, so no Markdown view lets it swallow
    the next comment. Other bodies are unchanged. The test parser reads the new form.
  - **Doubt (one reviewer test left failing):** `TestZZReviewPromptAttrReadByHTMLReader`
    wants the file attribute to read by HTML as `dir/a\u0085b.go`. No HTML reference yields
    U+0085, so it holds only with the raw C1 control in the prompt, which DECISIONS 13 and
    `display.Unsafe` forbid (a terminal may act on it). The path is said exactly in `file_go`
    instead. Needs a ruling: change the test, or allow raw C1 in attributes.

## 16. A compact form for the text route (stream B, 2026-11-20)

Amends 13 (*Text route*) and Three routes 4. Asked by stream D after Piyush's run in
`cmd/miniharness`: one one-line comment on one line was pasted into a terminal agent as 23
lines (26 in corpus case 01), of which 1 was the code and 1 the comment.

- **Two forms, one renderer.** `Render` fills `Prompt.Text` (the rich form, unchanged, for ACP and
  the harness) and `Prompt.Compact` (`RenderCompact`). `textsink.Port` hands over `Compact` by
  default; `SetRich(true)` makes it hand over `Text`, and a `Prompt` without `Compact` (not
  made by `Render`) goes as `Text`. The choice lives in the text sink, not the Outbox, so it
  holds through any wrapper of the Port (ui's guard, `wire.Route`). Text route honesty is
  unchanged: still HandedOver, never Delivered.
- **The compact form.** Per comment: `path:lines` (now lines; was lines when the anchor is lost
  or unchecked), with ` (id)` only when the batch has several comments; state notes, each one
  short `[bracketed]` line, only when they apply; the quote, every line after `> `; the thread
  as `[earlier, me|agent: ...]`; the comment, every line after `| ` (fix round below).
  Blocks are separated by one empty line. Last, one line on how to answer: with one comment
  it names the id (`End with one line: c_9e3779b1: done|reply|declined | note. Questions get
  a reply, not an edit.`); with several, one shared line with `<id>`; it ends with ` Paths are
  relative to <root>.` when the root is known. Before the blocks only the human's batch note
  (`[note: ...]`) and, when the batch has an edit diff, `[I also edited the files since your
  last turn; keep my edits]`. No preamble, no batch id, no tags. One comment on one whole
  line: 4 lines; on part of a line: 5; a point: 4.
- **Context lines: none.** The quote is the selection itself, no lines around it: the agent
  has the file and `path:line`; Prefix/Suffix are for anchoring (a point shows a little of
  them, below). A quote over 40 lines shows its first 20 and last 10 with `[lines 21-90 of
  1-100 not shown]` between, as does a quote the Book already cut (fix round below).
- **Ids.** The full comment id (`c_` + 8 hex). It is the shortest form that stays
  unambiguous with no change to `ParseReplies`: a positional label (`1:`) or a prefix would
  need `ParseReplies` to map labels to ids and could match an answer to another batch or the
  agent's own prose; dropping `c_` saves two bytes for that same cost.
- **Exact where bytes need it, and only then.** Values that must map back are kept from 13: the
  quote is as is; CR LF quotes get `[line breaks in the file are CR LF]`; a quote with any
  rune not shown as is goes as Go literals after `[as Go string literals, ...]`; a quote not
  ending in a line break is followed by `[no line break at the end]`. A path, the batch note
  and a base label are as is unless they hold such a rune or start with `"`, `>`, `[` or `|`;
  then a Go literal; a path holding `:` is always a Go literal. A comment is as is unless it
  holds such a rune; then Go literals after `[comment as Go string literals, ...]`, each line
  still after `| `. No control character but line break and tab, so bracketed paste rules
  (13) hold.
- **States, one short note each.** Moved: `[moved; it was on 10-12]`. Changed: `[edited since
  the comment; it was on 37-55]` (the text now is not shown: the file is where the agent reads
  it; the rich form keeps `<now>`). Lost: `[anchor lost (quote not found): find the code by the
  quote]` (a point: `... by the text around the point]`). Unchecked: `[file not open in the editor; position not checked]`. Waited:
  `[changed while waiting to send; when sent it was current on 2 in old/path]`. Removed lines:
  `[on removed lines, as in base <label>]` (`; lines are of the base shown now` when checked
  against another base; lost: `[not found in the base shown now (...)]`; unchecked: `[base not
  open in the editor; ...]`). A comment by the agent: `[a comment the agent made]`.
- **Tests.** `compactread_test.go` is the compact form written as a parser. `TestPromptCorpus`
  reads every corpus case back from both forms with the same `checkFidelity` (path, lines,
  exact quote, comment, thread, ids through `ParseReplies`); for the compact form it does not
  ask for what the form leaves out by design (batch id, root, the diff's bytes, the text now
  of a changed comment). The corpus goldens show both forms with their line counts.
  `TestCompactOneLineCommentOnOneLine` (at most 5 lines), `TestCompactFidelityHostile` (the
  hostile values of 13 plus bodies that look like the form's own lines, with one and several
  comments), `TestCompactLongQuoteCut`, `TestCompactStates`. `TestPromptCorpusEveryRoute`:
  terminal and clipboard get `Compact`, and `Text` when set to rich.
- Line counts, rich -> compact (corpus): 01 26 -> 4, 02 27 -> 5, 04 52 -> 30, 05 68 -> 23,
  11 2181 -> 34, 15 53 -> 22, 17 32 -> 9.
- **Doubt: the agent's view.** Not yet tried on a real TUI agent or with the cheap-model
  experiment of 14; whether `[edited since the comment ...]` without the text now, and no
  root line, are enough is untested.
- **Doubt: nothing chooses rich in the app yet.** `SetRich` exists on `textsink.Port` (and so on
  `wire.Route`); no setting or flag in ui or cmd calls it (outside this stream's scope).

### 16a. Fix round after the paste review (stream B, 2026-11-20)

Reviewer tests: `zz_review_paste_compact_test.go` (8). Three classes, one rule each.

- **One structural rule makes every boundary unambiguous.** Every line of a comment's text
  starts with `|` (`| ` and the line; `|` alone for an empty one), every quote line with `> `,
  every note is one bracketed line, every value on a line of the form's own is one line (a Go
  literal when it could read otherwise). So no text a comment or a quote holds can read as a
  header, a quote, a note, the answer line or the empty line between blocks; the reader
  (`compactread_test.go`) splits blocks at empty lines and takes the comment as the `|` lines,
  with one comment or several. This replaces the case-by-case escaping (a body starting with
  `> `/`[`, header-like lines only with several comments). A path holding `:` is a Go literal
  (`"notes/v:2":3`), so `path:line:col` cannot misread it.
- **Every sentence is true and names only what the agent has.** The root is named, as the last
  sentence of the answer line (` Paths are relative to /w.`): always when known, since nothing
  in the text alone makes it obvious, and on that line because a line of its own would make
  one comment on part of a line 6 lines (Piyush's bound is 5). A point (no selection) shows
  where in its line it is: `[at the point between "	x := computeTotal(" and "a, b)"]`, Go
  literals of at most 40 bytes of its line on either side, from Prefix/Suffix. No column: it
  is unknown when Prefix was cut at 200 bytes and means different things to different tools
  (bytes, runes, tab width); the text around is exact. A lost point says `find the code by the
  text around the point`, and a point with nothing kept says so; `by the quote` only with a
  quote.
- **Cut notes in lines, never a claim about the file from a cut.** A cut quote is shown in
  whole lines only (the head up to its last line break, the tail from its first, since a Book
  cut by bytes can fall inside a line) with `[lines 21-90 of 1-100 not shown]` between,
  numbered as the header's lines (a changed comment's quote: as the lines it was on, named in
  the note's `of`). `[no line break at the end]` is written only after the quote's real end.
  The cut quote's byte length is no longer in the compact text (the rich form keeps it); the
  corpus check asks for head and tail matching the selection and the named lines.
- Corpus goldens: every compact block's comment lines gain `| `, the answer line gains the
  root, 11's cut note is in lines, 17's point gains its place (8 -> 9 lines).
- **Doubt:** a quote cut inside one long line (a 5000-byte one-liner) shows no quote at all,
  only the cut note; the agent has `path:line`.

### 17. ACP tool call locations and ids (stream B, 2026-11-21)

Asked by stream A: `kgz -acp` shows an agent's questions in a strip and should name the request's
own files. Additive only; no other behaviour changed.

- **New fields.** `Question.ToolCallID string` and `Question.Files []Location` (from
  `session/request_permission`'s `toolCall.toolCallId` and `toolCall.locations`);
  `Activity.ToolCallID string` (from `tool_call` / `tool_call_update`). `Location{Path string;
  Line int}` is a new type rather than `FileRef`, whose doc promises a workspace path: an agent's
  path is untrusted and may be absolute, relative, outside the workspace or nonexistent. Ids and
  paths are data, passed as they came (promise 8); escaping for display is the client's
  (`internal/display`), checking before opening is whoever opens.
- **Lenient reading.** `locations` stays raw on the wire and is read entry by entry: not a list
  gives none, an entry without a non-empty string `path` is skipped, a `line` that is not an
  integer in 0..2^32-1 (or is null) is 0. A malformed list never fails the update or the request,
  so the turn goes on (`locations_test.go`). Before this, a malformed `locations` made the whole
  `session/update` fail to decode and the activity was dropped.
- `Activity.Path`/`Line` remain the first location, as before. A `tool_call_update` without
  `locations` gives an Activity with no Path (ACP: unchanged); merging updates by `ToolCallID`
  is the subscriber's.
- `acptest`: `Location`, `Locations`, `Turn.ToolCallAt`, `Turn.ToolCallUpdate`,
  `Turn.AskPermissionFor` (any toolCall shape, malformed included).
- **Doubt:** the shapes (`path` required, `line` optional unsigned) are from my reading of the
  ACP v1 schema, unverified against a real agent like the rest of `wire.go` (doubt in 11).
- **Fix after review (2026-11-21).** *A question is about the tool call it names.* Agents report
  locations on `tool_call` and then ask with only the id. The Client now keeps, per session, the
  latest known state of each tool call by id (title and locations; `Question` has no Kind, so
  kind is not kept) from `tool_call` (fresh state), `tool_call_update` and the request's own
  `toolCall` (absent fields keep, present `locations` replace, `null` and `[]` clear). The
  question's Title and Files come from that state. Bounded: emptied when a turn ends or the
  connection closes, an entry dropped when its call is reported `completed` or `failed`; at most
  256 calls remembered (later new ids are not, but a request still uses its own fields); ids over
  1024 bytes are passed on but not remembered. `Activity` is unchanged (still the update as it
  came; merging is the subscriber's).
- *One rule for numbers.* Every number read from the agent (location `line`, `protocolVersion`,
  JSON-RPC response ids, error codes) goes through `jsonInt`: any JSON number whose value is an
  integer in range, in any form (`7.0`, `1e1`, `-0`), is accepted, computed exactly from the
  text (never via float64); a fraction, out-of-range value, non-number or text over 64 bytes is
  rejected and skipped (`line` 0, a response id a stray, an error code 0, a version ErrVersion).
  Before, `7.0` read as line 0, and an error code `1.5` lost the whole reply.
- *Bounds.* At most 64 locations are read per tool call (later ignored); a path over 4096 bytes
  is skipped. Chosen as far above any real edit and far below the 32 MiB line limit.

## acp: writes through us are conditional (R39 (2), 2026-11-21, stream A builder, kept tight)

`acp.Options.Files` (nil by default: no file system offered, promise 7 as before). With it the
agent gets `fs/read_text_file` and `fs/write_text_file`; the Client remembers per path the
revision the agent last read or wrote, and a write is conditional on it: a file that moved on is
refused with JSON-RPC error -32001 "stale, re-read: …" and nothing is written (`files.go`,
`files_test.go`). Reads come from whatever `Files` reads (disk, not unsaved buffers: the table
row above still holds for buffers). Not wired into `kgz -acp`; `acptest.Peer.CallErr` added.

## A batch is checked as it goes out (job G, R84, 2026-11-23; front's ruling)

- A Sink may have `AtSend`. It is called on the send's goroutine, after the claim and before
  `Render`; it only reads, and fails nothing: a failed read is not an error of Port.Send.
- What it cannot bear out is still sent with the quote as written, status "changed-since", one
  note in both forms, never `lines=` and never current.
- `Prompt.Items` is what `Text` and `Compact` were rendered from, so a Port that hands over data
  (embed) cannot disagree with the text by reading the Book a second time.
- **Doubt:** `Prompt.Files` still links a lost comment's old line (ACP's resource link).

## Unused agent-wire code removed (dead-code group B, 2026-11-24)

Deleted because nothing in the product reaches it (cmd/dt, embed, miniharness). Proof per
symbol: `deadcode`, `git grep`, and the one `NewOutbox` call (ui/workspace.go) with its Port
and Sink. Sections above that name these describe code that is gone.

- **`Routes` / `NewRoutes`.** The editor puts one route's Port under the Outbox: an ACP client,
  `wire.TextRoute` (a `textsink.Port`, bare session ids), embed's host port, or the demo agent.
  `Route`, `Routed` and `RouteOf` stay (agentproc names its session `acp:NAME`; the tray shows
  the route of a batch's target).
- **`agentport/harness` (`Holder`).** No harness Port exists; `Holder` (`Port` + `Tracker`) had
  no implementer outside the test fake and no caller. Its doc held the harness assumptions H1
  to H9: read them at 6370abcc `agentport/harness/harness.go` when a harness is built.
  `harness/fakeharness` stays: the text-route tests use it as their `Typist` and clipboard.
- **`Tracker`, `PromptStatus`, `Phase*`.** No Port of the product implements `Tracker` (acp,
  textsink/wire, embed's host port, demoagent's fake), so the Outbox's `inquire` always took the
  "cannot tell" branch: an adopted Queued/Delivered batch becomes Uncertain once its session is
  heard from, an Uncertain one stays until a keyed EvTurnStart/EvTurnEnd or the human. That
  branch is now all `inquire` does; `answered` is gone, as are `fake.Tracking`, `Agent.Has`,
  `Agent.Asked`, `fakeharness.Harness.PromptStatus` and ui's `guardedTracker`.
  `Sink.SettleDelivery` stays: an Uncertain batch whose keyed EvTurnStart arrives is settled
  Delivered through it (`handle`, EvTurnStart).
- **The Outbox's sink watcher (multi-window gate-watching).** The goroutine "agentport outbox
  sink watcher" (`watchSink`), the fields `sinkWake`, `wdone`, `stopWatch`, `gated`,
  `gateReasons`, the `deliveryWatcher` Sink interface, and `comments.Book.WatchDelivery` (with
  the Book's `watchers`, `nextWatch`). The only Sink the product gives an Outbox is ui's
  `bookSink`, which does not implement `WatchDelivery`, so the goroutine never started (`wdone`
  was closed in `NewOutbox`; `Close` never waited on it). **Doubt (unchanged behaviour):** two
  embed Editors given one `Options.Book`: B's batch gated by A's untaken hand-over stays Held
  after A's human says taken, until B's Outbox next works (a session event, Kick, Retry, a new
  batch). Test deleted with it: `TestTwoWindowsTakenInOneReleasesTheOther`.
- **Kept: `sendGater` / `Book.SendGate`.** Also not forwarded by `bookSink`, but deleting it made
  `TestRandomScripts/seed13` spin forever: `blocked` says go, the Book's claim refuses
  (`ErrGated`), `pump` retries the same batch at once with `o.mu` held. **Doubt (open bug, found
  2026-11-24):** ui's `bookSink` has exactly that shape today (no `SendGate`), so the product's
  Outbox can spin the same way; reproduced on 6370abcc with the rig's Sink wrapped to
  `bookSink`'s method set. Fix belongs to the agent-wire owner (forward `SendGate` in
  `bookSink`, and/or never retry a gated claim in the same pass). Fixed by h11, both ways
  (see below); the watcher stays deleted (manager's ruling, h11).

## The pump never retries a refused claim in the same pass (h11, 2026-11-24)

- `pump` tries each batch at most once per call (`tried`). A Sink's gate refusal of Held ->
  Sending (`comments.GateError`) leaves the batch Held with the gate's reason and is tried again
  at the next wake (an event, a returned call, Kick), with o.mu released. Before, the
  gate branch `continue`d back to the same batch: a spin under o.mu that froze the editor.
- It was reachable with one editor and its own Book, not only two editors on one Book: `taken`
  keeps the release when the Sink cannot record Taken (journal failure), and a Sink without
  `SendGate` (ui's bookSink then) let the claim through to the Book's refusal.
- ui's bookSink now has `SendGate`, so the gate is read before the claim. The sink watcher
  (`WatchDelivery`) is not brought back (manager's ruling, h11): with one live Editor per Book
  the gate opens only through the Outbox's own calls (Ready/EvTaken, a turn's end, Abandon) or,
  for a record the journal could not write, the silence timer's wake. A host using agentport
  with two Outboxes over one Sink, or writing the Sink itself, must Kick.
- Round 2 (front's ruling): the Outbox's record is the truth. A move, an outcome or a taken
  the Sink could not write (`comments.ErrNotWritten`) is kept and written, in order, at later
  wakes (`resync`; the silence timer wakes the worker while anything is unwritten), so the
  Book is walked along the same path once it writes again. A refusal (`ErrTransition` and the
  like) drops the record: the Sink moved otherwise and nothing would make it take it. A gate
  held by an unwritten record says "the comments file cannot be written…", never "waiting for
  you to say…" again. A claim the Sink could not write is made again at those wakes.
- embed refuses a second live Editor over one Book (ErrBookInUse), so two Outboxes over one
  Sink happen only to a host using agentport directly; `elsewhere` and the gate still cover it.
- **Doubt:** with Silence < 0 (the timer off) an unwritten record waits for the next event or
  Kick instead of the timer.
