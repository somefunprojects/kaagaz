// Package wire is the editor's control channel: how a host (a harness, a
// terminal's `dt open`, a test) asks the editor to show things, resolves
// references, and receives what the editor hands back (comment batches for a
// terminal agent, what is in view).
//
// The editor is a library that takes a transport. Everything here runs over
// an io.ReadWriteCloser the host supplies: a substream of the host's own
// connection, a Unix socket (wire/sock), or an in-process pipe (wire/inproc).
// Nothing in this package opens a connection, picks an address, or assumes a
// keyboard, a pointer, a window or a local file system.
//
// The same operations are one Go interface, Editor. In-process, a host calls
// the editor's implementation directly (Go calls with callbacks); across a
// stream it calls a *Client, and the editor's side runs Serve over its
// implementation. A host that relays (a remote server half forwarding a
// terminal's request to the client half) is a Client on one side and Serve
// on the other.
//
// Operations map onto note 11 §4.3: Show, Resolve, Subscribe. Two more: Ack
// and Taken, the host's answers when the editor hands it a batch to type into
// a terminal (R26, the text-sink route), and Comment, which adds a draft
// comment (`dt comment`). Every string that crosses the channel is untrusted:
// the receiver confines paths, caps sizes and passes text through
// internal/display before showing it. See DECISIONS.md.
package wire

import (
	"context"
	"errors"
	"fmt"
)

// Version is the protocol version this build speaks. A peer that speaks
// another is refused at the handshake with an error naming both.
const Version = 1

// MaxFrame is the default bound on one frame (kind, id and body).
const MaxFrame = 1 << 20

// LineRange is a 1-based, inclusive range of lines.
type LineRange struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// Ref is a claim by someone about a place (note 11 §4.2, the subset built
// now). It is never trusted: the editor resolves it and says what it found.
type Ref struct {
	// Path is workspace-relative or absolute; "" when only a symbol is known.
	Path string `json:"path,omitempty"`
	// Lines is nil for the whole file.
	Lines  *LineRange `json:"lines,omitempty"`
	Symbol string     `json:"symbol,omitempty"`
	// Label is up to 80 characters of the citing text.
	Label string `json:"label,omitempty"`
}

// Origin says who asked: the host's session (KGZ_SESSION in a terminal the
// host made) and the program. It is a claim, used to address answers, never
// to grant anything.
type Origin struct {
	Session string `json:"session,omitempty"`
	Program string `json:"program,omitempty"`
}

// ShowKind is what a view shows.
type ShowKind string

const (
	ShowFile   ShowKind = "file"   // a file at a line range
	ShowRefs   ShowKind = "refs"   // references, in the order given (or found in Text)
	ShowReview ShowKind = "review" // the review of the session's change
	// ShowTour ("tour") is in tour.go.
)

// ShowRequest opens or focuses a view. The same ID focuses the view opened
// with it before; "" means "a new view each time".
type ShowRequest struct {
	ID   string   `json:"id,omitempty"`
	Kind ShowKind `json:"kind"`
	Ref  Ref      `json:"ref,omitempty"`  // ShowFile
	Refs []Ref    `json:"refs,omitempty"` // ShowRefs
	Text string   `json:"text,omitempty"` // ShowRefs: text to find references in (strict)
	// Hits: ShowRefs only: Refs are a lookup's hits (HitRefs), shown
	// grouped under headings (ui/results.go); else in the order given.
	Hits bool `json:"hits,omitempty"`
	// Cols: Hits only, optional: per ref of Refs, the 1-based byte columns
	// its line's hits start at (HitCols), so that a hit in a comment or a
	// string is shown as one. A ref without them stays with its file.
	Cols [][]int `json:"cols,omitempty"`
	// Width: with Cols: the bytes each hit spans (a literal search's
	// pattern); 0: the name at its column (refs, def, a regexp's).
	Width int    `json:"width,omitempty"`
	Title string `json:"title,omitempty"` // ShowTour: the tour's title, required
	// Tour: ShowTour only: the tour's parts in the order written (tour.go).
	Tour []TourPart `json:"tour,omitempty"`
	From Origin     `json:"from,omitempty"`
	// AsText: ShowReview only: show nothing; the review document comes
	// back as text (ViewInfo.Text), the form that is never cut: in pages
	// that each fit one frame (PageText), page 1 unless Page says.
	AsText bool `json:"as_text,omitempty"`
	// Page: AsText only: the page wanted, from 1 (0 is 1).
	Page int `json:"page,omitempty"`
	// Version: AsText only: the version (ViewInfo.Version) the caller read
	// its earlier pages of; a text that changed since is refused.
	Version string `json:"version,omitempty"`
	// FrameMax: AsText only: set by a relay (the remote server's dt
	// socket) to the frame bound of the caller it answers for; the pages
	// fit the smaller of it and the editor's own link (ShowFrameMax).
	FrameMax int `json:"frame_max,omitempty"`
	// All: ShowReviewOrder only: the answer lists every place no stop
	// covers, not only the first 20.
	All bool `json:"all,omitempty"`
}

