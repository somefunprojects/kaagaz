package history_test

import (
	"iter"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/marker"
)

// deade3Query is the position query under test (on editor 6370abcc it was
// s.Markers().Query).
func deade3Query(s *buffer.Snapshot, l marker.Layer, a, b int) iter.Seq[marker.Mark] {
	return s.QueryMarkers(l, a, b)
}

// deade3Undo is Undo or Redo (on editor 6370abcc they took
// buffer.AllOrNothing).
func deade3Undo(h *history.History, a buffer.ActorID, redo bool) {
	if redo {
		h.Redo(a)
	} else {
		h.Undo(a)
	}
}
