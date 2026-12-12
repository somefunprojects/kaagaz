package comments

import (
	"errors"
	"fmt"
	"time"
)

// ID identifies a comment. It is opaque, short and safe to print in a prompt
// ("c_" and eight hex digits by default).
type ID string

// BatchID identifies a sealed batch ("b_" and eight hex digits by default).
type BatchID string

// Author says who wrote a comment or a note.
type Author string

const (
	Human Author = "human"
	Agent Author = "agent"
)

// State is the lifecycle state of a comment.
type State string

const (
	Open     State = "open"     // drafted; part of the next batch unless excluded
	Sent     State = "sent"     // sealed into a batch; see the batch's delivery state
	Resolved State = "resolved" // a human accepted the outcome
)

// Outcome is what the agent did about a sent comment.
type Outcome string

const (
	OutcomeNone Outcome = ""
	Edited      Outcome = "edited"
	Replied     Outcome = "replied"
	Declined    Outcome = "declined"
)

// AnchorStatus says how well the package knows where a comment is.
type AnchorStatus string

const (
	// Current: the range holds exactly the quote, on the lines it was
	// commented on.
	Current AnchorStatus = "current"
	// Moved: the range holds exactly the quote, on other lines.
	Moved AnchorStatus = "moved"
	// Changed: the marker knows the range, but its text is not the quote.
	Changed AnchorStatus = "changed"
	// Orphaned: the position is not known. View.Reason says why.
	Orphaned AnchorStatus = "orphaned"
	// Unchecked: the file is not attached, so nothing was checked.
	Unchecked AnchorStatus = "unchecked"
	// ChangedSince is said only as a batch goes out, never stored: the file
	// read then did not bear out the comment's place.
	ChangedSince AnchorStatus = "changed-since"
)

// OrphanReason says why a comment is orphaned.
type OrphanReason string

const (
	ReasonNone           OrphanReason = ""
	ReasonTextDeleted    OrphanReason = "text-deleted"    // its whole range was deleted
	ReasonQuoteNotFound  OrphanReason = "quote-not-found" // on Attach: no exact occurrence
	ReasonQuoteAmbiguous OrphanReason = "quote-ambiguous" // on Attach: several, context did not single one out
)

// DeliveryState is where a sealed batch is on its way to the agent. The
// states are shared with package agentport, which drives them.
type DeliveryState string

const (
	// Sealed: made, not yet handed to an outbox.
	Sealed DeliveryState = "sealed"
	// Held: the editor holds it (agent busy, waiting on a question,
	// disconnected, or behind another batch). Nothing has been sent.
	Held DeliveryState = "held"
	// Sending: the editor is handing it over right now.
	Sending DeliveryState = "sending"
	// Queued: the agent accepted it and holds it behind running work.
	Queued DeliveryState = "queued"
	// Delivered: the agent accepted it; its turn is running.
	Delivered DeliveryState = "delivered"
	// Uncertain: the connection failed while sending or during the turn.
	// The agent may have acted on all, part or none of it. Only a human
	// decides between RetryDelivery (may duplicate) and abandoning (Failed).
	Uncertain DeliveryState = "uncertain"
	// Done: the turn ended normally.
	Done DeliveryState = "done"
	// Failed: the turn was cancelled or ended in an error, or a human
	// abandoned the batch.
	Failed DeliveryState = "failed"
	// Rejected: the agent refused the batch outright.
	Rejected DeliveryState = "rejected"
	// Withdrawn: a human pulled it back before it was sent.
	Withdrawn DeliveryState = "withdrawn"
	// HandedOver: given to something that cannot report arrival (text typed
	// into a terminal, the clipboard). Final: nothing more will be heard of
	// it on its route, it is never resent, and its comments stay Sent until
	// a human resolves or reopens them. It is never "delivered".
	HandedOver DeliveryState = "handed-over"
)

// Final reports whether no further delivery state can follow s.
func (s DeliveryState) Final() bool {
	return s == Done || s == Failed || s == Rejected || s == Withdrawn || s == HandedOver
}

