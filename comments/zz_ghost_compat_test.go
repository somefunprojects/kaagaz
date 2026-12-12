package comments

import (
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/history"
)

// The undo calls of the ghost tests, in one place .
func hUndo(h *history.History) func(buffer.ActorID) (buffer.Result, error) {
	return func(a buffer.ActorID) (buffer.Result, error) { return h.Undo(a) }
}
func hRedo(h *history.History) func(buffer.ActorID) (buffer.Result, error) {
	return func(a buffer.ActorID) (buffer.Result, error) { return h.Redo(a) }
}
