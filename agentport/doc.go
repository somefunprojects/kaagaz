// Package agentport is the editor's side of "send this batch of comments to
// the active agent session": the Port an agent connection must offer, the
// prompt a batch is rendered to, and the Outbox that delivers batches without
// ever interrupting the agent.
//
// Nothing here says who holds the agent connection. A Port may be the ACP
// adapter in agentport/acp (the editor holds a child process), a client of a
// separate harness, or the scriptable agentport/fake. The package imports
// comments for the Batch type and nothing from view, port or backend.
//
// # Promises
//
// Rendering
//
//  1. Render is a pure function of its arguments: the same batch and
//     options give the same bytes (golden files in testdata).
//  2. Every item of the batch appears once, in batch order, with its id,
//     file, line range, the code as commented and the body.
//     2a. No value can change the prompt's structure: every value is written
//     through esc or token (render.go), in an attribute, on one line, as
//     free text or in a fenced block. Whatever a body, a path, an id, a
//     note or a session's root contains, the prompt has one <review>, one
//     <comment> per item and one <how_to_answer>, and ends with the
//     closing of the review.
//  3. ParseReplies reads only the unbroken block of answer lines at the end
//     of a text, only for ids it was given, and drops an id that appears
//     twice. It never infers an answer from prose.
//
// Outbox
//
//  4. Never interrupts: nothing in this package cancels, stops or steers a
//     turn; Port has no method that could.
//  5. Bound session: a batch is only ever sent to the session first named
//     for it. The binding is kept by the Sink, so it holds across Outboxes
//     and restarts; another session is refused (comments.ErrBound).
//  6. Held, not dropped: while that session is running without being able
//     to queue, is waiting on a question, is disconnected or unknown, the
//     batch stays Held in the editor and Port.Send is not called. Delivery
//     is attempted again when the session reports a new state or on Kick.
//     6a. Sent as it stands: the prompt is rendered when the batch is handed
//     over, from the Sink's current state (BatchNow), and marks what
//     changed while it waited.
//  7. Order: batches for one session are handed over in the order they
//     were first given to an Outbox; a later one never passes an earlier
//     one that is Held, Sending or Uncertain. A new Outbox adopts every
//     unfinished batch from the Sink in that order and in its recorded
//     state, so this holds across restarts.
//  8. At most once, automatically: Port.Send is called at most once per
//     batch unless the agent side said that it definitely does not have it
//     (Send returning ErrBusy, ErrDisconnected or ErrNoSession), or a human
//     called Retry. Any other
//     failure, including a connection dropped mid-send, makes the batch
//     Uncertain: visible, blocking its session, never resent by the Outbox
//     on its own. Retry is then at-least-once by the human's choice.
//  9. Recorded first: Port.Send is not called for a batch unless the Sink
//     has accepted its Sending state. With comments.Book as the Sink this
//     means a crash at any point leaves the batch Held (not sent), or
//     Uncertain after restart, or in the state the agent reported.
//     9a. After a restart a batch the agent had (Queued, Delivered) becomes
//     Uncertain, because its turn can no longer be followed.
//     9b. Exclusive claim: two Outboxes over one Sink (two windows) never
//     both send a batch. Sink.SetDelivery to Sending must be a
//     compare-and-set (comments.Book's is); the Outbox that loses it shows
//     the batch as "being handled by another window" and leaves it.
//     9c. Every state that is not final has an exit the human can see.
//     Held: Withdraw, Abandon. Sending: lasts one Port.Send call, and a
//     crash or panic in it leaves Uncertain. Queued, Delivered: the turn's
//     end; and when the turn can no longer be followed (the session cannot
//     be subscribed to, it has not reported after a restart by the time of
//     Kick, the connection was lost, the worker panicked on it) the batch
//     becomes Uncertain. Uncertain: Retry, Abandon.
//  10. Twice is once: a second Outbox.Send of a batch returns
//     ErrAlreadyQueued; a second turn end or a second answer for a comment
//     changes nothing and is counted in Delivery.Ignored.
//  11. An event belongs to a batch only by its key, or, without a key, to
//     the one batch whose turn this Outbox's own Send started and that is
//     still running. A queued batch, and a batch from before a restart,
//     move only on keyed events. Events that belong to no batch are
//     dropped and counted (Outbox.Dropped). Late answers are applied only
//     through Sink.ReportOutcome, which decides (comments.Book: only while
//     the comment still waits on that batch).
//  12. Outcomes come only from structured replies (EvReply) or from
//     ParseReplies at a normal turn end. A turn that ends any other way
//     makes the batch Failed (its unanswered comments return to Open), or
//     Uncertain if the connection was lost.
//  13. OnChange runs on its own goroutine with no lock held and may call
//     every method of the Outbox, Close and Flush included. When Close
//     returns (called from anywhere else), every change made before it
//     has been through OnChange.
//  14. No panic on a goroutine this package (or agentport/acp) starts
//     ends the process: every one is started through internal/safego (a
//     source test bans a bare go statement). A panic in the Outbox's
//     worker or in a Port call it makes is recovered; the batch it was on
//     becomes Uncertain with the error in its Detail (Held stays Held and
//     is skipped until Kick), Fault reports it, and the worker goes on. A
//     panic in OnChange is recovered and reported by Fault. Every
//     recovered panic is written to the log with its stack.
//  15. Delivery.Detail has passed internal/display.Safe: no control,
//     invisible or direction-changing character from an agent or a port
//     reaches the screen through it.
//     And the Outbox's worker never waits for the Port: each Port call runs
//     on a goroutine of its own, one at a time per session, so a session
//     whose call does not return holds up only itself. Send is bounded by
//     OutboxOptions.CallTimeout; a Subscribe that does not return counts
//     as silence (OutboxOptions.Silence).
//  15. Delivery.Detail has passed internal/display.Safe: no control,
//     invisible or direction-changing character from an agent or a port
//     reaches the screen through it.
//
// Routes (R26)
//
//  16. A batch goes by the route its session id names (Routed, RouteOf) and
//     by no other: the route is bound with the session (5) and shown as
//     Delivery.Route. The Outbox never sends a batch to another session; a
//     human does, by abandoning or withdrawing and sending again.
//  17. A Port that cannot confirm arrival answers Acceptance{HandedOver};
//     the batch then ends HandedOver (final, never Delivered, never resent,
//     no outcome), and its session's next batch waits until a human says
//     it was taken (EvTaken; the Sink records comments.Batch.Taken). The
//     wait is read from the Sink, so it holds across a restart, like every
//     delivery fact that gates sending (Sending -> Uncertain, 9).
//  18. Every route gets the same Render output for the same batch.
//
// Not promised: see DECISIONS.md.
package agentport