// Lines is a 1-based inclusive line range. The zero value means unknown.
type Lines struct {
	First int `json:"first"`
	Last  int `json:"last"`
}

// Anchor is what a comment remembers about the text it was made on. It is
// written when the comment is created (or reattached by a human) and never
// rewritten by edits.
type Anchor struct {
	// Quote is the commented text. If it was longer than
	// Options.MaxQuote, Quote holds its head and QuoteTail its tail.
	Quote     string `json:"quote"`
	QuoteTail string `json:"quote_tail,omitempty"`
	QuoteLen  int    `json:"quote_len"`  // bytes of the whole quote
	QuoteHash string `json:"quote_hash"` // SHA-256 of the whole quote, hex
	// Prefix and Suffix are up to 200 bytes of text on either side, used
	// only to choose between several exact occurrences of the quote.
	Prefix string `json:"prefix,omitempty"`
	Suffix string `json:"suffix,omitempty"`
	Lines  Lines  `json:"lines"` // as commented
	// Line is set for a point that is an empty line (Selection.Line).
	Line bool `json:"line,omitempty"`
}

// Truncated reports whether Quote holds only part of the commented text.
func (a Anchor) Truncated() bool { return len(a.Quote) != a.QuoteLen }

// SavedPos is a comment's position in a known text, written by Checkpoint
// (and when the comment is created or reattached).
type SavedPos struct {
	FileHash string `json:"hash"` // SHA-256 of the buffer's UTF-8 text, hex
	Start    int    `json:"s"`
	End      int    `json:"e"`
	Orphaned bool   `json:"orphaned,omitempty"` // its text had been deleted
	// Cur describes the text of the range when that was not the quote.
	Cur *Fingerprint `json:"cur,omitempty"`
}

// Fingerprint identifies a text exactly without storing all of it.
type Fingerprint struct {
	Len  int    `json:"len"`
	Hash string `json:"hash"`
	Head string `json:"head"` // its first bytes (all of it when short)
}

// Note is one line attached to a comment: an agent's reply or a human
// follow-up.
type Note struct {
	Author Author    `json:"author"`
	Text   string    `json:"text"`
	At     time.Time `json:"at"`
	Batch  BatchID   `json:"batch,omitempty"` // for an agent's reply: the batch it answers
}

// Comment is a comment as stored.
type Comment struct {
	ID     ID     `json:"id"`
	Path   string `json:"path"` // workspace path, slash-separated
	Body   string `json:"body"`
	Author Author `json:"author"`
	// Via is set on a comment that came from outside the editor (dt
	// comment): the program that sent it, untrusted text of at most MaxVia
	// bytes. Written once by AddVia; "" for every other comment.
	Via      string    `json:"via,omitempty"`
	State    State     `json:"state"`
	Outcome  Outcome   `json:"outcome,omitempty"`
	Batch    BatchID   `json:"batch,omitempty"` // the batch it was last sealed into
	Excluded bool      `json:"excluded,omitempty"`
	Anchor   Anchor    `json:"anchor"`
	Saved    *SavedPos `json:"saved,omitempty"`
	Notes    []Note    `json:"notes,omitempty"`
	Created  time.Time `json:"created"`
	// Base is set for a comment on the base side of a review (AddBase): on
	// lines a change removed, in the base version of the file, which never
	// changes. Path is then the base path, Anchor is of the base text, and
	// Saved holds the base file's hash and the range in it.
	Base *BaseSide `json:"base_side,omitempty"`
}

// BaseSide names the base a comment on removed lines was made in.
type BaseSide struct {
	// Base is the base's identity as the review keys it (reviewdoc.Scope:
	// the full SHA-256 of the base manifest).
	Base string `json:"base"`
	// Label is how a reader names that base ("HEAD 1a2b3c4d5e6f"); it is
	// what a prompt says the lines are from.
	Label string `json:"label"`
}

// BaseSelection is a range of the base version of a file as a review showed
// it: lines a change removed. Text is the whole base file, so that the
// quote, its context and its lines are of the base, never of the file now.
type BaseSelection struct {
	Base, Label string
	Text        string
	Start, End  int
	// Quote, if set, is the text the caller showed for the range; AddBase
	// refuses (ErrQuote) if Text says otherwise.
	Quote string
}

