package agentport

import (
	"context"
	"errors"

	"github.com/somefunprojects/kaagaz/comments"
)

// SessionID names an agent session. It is opaque to the editor.
type SessionID string

// State is what a session is doing.
type State string

const (
	StateUnknown        State = ""                // not reported
	StateIdle           State = "idle"            // will start a turn if sent a prompt
	StateRunning        State = "running"         // a turn is in progress
	StateRequiresAction State = "requires-action" // waiting on a permission or a question
	StateDisconnected   State = "disconnected"    // cannot be reached now
	// StateHandedOver: the session's last prompt went to something that
	// cannot report arrival (a text sink). The next one waits until a human
	// says that one was taken, so a hand-over never overwrites or overtakes
	// the one before it.
	StateHandedOver State = "handed-over"
)

// Caps says what a session can do.
type Caps struct {
	// Queue: a prompt sent while the session is running is held by the
	// agent side, in order, and not dropped. Without it the Outbox holds.
	Queue bool
}

// SessionInfo describes a session.
type SessionInfo struct {
	ID      SessionID
	Title   string
	Agent   string // "claude-code", "codex", ...
	Machine string // empty means this machine
	// Root is the directory the agent resolves workspace paths against.
	Root  string
	Caps  Caps
	State State
	// Active marks the session the user is working with, as far as the
	// Port's owner knows. The editor never picks one itself: see Active.
	Active bool
}

// FileRef points at a file a prompt talks about.
type FileRef struct {
	Path string // workspace path, slash-separated
	Line int    // 1-based; 0 if not known
}

// Prompt is one batch as it goes to an agent.
type Prompt struct {
	// Key identifies the prompt (the batch id). A Port echoes it in the
	// events it can attribute, and may use it to refuse duplicates.
	Key  string
	Text string // the rich form (DECISIONS 10, 13): what the ACP and harness routes carry
	// Compact is the compact form of the same batch (DECISIONS 16): what the
	// text route types into a terminal by default. Empty for a Prompt not
	// made by Render; the text route then hands over Text.
	Compact  string
	Files    []FileRef
	Comments []comments.ID
	// Items are what Text and Compact were rendered from.
	Items []comments.Item
}

// Acceptance is a Port's word that the agent side has a prompt.
type Acceptance struct {
	// Queued: it waits behind running work instead of starting a turn.
	Queued bool
	// HandedOver: the prompt left the editor for something that cannot say
	// whether it reached the agent (a terminal it was typed into, the
	// clipboard). It is not a word that the agent has it: the batch ends
	// HandedOver, never Delivered, and nothing more is heard of it.
	HandedOver bool
	// Detail says what it was handed to, for display.
	Detail string
}

// Port is a connection to agent sessions. Implementations are safe for
// concurrent use.
type Port interface {
	// Sessions lists the sessions that can be addressed now.
	Sessions(ctx context.Context) ([]SessionInfo, error)

	// Send hands one prompt to a session and returns once the agent side
	// has it; it does not wait for the turn. The error tells the caller
	// what is known:
	//
	//   - ErrBusy, ErrDisconnected, ErrNoSession: the agent definitely does
	//     not have the prompt.
	//   - ErrRejected: the agent refused it for good.
	//   - anything else (ErrUncertain, a context error, ...): the agent may
	//     or may not have it.
	//
	// Send must not interrupt running work: a session that cannot take the
	// prompt without interrupting returns ErrBusy. It must return soon
	// after ctx is done (the Outbox bounds every Send by a timeout, and
	// Close waits for it).
	Send(ctx context.Context, id SessionID, p Prompt) (Acceptance, error)

	// Subscribe calls fn for every event of the session, one at a time and
	// in order, starting with an EvSession that carries its current
	// SessionInfo. Every later change of the session's state or
	// capabilities is reported with another EvSession: a session that
	// becomes idle without saying so keeps its held batches waiting. fn
	// must return quickly and must not call the Port. cancel stops the
	// calls. Subscribe has no context: the Outbox does not wait for it
	// (a Subscribe that does not return holds up nothing but its own
	// session, which then reads as silent).
	Subscribe(id SessionID, fn func(Event)) (cancel func(), err error)
}

// Answerer is implemented by Ports that surface agents' questions
// (EvQuestion) and can carry the human's answer back.
type Answerer interface {
	// Answer chooses option for the question; an empty option declines to
	// choose (the agent is told the request was cancelled, not the turn).
	Answer(ctx context.Context, id SessionID, question, option string) error
}

// EventKind discriminates Event.
type EventKind string

