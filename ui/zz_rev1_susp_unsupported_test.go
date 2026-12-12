package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// nb-susp-fix reads any CodeUnsupported error as the one-hit refusal. A
// search engine that answers "unsupported" (an older lookup service, an
// op it does not answer) found no place: the person must not read "1
// place with …", and the box stays open saying the search failed, as any
// other failure does.
func TestZZRev1SuspUnsupportedSearchIsNotAPlace(t *testing.T) {
	w, s, f := newSearch(t)
	f.err = wire.Errorf(wire.CodeUnsupported, "this editor does not answer search")
	s.search()
	s.typ("delta")
	s.press(port.KeyEnter, 0)
	s.settle()
	msg := w.Message()
	if strings.Contains(msg, "1 place") {
		t.Errorf("an engine that did not search is said to have found one place: %q", msg)
	}
	if w.inp == nil || !strings.HasPrefix(boxSays(w), "search failed") {
		t.Errorf("the failure is not said in the box (box open %v, says %q, strip %q)", w.inp != nil, boxSaysSafe(w), msg)
	}
}

func boxSaysSafe(w *Workspace) string {
	if w.inp == nil {
		return ""
	}
	return boxSays(w)
}
