package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Attacks on nb-susp-fix's three promises (S1 save-all, S3 the outbox
// hook, S4 one search hit) and the rulings they must keep.

// ---------------------------------------------------------------- S3: the outbox hook

// heldChanged makes a held batch of one comment on "target new", then
// has the agent write first (Changed). It returns the batch as the
// outbox read it and agent, which writes f.txt and waits for it.
func heldChanged(t *testing.T, first string) (*Loop, *surface, string, comments.Batch, func(string)) {
	t.Helper()
	l, s, p, root := g84Loop(t, "")
	p.busy = true
	d := s.driver()
	if err := d.GoTo("target new"); err != nil {
		t.Fatal(err)
	}
	l.W.Run(s.h, CmdComment)
	d.Type("the words")
	d.Press("ctrl-alt-enter")
	s.until("held", func() bool {
		bs := l.Book.Batches()
		return len(bs) == 1 && bs[0].Delivery == comments.Held
	})
	agent := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		l.W.checkDisk()
		s.until("the agent's edit", func() bool {
			return l.W.DocumentOf("f.txt").Buf.Snapshot().Text().String() == text
		})
		s.settle()
	}
	if first != "" {
		agent(first)
	}
	now, err := l.Book.BatchNow(l.Book.Batches()[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return l, s, root, now, agent
}

// sentHolds fails if what goes to the harness claims a text the file does
// not hold at send: "now reads" text not in the file, or "current" whose
// quote is not there.
func sentHolds(t *testing.T, root string, it comments.Item) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, it.Path))
	disk := string(b)
	switch it.Status {
	case comments.Changed:
		if err != nil || !strings.Contains(disk, it.NowText+it.NowTail) {
			t.Errorf("sent as Changed reading %q; the file reads %q (%v)", it.NowText, disk, err)
		}
	case comments.Current, comments.Moved:
		if err != nil || !strings.Contains(disk, it.Anchor.Quote) {
			t.Errorf("sent as %v quoting %q; the file reads %q (%v)", it.Status, it.Anchor.Quote, disk, err)
		}
	}
	if it.Body == "" {
		t.Errorf("the comment's words were dropped: %+v", it)
	}
}

func TestZZNbSuspAttackOutbox(t *testing.T) {
	line := func(s string) string { return strings.Replace(g84LoopNew, "target new", s, 1) }
	for _, c := range []struct {
		name, first string
		then        []string // the agent's writes between the read and the send
		rm          bool     // the file removed at the end
	}{
		{"twice", line("target nEw"), []string{line("target NEw"), line("target NEW")}, false},
		{"back to what was read", line("target nEw"), []string{line("target X"), line("target nEw")}, false},
		{"line deleted", line("target nEw"), []string{"one\ntwo\nfour\nfive\n"}, false},
		{"lines above added", line("target nEw"), []string{"zero\n" + line("target nEw")}, false},
		{"current then edited", "", []string{line("target NEW")}, false},
		{"current, line deleted", "", []string{"one\ntwo\nfour\nfive\n"}, false},
		{"file deleted", line("target nEw"), nil, true},
		{"current, file deleted", "", nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, _, root, now, agent := heldChanged(t, c.first)
			for _, text := range c.then {
				agent(text)
			}
			if c.rm {
				if err := os.Remove(filepath.Join(root, "f.txt")); err != nil {
					t.Fatal(err)
				}
				l.W.checkDisk()
			}
			got := bookSink{l.W}.AtSend(context.Background(), now)
			if len(got.Items) != len(now.Items) {
				t.Fatalf("items %d, read %d: a comment dropped", len(got.Items), len(now.Items))
			}
			for i, it := range got.Items {
				sentHolds(t, root, it)
				if it.Body != now.Items[i].Body || it.Comment != now.Items[i].Comment {
					t.Errorf("the comment was rewritten: %+v", it)
				}
			}
		})
	}
}

// Two comments on one range: each sent with its own claim, both kept.
func TestZZNbSuspAttackOutboxTwoOnOneRange(t *testing.T) {
	l, s, p, root := g84Loop(t, "")
	p.busy = true
	d := s.driver()
	for _, words := range []string{"first words", "second words"} {
		if err := d.GoTo("target new"); err != nil {
			t.Fatal(err)
		}
		s.settle()
		l.W.Run(s.h, CmdComment)
		d.Type(words)
		d.Press("cmd-enter")
		s.settle()
	}
	s.until("two held", func() bool { return len(l.Book.Batches()) == 2 })
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		l.W.checkDisk()
		s.until("edit", func() bool { return l.W.DocumentOf("f.txt").Buf.Snapshot().Text().String() == text })
		s.settle()
	}
	write(strings.Replace(g84LoopNew, "target new", "target nEw", 1))
	var read []comments.Batch
	for _, b := range l.Book.Batches() {
		now, err := l.Book.BatchNow(b.ID)
		if err != nil {
			t.Fatal(err)
		}
		read = append(read, now)
	}
	write(strings.Replace(g84LoopNew, "target new", "target NEw", 1))
	for _, now := range read {
		got := bookSink{l.W}.AtSend(context.Background(), now)
		if len(got.Items) != len(now.Items) {
			t.Fatalf("a comment dropped: %d of %d", len(got.Items), len(now.Items))
		}
		for _, it := range got.Items {
			sentHolds(t, root, it)
		}
	}
}

