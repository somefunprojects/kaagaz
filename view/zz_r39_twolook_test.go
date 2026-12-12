package view

// R39: once the person is asked about the file (deleted, not text), cmd-S
// is the answer. A cmd-S pressed while the flight that raised the question
// (or a later one that re-raises it) is still finishing is never dropped:
// it saves, or the state says plainly it did not and the next cmd-S saves.

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// heldStore is the real store whose Read can be held once, at the moment a
// condition holds, so that a cmd-S lands exactly there.
type heldStore struct {
	filestore.Local
	when    atomic.Pointer[func() bool]
	reached chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *heldStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if f := g.when.Load(); f != nil && (*f)() {
		g.once.Do(func() {
			close(g.reached)
			<-g.release
		})
	}
	return g.Local.Read(ctx, name)
}

func heldOpen(t *testing.T, path string) (*Document, *heldStore) {
	t.Helper()
	g := &heldStore{Local: filestore.Local{Poll: 10 * time.Millisecond}, reached: make(chan struct{}), release: make(chan struct{})}
	d, err := OpenDocument(context.Background(), g, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, g
}

func heldWait(t *testing.T, g *heldStore) {
	t.Helper()
	select {
	case <-g.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("the gate was never reached")
	}
}

// The question is published by a merge that is still in flight (its look
// at the file follows). cmd-S then is the answer: it writes the buffer.
func TestZZR39SaveWhileQuestionsFlightEnds(t *testing.T) {
	old := settleCut
	settleCut = 100 * time.Millisecond
	defer func() { settleCut = old }()
	for _, c := range []struct {
		name string
		do   func(p string)
	}{
		{"zeros", func(p string) { writeAside(t, p, "one\ntw"+strings.Repeat("\x00", 4096)) }},
		{"binary", func(p string) { writeAside(t, p, "\x7fELF\x00\x01\x02\xff\xfe\x00rest\n") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "f.txt")
			writeAside(t, p, "one\ntwo\n")
			d, g := heldOpen(t, p)
			r39Type(t, d, "two", "mine ")
			cond := func() bool { return d.DiskConflict() && d.Busy() }
			g.when.Store(&cond)
			c.do(p)
			heldWait(t, g)
			d.Save(false) // the person sees the question and answers it
			close(g.release)
			d.WaitSave()
			if got := readFile(t, p); got != "one\nmine two\n" {
				t.Errorf("cmd-S after the question wrote %q", got)
			}
			if st, why := d.Status(); st != SaveSaved {
				t.Errorf("state %d %q", st, why)
			}
		})
	}
}

// The person was asked about one content; another non-text content lands
// and is being looked at when cmd-S is pressed. The save may be refused
// with a new question, but never silently: the state says it was not
// saved, and the next cmd-S saves.
func TestZZR39SaveWhileQuestionIsReraised(t *testing.T) {
	oldCut, oldRead := settleCut, settleRead
	settleCut, settleRead = 0, 20*time.Millisecond
	defer func() { settleCut, settleRead = oldCut, oldRead }()
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\n")
	d, g := heldOpen(t, p)
	r39Type(t, d, "two", "mine ")
	writeAside(t, p, "one\ntw"+strings.Repeat("\x00", 4096))
	r39Until(t, d, "asked", func() bool { return d.DiskConflict() && !d.Busy() })
	cond := func() bool { return !d.DiskConflict() && d.Busy() } // the merge of the second content
	g.when.Store(&cond)
	writeAside(t, p, "\x7fELF\x00\x01\x02\xff\xfe\x00rest\n")
	heldWait(t, g)
	d.Save(false)
	close(g.release)
	d.WaitSave()
	if got := readFile(t, p); got != "one\nmine two\n" {
		st, why := d.Status()
		if !d.DiskConflict() || !strings.Contains(why, "not saved") {
			t.Fatalf("cmd-S was dropped without a word: disk %q, state %d %q", got[:min(len(got), 20)], st, why)
		}
		d.Save(false)
		d.WaitSave()
		if got := readFile(t, p); got != "one\nmine two\n" {
			t.Fatalf("the next cmd-S wrote %q", got[:min(len(got), 20)])
		}
	}
	if st, why := d.Status(); st != SaveSaved {
		t.Errorf("state %d %q", st, why)
	}
}
