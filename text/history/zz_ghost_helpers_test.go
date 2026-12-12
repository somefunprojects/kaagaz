package history

import (
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// moveTx is a move line as one change: edits takes a neighbour line out of
// before (the text at base) and puts the same bytes back on the block's
// other side; the Tx says so (Restores, Entry 0: this entry).
func moveTx(actor buffer.ActorID, base buffer.Rev, cs change.Set, edits []change.Replace, before string) buffer.Tx {
	tx := buffer.Tx{Actor: actor, Base: base, Changes: cs, Group: buffer.GroupNew, Moves: true}
	for _, d := range edits {
		if d.End == d.Start {
			continue
		}
		for _, i := range edits {
			if i.Start == i.End && i.Text == before[d.Start:d.End] {
				at, _ := cs.MapPos(i.Start, rope.Left, change.Simple)
				tx.Restores = append(tx.Restores, marker.Restore{From: d.Start, To: d.End, At: at})
			}
		}
	}
	return tx
}

// The undo calls of the model, in one place.
func gUndo(h *History, a buffer.ActorID)    { h.Undo(a) }
func gRedo(h *History, a buffer.ActorID)    { h.Redo(a) }
func gUndoTurn(h *History, t buffer.TurnID) { h.UndoTurn(t) }