// ---------------------------------------------------------------- S4: one search hit

// oneHit searches q with one hit at ref and reports the line the caret is
// on in the shown file and the strip.
func oneHit(t *testing.T, w *Workspace, s *surface, f *fakeSearch, q, ref string) (string, string) {
	t.Helper()
	f.res[q] = hits(false, false, ref)
	s.search()
	s.typ(q)
	s.press(port.KeyEnter, 0)
	s.settle()
	return caretLine(w.cur.ed), w.Message()
}

func caretLine(ed *view.Editor) string {
	txt := ed.Text()
	at := ed.Selections().Main().Head
	ls := strings.LastIndex(txt[:at], "\n") + 1
	le := strings.IndexByte(txt[at:], '\n')
	if le < 0 {
		le = len(txt) - at
	}
	return txt[ls : at+le]
}

func TestZZNbSuspAttackSearchUnsaved(t *testing.T) {
	for _, c := range []struct {
		name string
		at   int // byte offset the unsaved text goes in
		text string
	}{
		{"above", 0, "added\n"},
		{"below", len(searchA), "added\n"},
		{"on the line", len("alpha beta\ngamma beta\n"), "x "},
		{"hit text changed", len("alpha beta\ngamma beta\nbeta "), "X"},
		{"line removed above", -1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, s, f := newSearch(t)
			if c.at < 0 {
				w.cur.ed.SelectRange(s.h, 0, len("alpha beta\n"))
				s.typ("")
				s.press(port.KeyBackspace, 0)
			} else {
				w.cur.ed.SelectRange(s.h, c.at, c.at)
				s.typ(c.text)
			}
			s.settle()
			if !w.cur.doc.Modified() {
				t.Fatalf("premise: not unsaved: %q", w.cur.ed.Text())
			}
			before := w.cur.ed.Selections().Main()
			_, msg := oneHit(t, w, s, f, "delta", "a.go:3")
			if !strings.Contains(msg, "unsaved") {
				t.Errorf("one hit into unsaved a.go said %q", msg)
			}
			if after := w.cur.ed.Selections().Main(); after != before {
				t.Errorf("the refused hit moved the caret: %v -> %v", before, after)
			}
			if w.inp != nil {
				t.Errorf("the box stays open: %q", boxSays(w))
			}
		})
	}
}

// Unsaved typing made while the search is in flight: checked at the landing.
func TestZZNbSuspAttackSearchUnsavedDuringFlight(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["delta"] = hits(false, false, "a.go:3")
	g := make(chan struct{})
	f.gate["delta"] = g
	s.search()
	s.typ("delta")
	s.press(port.KeyEnter, 0)
	s.frame()
	ed := w.tabs["a.go"].ed
	ed.ReplaceText(0, 0, "added\n")
	if !w.tabs["a.go"].doc.Modified() {
		t.Fatalf("premise: not unsaved")
	}
	close(g)
	s.settle()
	if l := caretLine(ed); w.cur.path == "a.go" && !strings.Contains(l, "delta") && !strings.Contains(w.Message(), "unsaved") {
		t.Errorf("landed on %q (%q)", l, w.Message())
	}
}

// Clean files jump as before: two identical lines, CRLF, non-ASCII; and
// an unsaved file undone back to clean.
func TestZZNbSuspAttackSearchCleanJumps(t *testing.T) {
	for _, c := range []struct {
		name, text, ref, want string
		line                  int
	}{
		{"two identical lines", "a\ndelta\nb\ndelta\n", "a.go:4", "delta", 4},
		{"crlf", "a\r\nb\r\ndelta\r\n", "a.go:3", "delta", 3},
		{"non-ascii", "é\n日本\nü delta\n", "a.go:3", "ü delta", 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, s, f := newSearchIn(t, map[string]string{"a.go": c.text, "b.go": "b\n"})
			got, msg := oneHit(t, w, s, f, "delta", c.ref)
			ed := w.cur.ed
			n := strings.Count(ed.Text()[:ed.Selections().Main().Head], "\n") + 1
			if w.cur.path != "a.go" || !strings.Contains(got, "delta") || n != c.line {
				t.Errorf("landed on %q (line %d of %s), said %q", got, n, w.cur.path, msg)
			}
		})
	}
	t.Run("undone to clean", func(t *testing.T) {
		w, s, f := newSearch(t)
		w.cur.ed.SelectRange(s.h, 0, 0)
		s.typ("added\n")
		s.settle()
		s.chord('z', port.ModCmd)
		s.settle()
		if w.cur.doc.Modified() {
			t.Fatalf("premise: still unsaved %q", w.cur.ed.Text())
		}
		got, msg := oneHit(t, w, s, f, "delta", "a.go:3")
		if !strings.Contains(got, "delta") {
			t.Errorf("landed on %q, said %q", got, msg)
		}
	})
}

