package embed

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// h5 promise 1: a draft the person wrote is never dropped or cut without a
// line saying so. Over the limit in the comment box, then Close, then a
// reopen: either the draft is there whole, or a line said, before or at the
// close, that the text was not kept (the limit). Never a cut copy.
func TestH5DraftOverTheLimitAtClose(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{From: 3, To: 3})
	r.settle()
	r.sf.spec("ctrl-alt-C") // comment.add
	r.state("the comment box", func(s State) bool { return s.Pane == "comment" })
	big := strings.Repeat("words ", 12000) // 72,000 bytes
	r.typeOK(big)
	r.settle()
	var said []string
	for _, ev := range r.h.seen(EvNote) {
		said = append(said, ev.State.Note)
	}
	said = append(said, r.ed.State().Note)
	r.closeNow()
	said = append(said, fmt.Sprint(r.ed.Err()))
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.settle()
	kept := false
	for _, d := range r2.ed.book.Draft() {
		switch {
		case d.Body == strings.TrimSpace(big):
			kept = true
		case strings.HasPrefix(strings.TrimSpace(big), d.Body):
			t.Fatalf("a cut copy was stored: %d of %d bytes", len(d.Body), len(strings.TrimSpace(big)))
		}
	}
	told := strings.Contains(strings.Join(said, "\n"), "limit")
	if !kept && !told {
		t.Fatalf("the draft is gone and no line said so; lines: %q", said)
	}
}

// boxText is the comment box's text as its document holds it, read on the
// UI goroutine (not the text input's: after a refused edit the input
// method's picture still holds it, by design).
func (r *rig) boxText() string {
	var s string
	r.sf.on(func(port.Client, port.Host) { s, _ = r.ed.cl.ws.Load().ComposerText() })
	return s
}

func (r *rig) openBox(path string, line int) {
	r.t.Helper()
	r.open(path, Lines{From: line, To: line})
	r.settle()
	r.sf.spec("ctrl-alt-C")
	r.state("the comment box", func(s State) bool { return s.Pane == "comment" })
}

// paste puts s in the box as a paste does: one replacement of the
// selection (the text input's ReplaceText).
func (r *rig) paste(s string) {
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		a, b := ti.Selection()
		ti.ReplaceText(min(a, b), max(a, b), s)
	})
}

// Up to the limit and one past it; a paste that crosses it; 1 MB; a
// character of two bytes at the boundary: refused whole, never cut, said.
func TestH5BoxLimitAtTypingAndPaste(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.openBox("a.go", 3)
	max := comments.MaxText
	r.paste(strings.Repeat("a", max-1))
	r.typeOK("b") // exactly at the limit
	if n := len(r.boxText()); n != max {
		t.Fatalf("at the limit: %d", n)
	}
	for _, try := range []string{"c", "é", "crossing", strings.Repeat("x", 1<<20)} {
		r.paste(try)
		if got := r.boxText(); len(got) != max || !strings.HasSuffix(got, "ab") {
			t.Fatalf("%d bytes added past the limit: now %d", len(try), len(got))
		}
		want := fmt.Sprintf("64 KB limit, %d bytes over", len(try))
		r.state(want, func(s State) bool { return strings.Contains(s.Note, want) })
	}
	// shorter, then the two-byte character fits only once there is room
	r.sf.key(port.KeyBackspace, 0)
	r.paste("é")
	if got := r.boxText(); len(got) != max-1 || !strings.HasSuffix(got, "a") {
		t.Fatalf("é with one byte free: %d bytes, ends %q", len(got), got[len(got)-3:])
	}
	r.typeOK("z")
	if got := r.boxText(); len(got) != max || !utf8.ValidString(got) {
		t.Fatalf("z with one byte free: %d", len(got))
	}
	r.sf.key(port.KeyEnter, 0) // keep it: exactly what the box shows
	r.state("the draft", func(s State) bool { return s.Drafts == 1 })
	if d := r.ed.book.Draft(); len(d) != 1 || len(d[0].Body) != max {
		t.Fatalf("kept %d bytes", len(d[0].Body))
	}
}