// View is a comment with what is known about it right now.
type View struct {
	Comment
	Status AnchorStatus
	Reason OrphanReason
	// Start and End are byte offsets at buffer revision Rev. They are
	// meaningful for Current, Moved and Changed.
	Start, End int
	Rev        uint64
	Now        Lines // the lines of [Start, End) now
	// NowBase is set for a comment on removed lines whose path has a base
	// attached (Book.AttachBase): the base that Status, Start, End and Now
	// are of. It may differ from Base.Base, the base commented on, whose
	// coordinates Anchor is in.
	NowBase string
	// Delivery is the delivery state of Batch while State is Sent.
	Delivery DeliveryState
}

// Item is one comment as sealed into a batch.
type Item struct {
	Comment ID           `json:"comment"`
	Path    string       `json:"path"`
	Author  Author       `json:"author"`
	Body    string       `json:"body"`
	Notes   []Note       `json:"notes,omitempty"`
	Status  AnchorStatus `json:"status"`
	Reason  OrphanReason `json:"reason,omitempty"`
	Anchor  Anchor       `json:"anchor"` // quote and lines as commented
	Now     Lines        `json:"now"`    // lines at sealing; zero if not known
	// Base is set for a comment on removed lines (Comment.Base): Path,
	// Anchor and Now are then of the base version of the file.
	Base *BaseSide `json:"base_side,omitempty"`
	// NowBase is View.NowBase at sealing: the base Status and Now are of,
	// for a comment on removed lines checked against an attached base.
	NowBase string `json:"now_base,omitempty"`
	// NowText is the text of the range at sealing when Status is Changed,
	// cut like a quote: NowTail holds the tail if NowLen > len(NowText).
	NowText string `json:"now_text,omitempty"`
	NowTail string `json:"now_tail,omitempty"`
	NowLen  int    `json:"now_len,omitempty"`

	// Since is set only by Book.BatchNow, never stored: what the item
	// said when it was sealed, if Status, Now, Path or the text now differ.
	Since *AsSealed `json:"-"`
}

// AsSealed is how an item stood when its batch was sealed.
type AsSealed struct {
	Status AnchorStatus
	Now    Lines
	Path   string
	// NowBase is Item.NowBase as sealed.
	NowBase string
	// Gone: the comment has been deleted since.
	Gone bool
}

// Batch is a set of comments sent as one unit. Everything but Delivery,
// Target, Detail and Taken is fixed when it is sealed.
type Batch struct {
	ID       BatchID   `json:"id"`
	Seq      int       `json:"seq"` // 1, 2, ... in sealing order
	Note     string    `json:"note,omitempty"`
	EditDiff string    `json:"edit_diff,omitempty"`
	Items    []Item    `json:"items"`
	SealedAt time.Time `json:"sealed_at"`

	Delivery DeliveryState `json:"delivery"`
	// Order is 1, 2, ... in the order batches were first handed over for
	// delivery (first Held). It is the order they are sent in after a
	// restart. Zero until then.
	Order  int    `json:"order,omitempty"`
	Target string `json:"target,omitempty"` // opaque: the session it is bound to, set once
	Detail string `json:"detail,omitempty"` // why it is in this state, for display
	// Taken: for a HandedOver batch, a human has said it was taken (pasted,
	// or seen in the terminal). Until then its session's next batch waits:
	// one hand-over at a time, kept across restarts like every state that
	// gates sending.
	Taken bool `json:"taken,omitempty"`
}

// DeliveryUpdate is a change of a batch's delivery state.
type DeliveryUpdate struct {
	State  DeliveryState
	Target string // kept if empty
	Detail string
	// Taken, with State HandedOver on a HandedOver batch, records that a
	// human said it was taken (Batch.Taken). It is the one change a final
	// state accepts; any other use is ErrTransition.
	Taken bool
}