const (
	EvSession EventKind = "session" // Session is the whole current SessionInfo
	EvMessage EventKind = "message" // Text is a piece of the agent's message
	EvReply   EventKind = "reply"   // Reply is a structured answer to one comment
	// EvTurnStart: the agent began the turn of prompt Key, which it had
	// queued. It means nothing without a key.
	EvTurnStart EventKind = "turn-start"
	EvTurnEnd   EventKind = "turn-end" // Stop says how the turn of prompt Key ended
	EvQuestion  EventKind = "question" // Question waits for Answerer.Answer
	EvActivity  EventKind = "activity" // Activity is where the agent is working
	// EvTaken: a human said the hand-over of prompt Key was taken (pasted,
	// seen in the terminal) or its half-typed text cleared, so the session
	// may get the next. Without a key it is said of the hand-overs made
	// before the Port started (it no longer knows their keys): after a
	// restart the Outbox keeps the session waiting on the sidecar's record
	// (comments.Batch.Taken) until this event.
	EvTaken EventKind = "taken"
)

// StopReason says how a turn ended.
type StopReason string

const (
	StopEndTurn   StopReason = "end-turn"  // normally
	StopCancelled StopReason = "cancelled" // someone stopped it
	StopRefusal   StopReason = "refusal"   // the agent would not
	StopLimit     StopReason = "limit"     // token or request limit
	StopError     StopReason = "error"     // the agent reported an error
	StopLost      StopReason = "lost"      // the connection went away; how far the turn got is unknown
)

// Reply is an agent's structured answer to one comment.
type Reply struct {
	Comment comments.ID
	Outcome comments.Outcome
	Note    string
}

// Question is an agent asking the human something.
type Question struct {
	ID      string
	Title   string
	Options []Option
	// ToolCallID is the agent's id of the tool call the question is about
	// (ACP toolCallId), as it came: data to match against Activity.ToolCallID,
	// not text to show. Empty if the agent gave none.
	ToolCallID string
	// Files are the places the tool call names (ACP toolCall.locations), in
	// the agent's order. Empty when it names none. Untrusted: see Location.
	Files []Location
}

// Location is a file an agent names for a tool call. Path is passed as the
// agent sent it: untrusted, it may be absolute or relative, and may lie
// outside the workspace or not exist. It is data, not display; whoever shows
// it escapes it (internal/display) and whoever opens it checks it.
type Location struct {
	Path string
	Line int // as the agent gave it (ACP line); 0 if not given
}

// Option is one possible answer.
type Option struct {
	ID, Name, Kind string
}

// Activity is a place the agent is reading or changing.
type Activity struct {
	Title, Kind, Status string
	Path                string
	Line                int
	// ToolCallID is the agent's id of the tool call (ACP toolCallId), as it
	// came: data, so that updates to one call and a Question about it can be
	// matched. Empty if the agent gave none.
	ToolCallID string
}

// Event is something a session reports. Key is the Prompt.Key the event
// belongs to, or empty if the Port cannot tell.
//
// A Port that queues prompts (Acceptance.Queued) must key the events of a
// queued prompt: an event without a key is only ever taken to belong to a
// turn that a Send started directly.
type Event struct {
	Kind     EventKind
	Key      string
	Session  SessionInfo
	Text     string
	Reply    Reply
	Stop     StopReason
	Detail   string
	Question *Question
	Activity *Activity
}

// Errors of a Port and of this package.
var (
	ErrNoSession     = errors.New("agentport: no such session")
	ErrAmbiguous     = errors.New("agentport: more than one active session")
	ErrBusy          = errors.New("agentport: session is busy and cannot queue")
	ErrDisconnected  = errors.New("agentport: session is disconnected")
	ErrRejected      = errors.New("agentport: prompt rejected")
	ErrUncertain     = errors.New("agentport: connection failed while sending; delivery unknown")
	ErrAlreadyQueued = errors.New("agentport: batch was already handed to the outbox")
	ErrTooLate       = errors.New("agentport: batch is not waiting any more")
	ErrClosed        = errors.New("agentport: outbox is closed")
)

// Active returns the one session the Port marks active. It returns
// ErrNoSession if there is none and ErrAmbiguous if there are several: which
// session the user means is never guessed.
func Active(ctx context.Context, p Port) (SessionInfo, error) {
	list, err := p.Sessions(ctx)
	if err != nil {
		return SessionInfo{}, err
	}
	var found []SessionInfo
	for _, s := range list {
		if s.Active {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return SessionInfo{}, ErrNoSession
	case 1:
		return found[0], nil
	}
	return SessionInfo{}, ErrAmbiguous
}