// a too-long draft kept by another writer (a Book with a larger limit, an
// older journal): reopened, shown whole, said in one line, not sent;
// shortened in the box (still over) it is kept as typed, at Close,
// CloseDiscard and Sleep; grown, refused.
func TestH5DraftOverTheLimitFromAnotherWriter(t *testing.T) {
	for _, how := range []string{"close", "discard", "sleep", "enter"} {
		t.Run(how, func(t *testing.T) {
			root, dir := stateRoot(t)
			long := strings.TrimSpace(strings.Repeat("long words ", 7000)) // 76,999 bytes
			wide, err := comments.OpenWorkspace(root, comments.PerUser{Dir: filepath.Join(dir, "comments")}, comments.Options{MaxBody: 1 << 20})
			if err != nil {
				t.Fatal(err)
			}
			{ // another writer: a dt of a build with a larger limit
				r0 := newRig(t, Options{Root: root, Book: wide})
				r0.comment("a.go", Lines{From: 3, To: 3}, "x")
				r0.closeNow()
				id := wide.Draft()[0].ID
				if err := wide.EditBody(id, long); err != nil {
					t.Fatal(err)
				}
				wide.Close()
			}
			r := newRig(t, Options{Root: root, StateDir: dir})
			note := r.state("the line", func(s State) bool { return strings.Contains(s.Note, "over the 64 KB limit") }).Note
			if r.ed.State().Drafts != 1 || strings.Contains(note, "\n") {
				t.Fatalf("drafts %d note %q", r.ed.State().Drafts, note)
			}
			r.open("a.go", Lines{From: 3, To: 3})
			if err := r.ed.Send(); err != nil {
				t.Fatal(err)
			}
			r.state("not sent, said", func(s State) bool { return strings.Contains(s.Note, "bytes over 64 KB limit") })
			if r.ed.State().Batches != 0 {
				t.Fatal("a too-long draft was sealed")
			}
			r.settle()
			if err := r.ed.Run(CmdCommentEdit); err != nil { // the draft on the caret's line, in the box
				t.Fatal(err)
			}
			r.state("the box", func(s State) bool { return s.Pane == "comment" })
			if got := r.boxText(); got != long {
				t.Fatalf("the box holds %d of %d bytes", len(got), len(long))
			}
			r.paste("grow") // refused: it is over already
			r.sf.key(port.KeyBackspace, 0)
			r.sf.key(port.KeyBackspace, 0)
			want := r.boxText()
			if len(want) != len(long)-2 {
				t.Fatalf("box %d bytes", len(want))
			}
			switch how {
			case "close":
				r.closeNow()
			case "discard":
				r.ed.CloseDiscard()
				<-r.ed.Done()
			case "sleep":
				if err := r.ed.Sleep(); err != nil {
					t.Fatal(err)
				}
				<-r.ed.Done()
			case "enter":
				r.sf.key(port.KeyEnter, 0)
				r.state("kept", func(s State) bool { return s.Pane != "comment" })
				r.closeNow()
			}
			if err := r.ed.Err(); err != nil && !errors.Is(err, ErrUnsaved) {
				t.Fatalf("Err %v", err)
			}
			r2 := newRig(t, Options{Root: root, StateDir: dir})
			r2.state("the draft", func(s State) bool { return s.Drafts == 1 })
			if d := r2.ed.book.Draft(); d[0].Body != want {
				t.Fatalf("kept %d bytes, the box showed %d", len(d[0].Body), len(want))
			}
		})
	}
}

// dt comment (the control route) over the limit: refused, and the answer
// says the limit.
func TestH5ControlCommentOverTheLimit(t *testing.T) {
	b, _ := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	_, err := b.AddVia("a.go", comments.Selection{}, strings.Repeat("x", comments.MaxText+1), "dt")
	if !errors.Is(err, comments.ErrTooLong) || !strings.Contains(err.Error(), "1 over the limit of 65536") {
		t.Fatalf("%v", err)
	}
}

// failJournal is a journal whose appends fail once told to.
type failJournal struct {
	comments.MemJournal
	fail bool
}

func (j *failJournal) Append(rec []byte) error {
	if j.fail {
		return errors.New("disk full")
	}
	return j.MemJournal.Append(rec)
}

