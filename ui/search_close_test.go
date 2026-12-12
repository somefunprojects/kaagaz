package ui

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// TestSearchEndsOnClose: Close ends a search in flight (its I/O is the
// window's), as it ends every other request: one waiting on a file system
// that never answers does not outlive the window.
func TestSearchEndsOnClose(t *testing.T) {
	w, s, f := newSearch(t)
	g := make(chan struct{})
	f.gate["beta"] = g
	t.Cleanup(func() { close(g) })
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.frame()
	if !w.Busy() {
		t.Fatal("the search is not in flight")
	}
	w.endRequests() // Close's: every request's I/O ends
	deadline := time.Now().Add(2 * time.Second)
	for w.Busy() {
		if time.Now().After(deadline) {
			t.Fatalf("the search went on after Close: %q", w.Message())
		}
		s.frame()
		time.Sleep(2 * time.Millisecond)
	}
}
