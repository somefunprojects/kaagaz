package embed

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// rev-h5: reviewer tests for the comment box's limit and the drafts at
// close. Each names the promise it attacks.

// revh5Journal is a journal whose appends fail once told to.
type revh5Journal struct {
	comments.MemJournal
	fail bool
}

func (j *revh5Journal) Append(rec []byte) error {
	if j.fail {
		return errors.New("disk full")
	}
	return j.MemJournal.Append(rec)
}

// Promise 1 and 2: the rewritten scenario (box-too-long-to-clipboard) only
// counts drafts; the old one checked that what was typed after the refusal
// was kept. Typed before and after a refused paste, the draft is exactly
// what the person typed, in order.
func TestZZRevH5TypingAroundRefusedPasteIsTheDraft(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.openBox("a.go", 3)
	r.typeOK("start ")
	r.paste(strings.Repeat("p", comments.MaxText+10)) // refused whole
	r.typeOK("END")
	if got := r.boxText(); got != "start END" {
		t.Fatalf("box %q after a refused paste", got)
	}
	r.sf.key(port.KeyEnter, 0)
	r.state("the draft", func(s State) bool { return s.Drafts == 1 })
	if d := r.ed.book.Draft(); d[0].Body != "start END" {
		t.Fatalf("draft %q", d[0].Body)
	}
}

// Promise 1: an input method's composition that the limit refuses must not
// cost the person characters they typed earlier. The box is one composed
// character short of the limit, the caret between "A"s and "B"s; the
// composition grows from "か" to "かな" (refused: over the limit), then the
// person cancels it (esc in the input method: its marked text replaced by
// nothing). Every "B" the person typed is still there.
func TestZZRevH5IMECancelAfterRefusedGrowthKeepsText(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.openBox("a.go", 3)
	half := (comments.MaxText - 3) / 2
	as, bs := strings.Repeat("A", half), strings.Repeat("B", comments.MaxText-3-half)
	r.paste(as + bs)
	r.settle()
	before := r.boxText()
	if before != as+bs {
		t.Fatalf("setup: box %d bytes", len(before))
	}
	k := half // rune offset of the caret wanted: between the A's and the B's
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		ti.SetSelection(k, k)
	})
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		ti.ReplaceText(k, k, "か") // 3 bytes: exactly to the limit
		ti.SetMarkedRange(k, k+1)
	})
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		ti.ReplaceText(k, k+1, "かな") // +3 bytes: refused
		ti.SetMarkedRange(k, k+2)    // the platform believes "かな" is marked
	})
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		ti.ReplaceText(k, k+2, "") // cancelled: the marked text goes
		ti.SetMarkedRange(-1, -1)
	})
	r.settle()
	got := r.boxText()
	if !strings.HasPrefix(got, as) || !strings.HasSuffix(got, bs) {
		t.Fatalf("the person's own text was cut: box %d bytes (was %d), A's kept %v, B's kept %v; note %q",
			len(got), len(before), strings.HasPrefix(got, as), strings.HasSuffix(got, bs), r.ed.State().Note)
	}
}

// Promise 1: Close with typing in the box, a journal that cannot be
// written, and a delivery that does not answer (an agent not listening):
// Close gives up after CloseWait and Done closes. Err, read at Done as a
// host reads it, must say the box's words were not kept: they went only to
// the log.
func TestZZRevH5LateCloseSaysDraftNotKept(t *testing.T) {
	j := &revh5Journal{}
	b, err := comments.OpenBook(j, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	defer close(block)
	entered := make(chan struct{}, 1)
	r := newRig(t, Options{Root: localRoot(t), Book: b, CloseWait: 200 * time.Millisecond})
	r.h.answer = func(int, Batch) (Reach, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-block // ignores ctx: the agent is not listening
		return HandedOver, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{From: 4, To: 4}, "why")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Deliver never called")
	}
	r.openBox("a.go", 3)
	r.typeOK("my words, typed and never kept")
	r.settle()
	j.fail = true
	closeOK(t, r.ed)
	<-r.ed.Done()
	if err := r.ed.Err(); !errors.Is(err, ErrDraftNotKept) {
		t.Fatalf("the box's words were not kept (journal refused) and Err at Done does not say so: %v", err)
	}
}

// SMALL: a host Book with a limit under 1 KB: the line at open names the
// limit as "0 KB" (embed's own note; ui says "1000 bytes").
func TestZZRevH5SmallHostLimitNamedRight(t *testing.T) {
	root := localRoot(t)
	j := &comments.MemJournal{}
	wide, err := comments.OpenBook(j, comments.Options{MaxBody: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	{ // another writer, with a larger limit
		r0 := newRig(t, Options{Root: root, Book: wide})
		r0.comment("a.go", Lines{From: 3, To: 3}, "x")
		r0.closeNow()
		if err := wide.EditBody(wide.Draft()[0].ID, strings.Repeat("w", 1500)); err != nil {
			t.Fatal(err)
		}
		wide.Close()
	}
	narrow, err := comments.OpenBook(j, comments.Options{MaxBody: 1000})
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, Options{Root: root, Book: narrow})
	r.state("a line", func(s State) bool { return strings.Contains(s.Note, "over the") })
	r.settle()
	var said []string
	for _, ev := range r.h.seen(EvNote) {
		said = append(said, ev.State.Note)
	}
	said = append(said, r.ed.State().Note)
	all := strings.Join(said, "\n")
	if strings.Contains(all, "over the 0 KB limit") {
		t.Fatalf("the limit is named as 0 KB: %q", said)
	}
}
