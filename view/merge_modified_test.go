package view

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// PROMISE (be-flake): a document with no unsaved text that brings in a
// change on disk is never Modified on the way, not even between the merge's
// commit and its marking that text as the file's. ui makes a tab of every
// Modified file (R82), so one true answer in that window made a file a
// multibuffer only shows a tab, by timing (testrig mb-disk-*, mb-rebind-*).
// The buffer delivers the merge's event on the merging goroutine right
// after its commit: the subscriber asks in exactly that window.
func TestMergeOfCleanDocumentIsNeverModified(t *testing.T) {
	oldSettle := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = oldSettle })

	base, theirs := r3texts(40)
	rs := &r1mReadSignal{scriptStore: &scriptStore{data: []byte(base)}}
	d := r1mOpen(t, rs)
	var seen, modified atomic.Int32
	cancel := d.Buf.Subscribe(func(ev buffer.Event) {
		if ev.Entry.Actor != Agent {
			return
		}
		seen.Add(1)
		if d.Modified() {
			modified.Add(1)
		}
	})
	defer cancel()

	rs.set(theirs)
	r1mPoll(d)
	if seen.Load() == 0 || r1mText(d) != theirs {
		t.Fatalf("setup: the change was not brought in (%d events)", seen.Load())
	}
	if n := modified.Load(); n > 0 || d.Modified() {
		t.Fatalf("Modified was true %d times while a clean document took the file's change in", n)
	}
}

// The other side: a keystroke in that same window is unsaved text, at once.
func TestKeystrokeInMergeWindowIsModified(t *testing.T) {
	oldSettle := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = oldSettle })

	base, theirs := r3texts(40)
	rs := &r1mReadSignal{scriptStore: &scriptStore{data: []byte(base)}}
	d := r1mOpen(t, rs)
	var typed, missed atomic.Int32
	cancel := d.Buf.Subscribe(func(ev buffer.Event) {
		if ev.Entry.Actor != Agent || typed.Add(1) != 1 {
			return
		}
		at := strings.Index(ev.After.Text().String(), "line 3 of")
		if !r3type(d, at, "X") || !d.Modified() {
			missed.Add(1)
		}
	})
	defer cancel()

	rs.set(theirs)
	r1mPoll(d)
	if typed.Load() == 0 {
		t.Fatal("setup: the change was not brought in")
	}
	if missed.Load() > 0 {
		t.Fatal("a keystroke right after the merge's commit was not Modified")
	}
	if !d.Modified() || !strings.Contains(r1mText(d), "Xline 3 of") {
		t.Fatalf("after the merge: Modified %v, text kept %v", d.Modified(), strings.Contains(r1mText(d), "Xline 3 of"))
	}
}

// Reload (cmd-alt-R) has the same window: from its commit of the file's
// text until it records that text as the file's, the buffer holds no
// unsaved text.
func TestReloadWindowIsNotModified(t *testing.T) {
	base, theirs := r3texts(40)
	rs := &r1mReadSignal{scriptStore: &scriptStore{data: []byte(base)}}
	d := r1mOpen(t, rs)
	if !r3type(d, 0, "X") || !d.Modified() {
		t.Fatal("setup: the keystroke is not unsaved text")
	}
	var seen, modified atomic.Int32
	cancel := d.Buf.Subscribe(func(ev buffer.Event) {
		if ev.After.Text().String() != theirs {
			return
		}
		seen.Add(1)
		if d.Modified() {
			modified.Add(1)
		}
	})
	defer cancel()
	rs.set(theirs)
	if !d.Reload() {
		t.Fatal("setup: no reload")
	}
	d.WaitSave()
	if seen.Load() == 0 || r1mText(d) != theirs {
		t.Fatalf("setup: the reload did not load the file (%d events)", seen.Load())
	}
	if n := modified.Load(); n > 0 || d.Modified() {
		t.Fatalf("Modified was true %d times while the reload put the file's text in", n)
	}
}
