package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// OK pressed, then the person's attention away before its build ends, and
// back later (one may leave after a comment and come back). Two ways it is
// away:
//   - hidden: the editor behind another harness tab (embed SetHidden:
//     frames stop, SetFrameLive(false)), shown again later;
//   - on screen: the review left with no input while the host's Show
//     brings another file forward, then the review back.
// Each with no newer reload, with a newer reload already building at the
// OK, and with a newer reload landing in the middle. What he meets is
// true: the newest document settled, equal to a whole build, Busy settled,
// and no tick of an item whose own lines hold an unsaved edit. While
// hidden a build in slices waits for frames (R102), so Busy says true
// there; it is logged.

var dhAways = []string{"hidden", "host show"}

// dhAway is the attention away: mid, if given, runs while it is (a reload
// begun before, for hidden: no frame begins one then).
func dhAway(t *testing.T, w *Workspace, s *surface, away string, mid func()) {
	t.Helper()
	switch away {
	case "hidden":
		w.SetFrameLive(false)
		time.Sleep(300 * time.Millisecond)
		if mid != nil {
			mid()
		}
		t.Logf("hidden: Busy %v, building %v", w.Busy(), w.codeBuilding())
		w.SetFrameLive(true)
	case "host show":
		ctl := NewControl(w, wire.NewHub(nil))
		dhShow(t, s, ctl, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: filepath.Join(w.cfg.Root, "open.txt")}})
		if w.reviewShown() {
			t.Log("the review is still shown beside the file")
		}
		if mid != nil {
			mid()
		}
		for range 30 {
			s.frame()
			time.Sleep(5 * time.Millisecond)
		}
		dhShow(t, s, ctl, wire.ShowRequest{Kind: wire.ShowReview})
		if !w.reviewShown() {
			t.Fatal("premise: the review not shown after the host's Show of it")
		}
	}
}

// dhShow is the host's Show, pumped with frames until it returns.
func dhShow(t *testing.T, s *surface, ctl *Control, r wire.ShowRequest) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), r)
		done <- err
	}()
	if err := s.pumpUntil(done); err != nil {
		t.Fatal(err)
	}
}

// dhNewerLands adds m09.go, a file no tab holds (as dnRig's c/c.go: no
// poll of a tab the review's read opened merges it later and asks one more
// reload), and asks the reload.
func dhNewerLands(t *testing.T, w *Workspace) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "m09.go"), []byte("package p\n\nfunc M09() int { return 9 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.reviewDirty.Store(true)
}

// dhInsideEdit makes an unsaved edit in name's tab inside an item's own
// lines: old replaced by neu.
func dhInsideEdit(t *testing.T, w *Workspace, name, old, neu string) {
	t.Helper()
	tb := w.tabs[name]
	if tb == nil {
		t.Fatalf("premise: %s not open", name)
	}
	bs := tb.doc.Buf.Snapshot()
	at := strings.Index(bs.Text().String(), old)
	if at < 0 {
		t.Fatalf("premise: no %q in %s", old, name)
	}
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: at, End: at + len(old), Text: neu})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// dhNoFalseTick presses the mark on title's first item of the document
// shown, whose tab holds the unsaved text inside: the premise is that the
// item's own window in the painted composite shows that text (the edit is
// in its lines, not beside them); a tick of it must never be given.
func dhNoFalseTick(t *testing.T, w *Workspace, s *surface, title, inside string) {
	t.Helper()
	tb := w.tabs[title]
	if tb == nil || !tb.doc.Modified() {
		t.Fatalf("premise: %s has no unsaved edit", title)
	}
	it := xfamr7ItemOf(t, w.rv.shown, title)
	in := false
	cur := w.ReviewComposite()
	snap := tb.doc.Buf.Snapshot()
	lines := strings.Split(snap.Text().String(), "\n")
	for i := 0; i < cur.Len(); i++ {
		ci := cur.Item(i)
		if ci.Kind != view.TextWindow || ci.Text == nil || ci.Text.Doc != tb.doc || ci.Text.Window == nil || cur.ItemOf(ci.ID) == nil || cur.ItemOf(ci.ID).Content != it.Content {
			continue
		}
		// The window's own lines, First to Last of the tab's text (its
		// blocks are removed lines, not the tab's).
		if win, ok := ci.Text.Window(snap); ok && !win.Hide {
			for l := max(win.First, 0); l <= win.Last && l < len(lines); l++ {
				if strings.Contains(lines[l], inside) {
					in = true
				}
			}
		}
	}
	if !in {
		t.Fatalf("premise: %s's item window does not show its unsaved edit %q", title, inside)
	}
	w.markItem(it)
	s.frame()
	if ticked(w, it.Content) {
		t.Errorf("FALSE TICK: %s ticked over an unsaved edit in its own lines, after coming back (msg %q)", title, w.Message())
	}
}

