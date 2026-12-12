package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/wire"
)

// R75, e and f: a folded draft's whole text can be reached by key and click
// with a multibuffer over the review, and past the live files.

const draftTail = "TAILWORD"

var longDraft = strings.Repeat("größe body ", 40) + draftTail

type hiddenDraft struct {
	t  *testing.T
	l  *Loop
	w  *Workspace
	s  *surface
	d  *Driver
	id comments.ID
}

func newHiddenDraft(t *testing.T, removed bool, hide, body string) *hiddenDraft {
	t.Helper()
	l, _, s := foldSurface(t, 0)
	t.Cleanup(func() { l.Close() })
	r := &hiddenDraft{t: t, l: l, w: l.W, s: s, d: s.driver()}
	w, d := r.w, r.d
	inRank(w) // "past the live files": the sample's items after the 66 new files
	d.Chord('R', port.ModAlt)
	s.size.Y = 4000
	p := filepath.Join(w.cfg.Root, Sample)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	out := strings.Replace(string(data), "\tw := r.Dx()\n\th := r.Dy()\n\treturn w * h\n", "\treturn r.Dx() * r.Dy()\n", 1)
	if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("the reload", func() bool {
		return !w.Busy() && len(w.ReviewItems()) >= 2 && strings.Contains(w.Text(), "return r.Dx() * r.Dy()")
	})
	s.frame()
	if removed {
		at, ok := w.CodeRemovedPoint("h := r.Dy()")
		if !ok {
			t.Fatal("premise: no removed row")
		}
		d.Click(at, 1)
		d.Type(body)
		d.Key(port.KeyEnter, 0)
		s.frame()
		vs := l.Book.ListBase("")
		if len(vs) != 1 {
			t.Fatal("premise: no draft on the removed line")
		}
		r.id = vs[0].ID
	} else {
		text := w.Document().Buf.Snapshot().Text().String()
		r.id = addLineDraft(t, l, strings.Count(text[:strings.Index(text, "return r.Dx() * r.Dy()")], "\n"), body)
	}
	s.frame()
	snap := w.ReviewComposite()
	for _, it := range snap.Doc.Items {
		if slices.ContainsFunc(it.Decls, func(x string) bool { return strings.Contains(x, "Area") }) {
			head, _ := snap.Head(it.Content)
			w.codeAction(s.h, head, reviewcomp.ActMark)
			s.frame()
			if !w.rv.code.fold[it.Content] {
				t.Fatal("premise: no fold")
			}
		}
	}
	switch hide {
	case "multibuffer":
		ctl := NewControl(w, wire.NewHub(nil))
		done := make(chan error, 1)
		go func() {
			_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Text: "geometry.go:1 geometry.go:3"})
			done <- err
		}()
		s.until("dt show", func() bool {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
				return true
			default:
				return false
			}
		})
		if w.listResults() == nil {
			t.Fatal("premise: no multibuffer")
		}
	case "past the live files":
		for i := range 66 {
			if err := os.WriteFile(filepath.Join(w.cfg.Root, fmt.Sprintf("a%02d.go", i)), []byte("package x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		w.Run(s.h, CmdReviewReload)
		s.until("the reload", func() bool { return !w.Busy() && len(w.ReviewItems()) > 66 })
	}
	for ln := range trayMax + 2 {
		addLineDraft(t, l, ln, "newer")
	}
	s.c.keep = true
	s.frame()
	return r
}

func (r *hiddenDraft) sees(x string) bool {
	return slices.ContainsFunc(r.s.c.texts, func(t string) bool { return strings.Contains(t, x) })
}

// step selects the draft by cmd-J, which brings its row into the tray.
func (r *hiddenDraft) step() port.Point {
	r.t.Helper()
	r.d.Chord('\\', port.ModAlt)
	for range trayMax + 6 {
		r.d.Press("ctrl-alt-J")
		r.s.frame()
		if r.w.traySel == r.id {
			break
		}
	}
	ids, at, _ := r.w.TrayRows()
	k := slices.Index(ids, r.id)
	if r.w.traySel != r.id || k < 0 {
		r.t.Fatalf("cmd-J does not reach the draft: %q", r.w.Message())
	}
	return at[k]
}

func (r *hiddenDraft) press() {
	r.t.Helper()
	r.d.Click(r.step(), 1)
	r.s.frame()
	r.s.frame()
}

func TestR75AFoldedDraftsWholeTextIsReachable(t *testing.T) {
	for _, hide := range []string{"multibuffer", "past the live files"} {
		t.Run("file line/"+hide, func(t *testing.T) {
			r := newHiddenDraft(t, false, hide, longDraft)
			r.press()
			p, ok := r.w.FileEditor().MarkPoint(string(r.id))
			if !ok {
				t.Fatal("no mark in the file's tab")
			}
			r.d.Click(port.Point{X: p.X + r.w.fileRect().Min.X, Y: p.Y + r.w.fileRect().Min.Y}, 1)
			r.s.frame()
			if !r.sees(draftTail) {
				t.Fatal("the mark's box does not show the whole text")
			}
		})
		t.Run("removed line/"+hide, func(t *testing.T) {
			r := newHiddenDraft(t, true, hide, longDraft)
			r.press()
			if !r.sees(draftTail) {
				t.Fatalf("the row does not reach the whole text: %q", r.w.Message())
			}
			if !r.sees("Draft on removed") {
				t.Error("the box does not say what it is on")
			}
			r.d.Key(port.KeyEscape, 0)
			r.s.frame()
			if v, _ := r.l.Book.Get(r.id); r.w.Composing() || v.Body != longDraft || v.Base == nil {
				t.Fatalf("esc changed it: %q", r.w.Message())
			}
			r.press()
			r.d.Type(" more")
			r.d.Key(port.KeyEnter, 0)
			r.s.frame()
			if v, _ := r.l.Book.Get(r.id); v.Body != longDraft+" more" || v.Base == nil {
				t.Fatalf("enter: %q, %q", v.Body, r.w.Message())
			}
			at := r.step()
			r.d.Click(at, 1)
			r.d.Click(at, 2)
			r.s.frame()
			r.d.Click(port.Point{X: r.w.fileRect().Min.X + 200, Y: r.w.fileRect().Max.Y - 4}, 1) // away from it
			r.s.frame()
			if v, _ := r.l.Book.Get(r.id); v.Body != longDraft+" more" || len(r.l.Book.List("")) != trayMax+2 || len(r.l.Book.ListBase("")) != 1 {
				t.Fatal("a double click or a press away changed or copied the draft")
			}
		})
		for _, x := range []float32{640, 360} {
			t.Run(fmt.Sprintf("removed line, %v wide/%s", x, hide), func(t *testing.T) {
				r := newHiddenDraft(t, true, hide, longDraft)
				r.s.size.X, r.s.size.Y = x, 700
				r.press()
				if !r.sees(draftTail) {
					t.Fatalf("the row does not reach the whole text: %q", r.w.Message())
				}
			})
		}
		t.Run("removed line, gone while in the box/"+hide, func(t *testing.T) {
			r := newHiddenDraft(t, true, hide, longDraft)
			r.press()
			r.d.Type(" typed")
			if err := r.l.Book.Delete(r.id); err != nil {
				t.Fatal(err)
			}
			r.w.bookChanged()
			r.d.Key(port.KeyEnter, 0)
			r.s.frame()
			if !r.w.Composing() {
				t.Fatal("enter dropped what was typed")
			}
			r.d.Key(port.KeyEscape, 0)
			r.s.frame()
			if n := len(r.l.Book.List("")); n != trayMax+2 {
				t.Fatalf("a removed line's draft became a comment on a line of the file: %d", n)
			}
			if !strings.HasSuffix(r.s.h.clip, " typed") {
				t.Fatalf("what was typed is lost: %q", r.w.Message())
			}
		})
		t.Run("a short draft is whole in its row/"+hide, func(t *testing.T) {
			r := newHiddenDraft(t, true, hide, "why?")
			r.press()
			if r.w.Composing() || !r.sees("why?") {
				t.Fatal("a row that shows all of it opened the box")
			}
		})
	}
	t.Run("the review shows it", func(t *testing.T) {
		r := newHiddenDraft(t, true, "", longDraft)
		r.press()
		if r.w.Composing() || !r.sees(draftTail) {
			t.Fatal("the fold's own box is not how it is shown")
		}
	})
}
