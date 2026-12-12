package view

import (
	"errors"
	"fmt"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// agentSim stands in for an agent session until agentport exists. Like a
// real agent it works from the text it last read: seen is the revision of
// its previous turn (or of opening the file), and every patch it sends is
// computed against that revision, however much the human typed since. The
// buffer rebases the patch to the head.
type agentSim struct {
	seen  buffer.Rev
	turns []buffer.TurnID // turns not undone yet, oldest first
	n     int
}

// AgentReplace submits one replacement as the agent, in one turn. The span
// [from, to) is given at the head, then carried back to the revision the
// agent last saw, so the transaction that reaches the buffer is a stale
// one. It returns what the buffer made of it.
func (e *Editor) AgentReplace(from, to int, text string) (buffer.Result, error) {
	e.sync()
	b := e.Doc.Buf
	var entries []buffer.Entry
	for en := range e.snap.Entries(e.agent.seen) {
		entries = append(entries, en)
	}
	for i := len(entries) - 1; i >= 0; i-- { // back through each entry's inverse, newest first
		from, _ = entries[i].Inverse.MapPos(from, rope.Left, change.Simple)
		to, _ = entries[i].Inverse.MapPos(to, rope.Left, change.Simple)
	}
	base, err := b.SnapshotAt(e.agent.seen)
	if err != nil {
		return buffer.Result{}, err
	}
	cs, err := change.New(base.Text().Len(), change.Replace{Start: from, End: max(from, to), Text: text})
	if err != nil {
		return buffer.Result{}, err
	}
	turn := b.BeginTurn(Agent)
	e.inOwn.Store(true) // this stand-in runs on the UI goroutine: its entry needs no wake
	res, err := b.Apply(buffer.Tx{Actor: Agent, Base: e.agent.seen, Changes: cs, Turn: turn})
	e.inOwn.Store(false)
	b.EndTurn(turn)
	if err == nil && len(res.Conflicts) == 0 && !res.Applied.IsEmpty() {
		e.agent.turns = append(e.agent.turns, turn)
		e.agent.seen = res.Rev
	}
	e.sync()
	return res, err
}

// agentEdit (F2) has the agent insert a short block above the reader: the
// viewport must not move (unless F3 turned anchoring off).
func (e *Editor) agentEdit() bool {
	e.agent.n++
	at := e.text.LineStart(max(0, e.anchorLine()-5))
	eol := e.eol()
	txt := fmt.Sprintf("// agent edit #%d: three lines inserted above you%s// (F4 undoes this turn, F3 toggles scroll anchoring)%s%s", e.agent.n, eol, eol, eol)
	res, err := e.AgentReplace(at, at, txt)
	switch {
	case err != nil:
		e.msg = "agent edit refused: " + err.Error()
	case len(res.Conflicts) > 0:
		e.msg = "Agent edit conflicted with your changes — skipped"
	default:
		return true
	}
	return false
}

// undoAgentTurn (F4) undoes the agent's latest turn that is still in the
// text, leaving everything the human typed since. A turn whose text is
// already gone is dropped on the way, and the same press goes on to the
// turn before.
func (e *Editor) undoAgentTurn() bool {
	for len(e.agent.turns) > 0 {
		t := e.agent.turns[len(e.agent.turns)-1]
		e.inOwn.Store(true)
		res, err := e.Doc.Hist.UndoTurn(t)
		e.inOwn.Store(false)
		e.sync()
		switch {
		case errors.Is(err, history.ErrNothing):
			e.agent.turns = e.agent.turns[:len(e.agent.turns)-1]
			continue
		case err != nil:
			e.msg = "undo agent turn failed: " + err.Error()
			return false
		case len(res.Conflicts) > 0:
			e.msg = fmt.Sprintf("Cannot undo agent edit: you modified the same text (%d conflict(s))", len(res.Conflicts))
			return false
		}
		e.agent.turns = e.agent.turns[:len(e.agent.turns)-1]
		e.agent.seen = res.Rev
		if res.Applied.IsEmpty() { // its text was already gone: go on to the turn before
			continue
		}
		return true
	}
	e.msg = "no agent turn to undo"
	return false
}