// ViewInfo is what a view shows after Show.
type ViewInfo struct {
	ID    string     `json:"id"`
	Kind  ShowKind   `json:"kind"`
	Path  string     `json:"path,omitempty"` // workspace-relative, slash-separated
	Lines *LineRange `json:"lines,omitempty"`
	// Refs: for ShowRefs, every reference and what became of it.
	Refs []Resolved `json:"refs,omitempty"`
	// Note is one line for a person (untrusted on the receiving side).
	Note string `json:"note,omitempty"`
	// Text: the review as text, for ShowRequest.AsText (untrusted on the
	// receiving side): page Page of Pages of the text whose version is
	// Version (PageText); pages 1..Pages of one version, put together, are
	// the whole text byte for byte.
	Text    string `json:"text,omitempty"`
	Page    int    `json:"page,omitempty"`
	Pages   int    `json:"pages,omitempty"`
	Version string `json:"version,omitempty"`
	// Background: the file is open in its tab but was not shown, because
	// something asked later was on screen when it landed, or the person
	// used the screen since it was asked (DECISIONS.md, "a late Show does
	// not take the pane"). The request succeeded; the strip tells the
	// person how to show it. A late file already in front is not in the
	// background: false, Lines nil (not moved), and Note "not moved to
	// line N: screen in use" when lines were asked.
	Background bool `json:"background,omitempty"`
}

// ResolveRequest checks references: no view, no side effect.
type ResolveRequest struct {
	Refs []Ref  `json:"refs,omitempty"`
	Text string `json:"text,omitempty"` // references are found in it first (strict)
	From Origin `json:"from,omitempty"`
}

// State is what resolving a reference found.
type State string

const (
	Found       State = "found"
	Missing     State = "missing"      // no such file
	Outside     State = "outside"      // not inside the workspace (after symlinks)
	OutOfRange  State = "out-of-range" // the file is shorter than the lines named
	Unsupported State = "unsupported"  // a kind of reference not resolved yet (symbols)
	Refused     State = "refused"      // not a regular file, too large, ...
)