// DraftItem is an open comment as it stands for the next batch.
type DraftItem struct {
	View
	// Included reports whether Seal with default options would take it.
	Included bool
	// Blocked says why not: "excluded", "orphaned" or "too long" (a body
	// over the Book's MaxBody, kept by another writer).
	Blocked string
}

// SealOptions tunes Seal.
type SealOptions struct {
	Note            string
	EditDiff        string // the human's own edits as a unified diff, if the caller has one
	IncludeOrphaned bool
	Except          map[ID]bool // left open: the caller could not check their place
}

// Selection is a byte range of a buffer at a revision: what the human was
// looking at. Quote, if set, is the text the caller showed for that range;
// Add and Reattach refuse (ErrQuote) if the buffer at Rev says otherwise.
type Selection struct {
	Rev        uint64
	Start, End int
	Quote      string
	Line       bool // an empty range is the empty line it is on, not a point
}

// Range is a byte range.
type Range struct{ Start, End int }

// Errors.
var (
	ErrNotFound    = errors.New("comments: no such comment or batch")
	ErrNotAttached = errors.New("comments: file is not attached")
	ErrAttached    = errors.New("comments: file is already attached")
	ErrEmptyBody   = errors.New("comments: empty body")
	ErrTooLong     = errors.New("comments: text too long")
	ErrRange       = errors.New("comments: range outside the text")
	ErrState       = errors.New("comments: not allowed in this state")
	ErrEmptyBatch  = errors.New("comments: nothing to send")
	ErrBusy        = errors.New("comments: buffer kept changing; try again")
	ErrPath        = errors.New("comments: invalid path")
	ErrQuote       = errors.New("comments: the selection does not hold the quoted text at that revision")
	ErrUTF8        = errors.New("comments: text is not valid UTF-8")
	ErrInvalid     = errors.New("comments: record has an id or a value that is not allowed")
	ErrBound       = errors.New("comments: batch is bound to another session")

	ErrOutcomeSet  = errors.New("comments: outcome already reported")
	ErrStale       = errors.New("comments: comment is no longer waiting on this batch")
	ErrNotInBatch  = errors.New("comments: comment is not in this batch")
	ErrBadOutcome  = errors.New("comments: invalid outcome")
	ErrBatchClosed = errors.New("comments: batch delivery is final")
	ErrTransition  = errors.New("comments: delivery state cannot change that way")
	// ErrGated: another batch for the same session holds it (see GateError).
	ErrGated = errors.New("comments: another batch holds the session")

	ErrLocked = errors.New("comments: sidecar is in use by another process")
	ErrClosed = errors.New("comments: closed")
)

// GateError is why a batch may not be sent now: another batch bound to the
// same session holds it. It is read from the Book (the one sidecar every
// window shares) at the moment of the claim, so a gate set by one window
// holds every other (Book.SetDelivery, Book.SendGate). It matches ErrGated.
type GateError struct {
	Blocker BatchID
	State   DeliveryState
	// Untaken: the blocker was handed over and no human has said it was
	// taken (Batch.Taken).
	Untaken bool
}

func (e *GateError) Error() string {
	if e.Untaken {
		return fmt.Sprintf("comments: %s was handed over to the same session and not yet said taken", e.Blocker)
	}
	return fmt.Sprintf("comments: %s for the same session is %s", e.Blocker, e.State)
}

// Is makes errors.Is(err, ErrGated) true.
func (e *GateError) Is(target error) bool { return target == ErrGated }

// ErrNotWritten: the journal could not write a change (a full disk, a lost
// mount); the Book did not apply it and holds what it held before. Unlike
// the other errors of a change, it says nothing of the change itself: the
// same change may be made again once the journal writes.
var ErrNotWritten = errors.New("comments: the sidecar could not be written")

// notWritten is a journal's failure to write: it matches ErrNotWritten and
// unwraps to the journal's own error.
type notWritten struct{ err error }

func (e *notWritten) Error() string        { return "comments: sidecar: " + e.err.Error() }
func (e *notWritten) Unwrap() error        { return e.err }
func (e *notWritten) Is(target error) bool { return target == ErrNotWritten }