// The box's typing that cannot be kept at Close (the journal refuses it):
// Err says so (the text is in the log), whichever close.
func TestH5CloseSaysTheBoxNotKept(t *testing.T) {
	for _, discard := range []bool{false, true} {
		j := &failJournal{}
		b, err := comments.OpenBook(j, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		r := newRig(t, Options{Root: localRoot(t), Book: b})
		r.openBox("a.go", 3)
		r.typeOK("my words")
		r.settle()
		j.fail = true
		if discard {
			r.ed.CloseDiscard()
		} else {
			closeOK(t, r.ed)
		}
		<-r.ed.Done()
		if err := r.ed.Err(); !errors.Is(err, ErrDraftNotKept) || !strings.Contains(err.Error(), "disk full") {
			t.Fatalf("discard %v: Err %v", discard, err)
		}
	}
}

// Mid-composition (an input method's marked text) at Close: what the box
// holds is kept; undo after a refused paste never goes past the limit; a
// file save racing the box's typing loses nothing.
func TestH5BoxMidIMEUndoAndSave(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.openBox("a.go", 3)
	r.typeOK("base ")
	r.paste(strings.Repeat("a", comments.MaxText)) // refused
	r.sf.chord('Z', port.ModCmd)                   // undo, redo: never past the limit
	r.sf.chord('Z', port.ModCmd|port.ModShift)
	if n := len(r.boxText()); n > comments.MaxText {
		t.Fatalf("undo/redo took the box to %d bytes", n)
	}
	r.sf.key(port.KeyEnd, port.ModCmd)         // the caret to the end of the box
	r.sf.on(func(c port.Client, _ port.Host) { // compose "かな" at the end, not committed
		ti := c.TextInput()
		n, _ := ti.Selection() // the caret, in the input method's picture
		ti.ReplaceText(n, n, "かな")
		ti.SetMarkedRange(n, n+2)
	})
	go r.sf.chord('S', port.ModCmd) // a save of the file, racing
	r.typeOK("")
	want := r.boxText()
	if !strings.HasPrefix(want, "base") || !strings.HasSuffix(want, "かな") {
		t.Fatalf("box %q", want)
	}
	r.closeNow()
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.state("the draft", func(s State) bool { return s.Drafts == 1 })
	if d := r2.ed.book.Draft(); strings.TrimSpace(d[0].Body) != strings.TrimSpace(want) {
		t.Fatalf("kept %q, the box held %q", d[0].Body, want)
	}
}

// Every surface a comment box opens on (the file pane, a multibuffer's
// excerpt, the review's code and its removed lines): a paste over the
// limit is refused whole and said; what the person then types is kept.
func TestH5LimitOnEverySurface(t *testing.T) {
	ev12Each(t, []ev12Surface{ev12File, ev12Multi, ev12Review, ev12Removed}, func(t *testing.T, p *ev12, s ev12Surface) {
		p.begin(s, 10)
		p.paste(strings.Repeat("y", comments.MaxText+1))
		p.frame()
		if got := p.boxText(); got != "" {
			t.Fatalf("the box took %d bytes", len(got))
		}
		if !strings.Contains(p.note(), "64 KB limit") {
			t.Fatalf("note %q", p.note())
		}
		p.typeOK("mine")
		p.sf.key(port.KeyEnter, 0)
		p.frame()
		if p.composing() || p.ed.State().Drafts != 1 {
			t.Fatalf("composing %v, drafts %d", p.composing(), p.ed.State().Drafts)
		}
	})
}

// An input method at the limit, mid-text and at the end: a composition
// grows (refused), grows again (refused), then is committed or cancelled,
// with a paste refused while it is open. The person's text around it is
// never touched. The first refused update ends the composition (R87:
// cancelled, nothing of it lands), so what the input method sends after it
// lands nowhere, its commit included.
func TestH5IMEAtTheLimit(t *testing.T) {
	for _, where := range []string{"mid", "end"} {
		for _, end := range []string{"commit", "cancel"} {
			t.Run(where+"/"+end, func(t *testing.T) {
				r := newRig(t, Options{Root: localRoot(t)})
				r.openBox("a.go", 3)
				max := comments.MaxText
				pre, post := strings.Repeat("A", (max-3)/2), ""
				if where == "mid" {
					post = strings.Repeat("B", max-3-len(pre))
				} else {
					pre = strings.Repeat("A", max-3)
				}
				r.paste(pre + post)
				r.settle()
				k := len(pre) // ASCII: runes are bytes
				ime := func(fn func(ti port.TextInputClient)) {
					r.sf.on(func(c port.Client, _ port.Host) { fn(c.TextInput()) })
				}
				ime(func(ti port.TextInputClient) { ti.SetSelection(k, k) })
				ime(func(ti port.TextInputClient) { ti.ReplaceText(k, k, "か"); ti.SetMarkedRange(k, k+1) })
				ime(func(ti port.TextInputClient) { ti.ReplaceText(k, k+1, "かな"); ti.SetMarkedRange(k, k+2) })
				r.paste("pasted while composing")
				ime(func(ti port.TextInputClient) { ti.ReplaceText(k, k+2, "かなた"); ti.SetMarkedRange(k, k+3) })
				if end == "commit" {
					ime(func(ti port.TextInputClient) { ti.ReplaceText(k, k+3, "か"); ti.SetMarkedRange(-1, -1) })
				} else {
					ime(func(ti port.TextInputClient) { ti.ReplaceText(k, k+3, ""); ti.SetMarkedRange(-1, -1) })
				}
				r.settle()
				want := pre + post
				if got := r.boxText(); got != want {
					t.Fatalf("box %d bytes, want %d (prefix ok %v, suffix ok %v)", len(got), len(want), strings.HasPrefix(got, pre), strings.HasSuffix(got, post))
				}
			})
		}
	}
}

// Close gives up waiting (CloseWait) with typing in the box: a store that
// hangs a save before the box is decided says "unknown"; a hung delivery
// with a journal that works keeps the box as a draft and says nothing of it.
func TestH5LateCloseBoxFate(t *testing.T) {
	t.Run("hung save", func(t *testing.T) {
		st := &hungStore{newMemStore(map[string]string{"/mem/ws/a.go": sample}), make(chan struct{})}
		defer close(st.release)
		b, _ := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		r := newRig(t, Options{Root: "/mem/ws", Store: st, Book: b, CloseWait: 200 * time.Millisecond})
		r.open("a.go", Lines{})
		r.typeOK("// edited\n")
		r.sf.chord('S', 0) // R95: Close never saves; cmd-S starts the hung save
		r.openBox("a.go", 3)
		r.typeOK("words in the box")
		r.settle()
		r.ed.CloseDiscard() // closes while the save is hung past CloseWait; ws.Close keeps the box before waiting
		<-r.ed.Done()
		if err := r.ed.Err(); errors.Is(err, ErrDraftNotKept) {
			t.Fatalf("Err %v: the box was kept", err)
		}
		if !slices.ContainsFunc(b.Draft(), func(d comments.DraftItem) bool { return d.Body == "words in the box" }) {
			t.Fatal("the box's words are not a draft")
		}
	})
	t.Run("hung delivery", func(t *testing.T) {
		b, _ := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		block := make(chan struct{})
		defer close(block)
		r := newRig(t, Options{Root: localRoot(t), Book: b, CloseWait: 200 * time.Millisecond})
		r.h.answer = func(int, Batch) (Reach, error) { <-block; return HandedOver, nil }
		r.comment("a.go", Lines{From: 4, To: 4}, "sent one")
		r.ed.Send()
		waitFor(t, "the delivery", func() bool { return len(r.h.delivered()) == 1 })
		r.openBox("a.go", 3)
		r.typeOK("kept words")
		r.settle()
		closeOK(t, r.ed)
		<-r.ed.Done()
		if err := r.ed.Err(); errors.Is(err, ErrDraftNotKept) {
			t.Fatalf("Err %v: the box was kept", err)
		}
		if !slices.ContainsFunc(b.Draft(), func(d comments.DraftItem) bool { return d.Body == "kept words" }) {
			t.Fatal("the box's words are not a draft")
		}
	})
}