// The file open in both sides, unsaved through the other side's view:
// refused (one document).
func TestZZNbSuspAttackSearchBothSides(t *testing.T) {
	w, s, f := newSearch(t)
	w.Run(s.h, CmdTabSplit)
	s.settle()
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.typ("added\n")
	s.settle()
	w.Run(s.h, CmdOtherSide)
	s.settle()
	if !w.tabs["a.go"].doc.Modified() {
		t.Fatalf("premise: not unsaved")
	}
	before := w.cur.ed.Selections().Main()
	got, msg := oneHit(t, w, s, f, "delta", "a.go:3")
	if !strings.Contains(msg, "unsaved") && !strings.Contains(got, "delta") {
		t.Errorf("landed on %q, said %q", got, msg)
	}
	if strings.Contains(msg, "unsaved") && w.cur.ed.Selections().Main() != before {
		t.Errorf("refused, but the caret moved")
	}
}

// R88: several hits, one in an unsaved file, still open a results tab.
func TestZZNbSuspAttackSearchSeveralStillList(t *testing.T) {
	w, s, f := newSearch(t)
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.typ("added\n")
	s.settle()
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.settle()
	if !strings.Contains(w.Message(), "2 places") {
		t.Errorf("several hits said %q", w.Message())
	}
}

// A program's dt show of one reference (not a search hit) is not refused
// by the search's rule.
func TestZZNbSuspAttackShowNotHitUnchanged(t *testing.T) {
	w, s, _ := newSearch(t)
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.typ("added\n")
	s.settle()
	c := NewControl(w, wire.NewHub(nil))
	done := make(chan error, 1)
	go func() {
		_, err := c.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "b.go"}}})
		done <- err
	}()
	s.until("shown", func() bool {
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("show: %v", err)
			}
			return true
		default:
			s.frame()
			return false
		}
	})
}

// ---------------------------------------------------------------- S2: the close prompt when narrow

func narrowTo(s *surface, size port.Point) {
	s.size = size
	s.frame()
	s.frame()
}

// ---------------------------------------------------------------- S4 round 1: every error into the search box

// Each engine error reads "search failed: <its first line>" in the box,
// which stays open; only the one-hit refusal (its own type) is said in the
// strip with the box closed.
func TestZZNbSuspAttackSearchErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
	}{
		{"unsupported", wire.Errorf(wire.CodeUnsupported, "this editor does not answer search")},
		{"unsupported sentinel", wire.ErrUnsupported},
		{"cancelled", context.Canceled},
		{"timeout", context.DeadlineExceeded},
		{"read failure", fmt.Errorf("read index: %w", os.ErrPermission)},
		{"busy", wire.Errorf(wire.CodeBusy, "too many requests\nsecond line")},
		{"not found", wire.Errorf(wire.CodeNotFound, "no index")},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, s, f := newSearch(t)
			f.err = c.err
			s.search()
			s.typ("delta")
			s.press(port.KeyEnter, 0)
			s.settle()
			first, _, _ := strings.Cut(c.err.Error(), "\n")
			if w.inp == nil || !strings.HasPrefix(boxSays(w), "search failed: "+first) {
				t.Errorf("box open %v, says %q; want \"search failed: %s\"", w.inp != nil, boxSaysSafe(w), first)
			}
			if strings.Contains(w.Message(), "place") {
				t.Errorf("the strip says %q", w.Message())
			}
		})
	}
	t.Run("unsaved refusal", func(t *testing.T) {
		w, s, f := newSearch(t)
		w.cur.ed.SelectRange(s.h, 0, 0)
		s.typ("added\n")
		s.settle()
		_, msg := oneHit(t, w, s, f, "delta", "a.go:3")
		want := "1 place with “delta”: a.go has unsaved changes (search read from disk) — save and search again"
		if msg != want || w.inp != nil {
			t.Errorf("strip %q (box open %v), want %q", msg, w.inp != nil, want)
		}
	})
}

// dt search --show (Hits, a program's Show): the refusal crosses the
// channel as an ordinary *wire.Error with its sentence; several hits
// still open the results tab.
func TestZZNbSuspAttackSearchShowChannel(t *testing.T) {
	w, s, _ := newSearch(t)
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.typ("added\n")
	s.settle()
	c := NewControl(w, wire.NewHub(nil))
	show := func(refs ...wire.Ref) error {
		done := make(chan error, 1)
		go func() {
			_, err := c.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs, Hits: true, From: wire.Origin{Program: "dt"}})
			done <- err
		}()
		var err error
		s.until("answered", func() bool {
			select {
			case err = <-done:
				return true
			default:
				s.frame()
				return false
			}
		})
		return err
	}
	err := show(wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 3, To: 3}})
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeUnsupported || !strings.Contains(we.Msg, "unsaved changes") {
		t.Errorf("one hit into unsaved a.go: %v (%T)", err, err)
	}
	if err := show(wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 3, To: 3}}, wire.Ref{Path: "b.go", Lines: &wire.LineRange{From: 1, To: 1}}); err != nil {
		t.Errorf("several hits: %v", err)
	}
}