// Resolved is one reference and what was found.
type Resolved struct {
	Ref   Ref        `json:"ref"`
	State State      `json:"state"`
	Path  string     `json:"path,omitempty"` // workspace-relative when found
	Lines *LineRange `json:"lines,omitempty"`
	// Total is the file's line count when it was read.
	Total  int    `json:"total,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Resolution answers a ResolveRequest, in the order asked (refs given, then
// those found in the text).
type Resolution struct {
	Items []Resolved `json:"items"`
}

// CommentRequest adds a draft comment on a range. It is not sent: the
// person sends drafts from the editor.
type CommentRequest struct {
	// ID makes a retry safe: a second request with the same ID (after a
	// lost answer) adds nothing and answers what the first added. "" means
	// "a new comment each time".
	ID   string `json:"id,omitempty"`
	Ref  Ref    `json:"ref"`
	Body string `json:"body"`
	From Origin `json:"from,omitempty"`
}

// CommentInfo answers a CommentRequest.
type CommentInfo struct {
	ID     string `json:"id"`
	Drafts int    `json:"drafts"` // draft comments now waiting to be sent
}

// FilesRequest asks the editor to save every file not on disk
// ("save-all") or to drop their text ("discard-all"): dt save-all and dt
// discard-all (R95). Neither closes the editor: the host decides that.
type FilesRequest struct {
	Do   string `json:"do"` // "save-all" or "discard-all"
	From Origin `json:"from,omitempty"`
}

// FileResult is one file's outcome: "saved", "refused", "unknown", "timed
// out", "discarded" or "already clean" (the file already held the text, by
// no save of the person's: nothing written, nothing claimed), and why.
type FileResult struct {
	Path    string `json:"path"`
	Outcome string `json:"outcome"`
	Why     string `json:"why,omitempty"`
}

// Terminal is a terminal session a subscriber can type batches into: the
// host owns it (it set KGZ_SESSION there).
type Terminal struct {
	Session string `json:"session"`
	Title   string `json:"title,omitempty"`
	// Root is the directory the agent in it resolves paths against.
	Root string `json:"root,omitempty"`
}

// SubscribeRequest starts a stream of events. A subscriber that names
// Terminals offers to type batches into them (the text-sink route): it gets
// EvBatch events for those sessions and answers each with Ack.
type SubscribeRequest struct {
	Terminals []Terminal `json:"terminals,omitempty"`
	From      Origin     `json:"from,omitempty"`
}

// EventKind names an event.
type EventKind string

const (
	// EvFocus: what the person is looking at now (a state; replayed first).
	EvFocus EventKind = "focus"
	// EvViewClosed: the view with that ID is gone.
	EvViewClosed EventKind = "view-closed"
	// EvBatch: type this batch into the terminal of Batch.Session, then Ack.
	EvBatch EventKind = "batch"
	// EvEnd: the subscription ended (Reason says why); nothing follows.
	EvEnd EventKind = "end"
)

// Event is one event of a subscription.
type Event struct {
	Kind   EventKind `json:"kind"`
	View   *ViewInfo `json:"view,omitempty"`
	ViewID string    `json:"view_id,omitempty"`
	Batch  *Batch    `json:"batch,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

// Batch is a rendered comment batch to type into a terminal session.
type Batch struct {
	Key     string `json:"key"`
	Session string `json:"session"`
	Text    string `json:"text"`
}

// Outcome is what a host did with a batch.
type Outcome string

const (
	// Typed: all of the text was typed. Ack.Submitted says whether the
	// host also pressed enter.
	Typed Outcome = "typed"
	// NotTyped: nothing was typed (no such terminal, it is closed, ...).
	NotTyped Outcome = "not-typed"
	// Partly: typing failed part way, or at a point the host cannot tell.
	Partly Outcome = "partly"
)

// Ack is a host's answer to an EvBatch.
type Ack struct {
	Key       string  `json:"key"`
	Outcome   Outcome `json:"outcome"`
	Submitted bool    `json:"submitted,omitempty"`
	Detail    string  `json:"detail,omitempty"`
}

// TakenRequest is a host saying the batch it was handed for a session was
// taken (submitted by the person), so the next may be typed.
type TakenRequest struct {
	Session string `json:"session"`
	// Key is the Batch.Key of the batch taken. It makes a retry safe: a
	// Taken for a batch that is no longer the session's last releases
	// nothing. "" (older hosts) releases whatever batch the session holds,
	// which a retry cannot do safely.
	Key string `json:"key,omitempty"`
}

// Editor is the interface a host sees, the same in-process and across a
// stream. Implementations are safe for concurrent use.
type Editor interface {
	// Show opens or focuses a view. Idempotent on ShowRequest.ID.
	Show(ctx context.Context, r ShowRequest) (ViewInfo, error)
	// Resolve checks references and says what it found. No view, no side
	// effect.
	Resolve(ctx context.Context, r ResolveRequest) (Resolution, error)
	// Comment adds a draft comment.
	Comment(ctx context.Context, r CommentRequest) (CommentInfo, error)
	// Files saves or discards every file not on disk, one result per file.
	Files(ctx context.Context, r FilesRequest) ([]FileResult, error)
	// Subscribe calls fn for each event, one at a time, in order, starting
	// with the current state. fn must return quickly; it may call the
	// Editor (Ack from inside fn is fine). cancel ends the calls. Every
	// other end of a subscription (overflow, an event too large to carry,
	// the stream or the editor going away) is told: the last call is an
	// EvEnd saying why (DECISIONS 6).
	Subscribe(ctx context.Context, r SubscribeRequest, fn func(Event)) (cancel func(), err error)
	// Ack answers an EvBatch.
	Ack(ctx context.Context, a Ack) error
	// Taken releases the session for the next batch.
	Taken(ctx context.Context, r TakenRequest) error
}

// Code classifies an error that crossed the channel.
type Code string

const (
	CodeBadRequest  Code = "bad-request"
	CodeNotFound    Code = "not-found"
	CodeOutside     Code = "outside"
	CodeUnsupported Code = "unsupported"
	CodeBusy        Code = "busy"   // transient: too many requests at once, a stream not draining; retry later
	CodeClosed      Code = "closed" // the editor (or the link) is shutting down
	CodeVersion     Code = "version"
	CodeWorkspace   Code = "wrong-workspace" // the stream reaches another workspace than the host expects
	CodeProtocol    Code = "protocol"
	CodeInternal    Code = "internal"
	// CodeCancelled is final, not to be retried: the person cancelled a
	// request to show a file (esc on its note) before it was shown.
	CodeCancelled Code = "cancelled"
)

// Error is an error with a code; it survives the channel as it is.
type Error struct {
	Code Code   `json:"code"`
	Msg  string `json:"msg"`
}

func (e *Error) Error() string {
	if e.Msg == "" {
		return string(e.Code)
	}
	return e.Msg
}

// Is makes errors.Is(err, ErrNotFound) and the like match on the code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Msg == "" && t.Code == e.Code
}

// Sentinels, for errors.Is.
var (
	ErrBadRequest  = &Error{Code: CodeBadRequest}
	ErrNotFound    = &Error{Code: CodeNotFound}
	ErrOutside     = &Error{Code: CodeOutside}
	ErrUnsupported = &Error{Code: CodeUnsupported}
	ErrBusy        = &Error{Code: CodeBusy}
	ErrCancelled   = &Error{Code: CodeCancelled}
	ErrClosed      = &Error{Code: CodeClosed}
	ErrVersion     = &Error{Code: CodeVersion}
	ErrWorkspace   = &Error{Code: CodeWorkspace}
	ErrProtocol    = &Error{Code: CodeProtocol}
)

// Errorf returns an *Error with the code.
func Errorf(c Code, format string, args ...any) error {
	return &Error{Code: c, Msg: fmt.Sprintf(format, args...)}
}

// asError turns any error into the form that crosses the channel. A context
// error keeps its meaning as CodeClosed (the request was abandoned).
func asError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: CodeClosed, Msg: err.Error()}
	}
	return &Error{Code: CodeInternal, Msg: err.Error()}
}