// OK during a newer reload's build, away before Dismiss's build ends:
// back, the newer document settles. gen/g.go's unsaved edit is in g0's
// lines (dnRig).
func TestDismissAwayNewerBuilding(t *testing.T) {
	for _, away := range dhAways {
		t.Run(away, func(t *testing.T) {
			w, s, id, doc1, doc2 := dnRig(t)
			dnOK(t, w, s, id, doc1)
			if !w.codeBuilding() {
				t.Fatal("premise: Dismiss's build ended in the press")
			}
			dhAway(t, w, s, away, nil)
			dnSettled(t, w, s, doc1)
			if w.rv.shown != doc2 {
				t.Errorf("settled on another document than the newer reload's")
			}
			dhNoFalseTick(t, w, s, "gen/g.go", "return 9")
		})
	}
}

// OK with no newer reload (m00.go, folded, edited inside its item's line,
// then unfolded during a sliced build), away before its build ends: back,
// it settles on the same document, whole, and m00.go is not ticked.
func TestDismissAwayNoNewer(t *testing.T) {
	for _, away := range dhAways {
		t.Run(away, func(t *testing.T) {
			w, s, _, doc2, id := dnL2Rig(t)
			dhInsideEdit(t, w, "m00.go", "return 2", "return 8")
			old := codeStep
			codeStep = 1
			defer func() { codeStep = old }()
			w.codeAction(s.h, 0, reviewcomp.ActClaim)
			w.openFileOf(xfamr7ItemOf(t, doc2, "m00.go").Content)
			w.codeAction(s.h, id, reviewcomp.ActDismiss)
			if !w.codeBuilding() {
				t.Fatal("premise: Dismiss's build ended in the press")
			}
			dhAway(t, w, s, away, nil)
			codeStep = old
			ppoSettle(t, w, s)
			if w.rv.shown != doc2 {
				t.Fatal("premise: another document loaded with no reload asked")
			}
			ppoSettledIsWhole(t, w, s)
			dhNoFalseTick(t, w, s, "m00.go", "return 8")
		})
	}
}

// OK with no newer reload, then a newer reload landing while away: back,
// the newer document settles, whole, and m00.go (edited inside its item's
// line) is not ticked.
func TestDismissAwayNewerLandsMidway(t *testing.T) {
	for _, away := range dhAways {
		t.Run(away, func(t *testing.T) {
			w, s, _, doc2, id := dnL2Rig(t)
			dhInsideEdit(t, w, "m00.go", "return 2", "return 8")
			old := codeStep
			codeStep = 1
			defer func() { codeStep = old }()
			w.openFileOf(xfamr7ItemOf(t, doc2, "m00.go").Content)
			w.codeAction(s.h, id, reviewcomp.ActDismiss)
			if !w.codeBuilding() {
				t.Fatal("premise: Dismiss's build ended in the press")
			}
			var mid func()
			if away == "hidden" {
				// no frame begins a load while hidden: begun now, it lands
				// while hidden and is taken in at the first frame back
				dhNewerLands(t, w)
				s.until("the newer load begun", func() bool { return w.rv.loading || w.rv.shown != doc2 })
				if w.rv.shown != doc2 {
					t.Fatal("premise: the load landed before the hide")
				}
			} else {
				mid = func() {
					dhNewerLands(t, w)
					s.until("the newer load landed", func() bool { return w.rv.shown != doc2 && !w.rv.loading })
				}
			}
			dhAway(t, w, s, away, mid)
			codeStep = old
			ppoSettle(t, w, s)
			if w.rv.shown == doc2 || w.rv.shown.Ledger == doc2.Ledger {
				t.Fatal("settled on L2: the reload that landed while away is not shown")
			}
			if !strings.Contains(ppoShape(w.ReviewComposite()), "M09") {
				t.Errorf("settled composite has no m09.go of the newer reload:\n%s", ppoShape(w.ReviewComposite()))
			}
			ppoSettledIsWhole(t, w, s)
			dhNoFalseTick(t, w, s, "m00.go", "return 8")
		})
	}
}
