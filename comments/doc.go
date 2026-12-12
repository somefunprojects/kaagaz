// Package comments holds the editor's review comments: where each one is
// anchored, what it says, which batch it was sent in and what came back, and
// the sidecar log that keeps all of that across restarts.
//
// It imports no UI toolkit and nothing from view, port or backend. Package
// agentport renders a sealed Batch to a prompt and reports back through
// Book.SetDelivery, Book.RetryDelivery and Book.ReportOutcome.
//
// # Promises
//
// A reviewer may hold the package to each of these.
//
// Anchoring
//
//  1. A comment in an attached file follows edits through a marker
//     (marker.NeverGrows, marker.Collapse): text inserted exactly at either
//     end stays outside its range.
//  2. Status is derived, never stored, while a file is attached: Current
//     and Moved imply that the text of the range equals the quote byte for
//     byte; Changed means the marker still knows the range but its text
//     differs from the quote; Orphaned means the package does not know
//     where the comment is.
//  3. A comment whose whole range was deleted by one replacement is
//     Orphaned (ReasonTextDeleted) from then on, also after an undo, until a
//     human calls Reattach. Once written by Checkpoint, that survives
//     reloads whatever the file then holds.
//  4. Attach never guesses. A comment is placed only (a) at the offsets
//     of its last Checkpoint when the text hash equals the checkpoint's,
//     or (b) at an exact occurrence of its quote that is the only one,
//     or the only one whose stored prefix and suffix also match exactly,
//     or (c) failing any occurrence of the quote, at the only exact
//     occurrence of the text its range held at the last Checkpoint.
//     Otherwise it is Orphaned with ReasonQuoteNotFound or
//     ReasonQuoteAmbiguous. There is no fuzzy matching. By (b) or (c),
//     Attach (not Place) also asks for the whole stored prefix or suffix.
//  5. An orphaned comment is never deleted or hidden by this package: it
//     stays in List and Draft with its quote.
//     5a. A comment is made against the revision the human saw
//     (Selection.Rev): its quote, context and lines are the text of that
//     revision, and its position is where a comment made at that revision
//     would be now. Edits made in between show up as Changed or as
//     Orphaned (ReasonTextDeleted), never as another quote or another
//     place. A Selection.Quote that the buffer at that revision does not
//     bear out is refused (ErrQuote).
//
// Batches
//
//  6. Seal is atomic: one log record makes the batch and moves all of its
//     comments to Sent. A sealed Batch never changes except for its
//     delivery fields.
//  7. Orphaned comments are sealed only with SealOptions.IncludeOrphaned.
//  8. For one (batch, comment) the first ReportOutcome wins; later ones
//     return ErrOutcomeSet and change nothing. An outcome for a comment
//     that has since been reopened, resent, resolved or deleted returns
//     ErrStale or ErrNotFound and changes nothing.
//  9. Resolved is set only by Resolve (a human act). No delivery state and
//     no outcome resolves a comment.
//  10. When a batch becomes Failed, Rejected or Withdrawn, its comments
//     that are still Sent without an outcome return to Open. When it
//     becomes Uncertain they stay Sent.
//  11. Delivery states only move along the table on SetDelivery; Done,
//     Failed, Rejected, Withdrawn and HandedOver are final. HandedOver
//     (Sending -> HandedOver only) is the end of a route that cannot report
//     arrival; its comments stay Sent and it takes no outcomes. Uncertain becomes Held
//     only through RetryDelivery (a human accepting a possible duplicate)
//     or SettleDelivery (the agent side's word that it never had it).
//     11a. A batch is bound to the first Target given for it; any other
//     Target is refused (ErrBound), also when it comes from a journal.
//     Batch.Order records the order batches were first handed over.
//     11b. Every delivery fact that gates sending survives a restart in
//     the sidecar: Sending becomes Uncertain (12), and a HandedOver batch
//     no human has said was taken stays so (Batch.Taken false) until
//     SetDelivery with DeliveryUpdate.Taken records it, the one change a
//     final state accepts.
//  12. A batch found in Sending when the log is opened becomes Uncertain:
//     the editor stopped while sending and cannot know what arrived.
//     12a. The claim to send is exclusive: Held -> Sending is a
//     compare-and-set under the Book's lock (Sending -> Sending is not in
//     the table), so of any number of callers, Outboxes or windows that
//     saw a batch Held, exactly one moves it to Sending; the rest get
//     ErrTransition. Across processes one sidecar has one Book (16).
//
// Sidecar
//
//  13. A mutating method that returns nil has appended its record and, with
//     FileJournal's default options, fsynced it. A mutating method that
//     returns an error from the journal has not changed the Book.
//     13a. Every name the package creates on disk is durable before it is
//     relied on: OpenFileJournal syncs the directory of a sidecar it
//     created and the parent of every directory it created, and Compact
//     syncs the directory after its rename. (Exempt: the lock file and a
//     Rewrite's temporary file, whose loss loses nothing.)
//  14. The Book in memory always equals a replay of its journal: what is
//     applied is the record decoded from the line that was appended.
//     14a. No string that is not valid UTF-8 is stored. Text reported by an
//     agent or a port (notes, delivery detail, evidence) has its bad bytes
//     replaced by U+FFFD, and its control, invisible and direction-changing
//     characters escaped visibly (internal/display.Safe), before it is
//     stored or returned; everything else is refused with ErrUTF8.
//     14b. Every comment and batch id in the Book has the form ValidID
//     describes, and every state, outcome, status, reason and author is
//     one of the declared values, whether written here or replayed: a
//     record that says otherwise is skipped and reported.
//     14c. Nothing the Book returns shares memory with the Book.
//  15. A record is committed when its terminating newline is in the file.
//     An unterminated tail is cut off on open and reported. A terminated
//     line that is not a valid record is skipped and reported, never
//     repaired, and the file is not rewritten because of it.
//  16. FileJournal takes an exclusive advisory lock (Unix); a second
//     process gets ErrLocked. PerUser and InWorkspace name the sidecar
//     after the workspace's Canonical path, so one directory has one
//     sidecar however its path is spelled (symbolic links, letter case on
//     volumes that ignore it).
//  17. FileJournal stops at a failure it cannot undo (ErrBroken): after a
//     failed append whose bytes could not be cut back, nothing more is
//     accepted until it is reopened. A call that failed this way may be
//     found applied after reopening, whole, or not at all. Compact never
//     leaves a moment at which appends go to a file that is not the
//     journal. (Tested with a fault at every step: faultfs_test.go.)
//
// Not promised: see DECISIONS.md ("Not done", "Depends on the owner").
package comments
