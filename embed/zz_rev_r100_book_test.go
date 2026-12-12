package embed

// Review of R100 (2026-11-26): the host's Book is host code too: the
// Journal the host made it with (comments.OpenBook) is called by the
// editor on every comment. A panic in it never ends the host's process,
// and the host is told (EvStopped or the call's error), not only the
// terminal.

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// zzR100Journal is a host's Journal whose Append panics once armed.
type zzR100Journal struct {
	comments.MemJournal
	armed atomic.Bool
}

func (j *zzR100Journal) Append(rec []byte) error {
	if j.armed.Load() {
		panic("host Journal.Append bug")
	}
	return j.MemJournal.Append(rec)
}

// A comment typed in the editor is written to the host's Book, whose
// Journal panics. The process goes on (child process), and the host hears
// of it: Err or an event carrying the *PanicError.
func TestZZRevR100HostJournalPanicOnCommentIsReported(t *testing.T) {
	zzR100Child(t, func(t *testing.T) {
		logs := zzR100CaptureLog(t)
		j := &zzR100Journal{}
		book, err := comments.OpenBook(j, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		r := newRig(t, Options{Root: localRoot(t), Book: book})
		r.open("a.go", Lines{From: 1, To: 1})
		j.armed.Store(true)
		if err := r.ed.Reveal("a.go", Lines{From: 3, To: 3}); err != nil {
			t.Fatal(err)
		}
		r.state("the selection", func(s State) bool { return s.Selection == Lines{From: 3, To: 3} })
		r.settle()
		r.sf.spec("ctrl-alt-C")
		r.typeOK("the host's journal")
		r.sf.key(port.KeyEnter, 0)
		time.Sleep(300 * time.Millisecond)
		told := r.ed.Err() != nil
		for _, ev := range r.h.seen(EvStopped) {
			var pe *PanicError
			told = told || errors.As(ev.Err, &pe)
		}
		if !told {
			t.Errorf("the host's Journal panicked (logged %d times) and the host was told nothing: Err nil, no EvStopped", logs.count("host Journal.Append bug"))
		}
		j.armed.Store(false)
	})
}
