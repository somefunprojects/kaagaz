package history

import (
	"sync"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// A Session is the set of histories one person's undo order runs across
// (R51, R52(1)): every History of a process shares the default one unless
// given another (Options.Session, SetSession; tests running side by side
// use their own). Per actor, it keeps the Seq the actor last took, in any
// history of the session, and the Seq of the actor's newest edit group:
//   - a group takes no more entries once the actor took a newer Seq
//     elsewhere (joinable), so the shared Seq order stays the order the
//     actor made the edits: a keystroke after an edit in another file
//     starts a new group, as it would in one file after an edit between;
//   - a new edit drops the actor's redo groups with a lower Seq in every
//     history of the session (stacksOf), as one file's new edit clears its
//     redo: view DECISIONS.md, "a new edit clears redo session-wide".
type Session struct {
	mu    sync.Mutex
	last  map[buffer.ActorID]uint64
	floor map[buffer.ActorID]uint64
}

// NewSession returns an empty Session.
func NewSession() *Session {
	return &Session{last: map[buffer.ActorID]uint64{}, floor: map[buffer.ActorID]uint64{}}
}

var defaultSession = NewSession()

// take takes the next Seq for a group of actor.
func (s *Session) take(a buffer.ActorID) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := seqs.Add(1)
	s.last[a] = n
	return n
}

// lastOf is the Seq actor took last.
func (s *Session) lastOf(a buffer.ActorID) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last[a]
}

// edited records seq as actor's newest edit group.
func (s *Session) edited(a buffer.ActorID, seq uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.floor[a] = max(s.floor[a], seq)
}

// floorOf is the Seq of actor's newest edit group: its redo groups below
// it are dropped.
func (s *Session) floorOf(a buffer.ActorID) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.floor[a]
}

// SetSession moves h to session s (nil: the default). Call it before any
// entry is recorded.
func (h *History) SetSession(s *Session) {
	if s == nil {
		s = defaultSession
	}
	h.mu.Lock()
	h.sess = s
	h.mu.Unlock()
}
