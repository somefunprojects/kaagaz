package ui

// rev-calib, promise 4: a draft inside a fold keeps its tray row, and
// reaching it from there shows it.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// BIG, older gap the batch claims closed: foldOf is nil whenever a
// multibuffer covers the pane, several definitions too (ui/bookview.go, foldOf).
func TestZZRevcalibFoldedDraftKeepsItsRowUnderAMultibuffer(t *testing.T) {
	t.Skip("rev-calib BIG, older or beyond this batch, waits for the front's ruling: a folded draft loses its row with a multibuffer over the review (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	l, s, _ := codeSurface(t)
	defer l.Close()
	w := l.W
	_, head, body := onlyItem(t, w)
	bs := w.Document().Buf.Snapshot()
	text := bs.Text().String()
	line := strings.Count(text[:strings.Index(text, "// Edited by hand.")], "\n")
	id := addLineDraft(t, l, line, "inside the fold")
	s.frame()
	w.codeAction(s.h, head, reviewcomp.ActMark)
	s.frame()
	if !foldedItems(w.ReviewComposite())[body] {
		t.Fatal("premise: no fold")
	}
	_, _, last, ok := w.ReviewComposite().Home(Sample, bs, line, line)
	if !ok {
		t.Fatal("premise: no home")
	}
	for ln := range trayMax + 2 {
		addLineDraft(t, l, last+1+ln, "another draft")
	}
	s.frame()
	if ids, _, _ := w.TrayRows(); !slices.Contains(ids, id) {
		t.Fatal("premise: no row before")
	}
	if err := w.OpenMultibuffer(s.h, []string{Sample + ":1-3"}); err != nil { // dt show, or several definitions
		t.Fatal(err)
	}
	s.settle()
	s.frame()
	if ids, _, _ := w.TrayRows(); !slices.Contains(ids, id) {
		t.Fatalf("the folded draft lost its row when a multibuffer covered the review (its item is folded still): %v", ids)
	}
}

// BIG, older gap the batch claims closed (and now the fold opens unseen):
// jumpToBase never gives the review pane the window (ui/basecomments.go).
func TestZZRevcalibFoldedRemovedDraftIsShownAtNarrowWidths(t *testing.T) {
	t.Skip("rev-calib BIG, older or beyond this batch, waits for the front's ruling: reaching a folded draft opens it offscreen at narrow widths (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	for _, layout := range []string{"wide, control", "narrow", "file only"} {
		t.Run(layout, func(t *testing.T) {
			l, s, d := codeSurface(t)
			defer l.Close()
			w := l.W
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
			at, ok := w.CodeRemovedPoint("h := r.Dy()")
			if !ok {
				t.Fatal("premise: no removed row")
			}
			d.Click(at, 1)
			d.Type("why inline?")
			d.Key(port.KeyEnter, 0)
			s.frame()
			vs := l.Book.ListBase("")
			if len(vs) != 1 {
				t.Fatal("premise: no draft")
			}
			snap := w.ReviewComposite()
			body, ok := snap.BaseHome(vs[0].Path, vs[0].Start)
			if !ok {
				t.Fatal("premise: no home")
			}
			head, _ := snap.Head(snap.ItemOf(body).Content)
			w.codeAction(s.h, head, reviewcomp.ActMark)
			w.setFocus(s.h, paneLeft)
			switch layout {
			case "narrow":
				s.size.X = 2*minPane - 1
			case "file only":
				w.cfg.Layout = LayoutFile
			}
			s.frame()
			s.frame()
			if !foldedItems(w.ReviewComposite())[body] {
				t.Fatal("premise: no fold")
			}
			ids, rows, _ := w.TrayRows()
			k := slices.Index(ids, vs[0].ID)
			if k < 0 {
				t.Fatal("premise: no row")
			}
			d.Click(rows[k], 1)
			s.frame()
			s.frame()
			if !visible(w.reviewRect()) {
				t.Fatalf("the press did not show the draft (review pane not on screen; fold open now: %v; strip %q)", !foldedItems(w.ReviewComposite())[body], w.Message())
			}
		})
	}
}

// BIG, older gap the batch claims closed: past 64 files the folded item has
// no live excerpt, so Home finds no fold (ui/bookview.go, foldOf).
func TestZZRevcalibFoldedDraftKeepsItsRowPastTheCapOfLiveFiles(t *testing.T) {
	t.Skip("rev-calib BIG, older or beyond this batch, waits for the front's ruling: a folded draft loses its row past 64 files (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	for _, files := range []int{2, 66} {
		t.Run(fmt.Sprintf("%d changed files before it", files), func(t *testing.T) {
			l, s, _ := codeSurface(t)
			defer l.Close()
			w := l.W
			it, head, body := onlyItem(t, w)
			text := w.Document().Buf.Snapshot().Text().String()
			line := strings.Count(text[:strings.Index(text, "// Edited by hand.")], "\n")
			id := addLineDraft(t, l, line, "inside the fold")
			w.codeAction(s.h, head, reviewcomp.ActMark)
			s.frame()
			if !foldedItems(w.ReviewComposite())[body] {
				t.Fatal("premise: no fold")
			}
			for i := range files {
				if err := os.WriteFile(filepath.Join(w.cfg.Root, fmt.Sprintf("a%02d.go", i)), []byte("package x\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			w.Run(s.h, CmdReviewReload)
			s.until("the reload", func() bool { s.frame(); return !w.Busy() && len(w.ReviewItems()) > files })
			for ln := range trayMax + 2 {
				addLineDraft(t, l, ln, "newer")
			}
			s.frame()
			s.frame()
			if !w.rv.code.fold[it.Content] {
				t.Fatal("premise: the fold did not last the reload")
			}
			if ids, _, _ := w.TrayRows(); !slices.Contains(ids, id) {
				t.Fatalf("the draft inside the fold has no row: %v", ids)
			}
		})
	}
}
