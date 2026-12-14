package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// TestZZOsl4LookPanicNoHostNotes verifies the non-host half of the 2026-12-13
// ruling: with Strict false and neither OnServiceDown nor OnPanic set, a panic
// in the one-shot look notes the panic (w.Panics() == 1 and strip note set),
// heads the answer NOT CHECKED, and leaves the workspace answering cleanly on
// the next ask.
func TestZZOsl4LookPanicNoHostNotes(t *testing.T) {
	root, _ := makeGitNoFileRepo(t)
	var calls atomic.Int32
	w, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
		c.Strict = false
		c.OnServiceDown = nil
		c.OnPanic = nil
		c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
			if calls.Add(1) == 1 {
				panic("injected oneshot look panic no host")
			}
			return "", nil
		}
	})

	v, err := oneshotAsk(t, ctl)
	if err != nil {
		t.Fatalf("first oneshotAsk: %v", err)
	}
	if first := oneshotFirst(v.Text); first != oneshotHead(w, true) {
		t.Fatalf("first line = %q, want %q", first, oneshotHead(w, true))
	}
	n, last := w.Panics()
	w.mu.Lock()
	note := w.panicNote
	w.mu.Unlock()
	if n != 1 || !note {
		t.Fatalf("after look panic with no host callbacks: Panics()=%d (last=%q), panicNote=%v; want 1 and true", n, last, note)
	}

	v2, err := oneshotAsk(t, ctl)
	if err != nil {
		t.Fatalf("second oneshotAsk: %v", err)
	}
	if first := oneshotFirst(v2.Text); strings.HasPrefix(first, "NOT CHECKED") || strings.HasPrefix(first, "WITHDRAWN") {
		t.Fatalf("second ask unexpectedly headed: %q", first)
	}
	if n2, _ := w.Panics(); n2 != 1 {
		t.Fatalf("Panics() after clean second ask = %d, want 1", n2)
	}
}
