package ui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// BIG: In remote workspaces (Config.Remote == true, w.ids == nil), nameChange
// returns nil (res.names == nil). poll() guards storing res.byName behind
// `if res.ledger != nil && res.names != nil`, so w.rv.byName is never populated.
// hiddenSectionOf therefore always returns (0, false), and opening a comment on
// removed lines of a hidden file fails to show its section and falsely reports
// "(no longer removed)".
func TestZZNeonHideRemoteBaseCommentOpensSection(t *testing.T) {
	root := t.TempDir()
	oldTest := "package a\n\nfunc h() int {\n\tx := 1\n\treturn x\n}\n"
	newTest := "package a\n\nfunc h() int {\n\treturn 1\n}\n"
	oldCode := "package a\n\nfunc One() int {\n\treturn 1\n}\n"
	newCode := "package a\n\nfunc One() int {\n\treturn 2\n}\n"

	mkFC := func(rel, oldSrc, newSrc string) *changeset.FileChange {
		oldB, newB := []byte(oldSrc), []byte(newSrc)
		res, _ := diffcore.Diff(context.Background(), bytetext.New(oldB), bytetext.New(newB), diffcore.Options{})
		return &changeset.FileChange{
			Status:  changeset.Modified,
			OldPath: rel,
			NewPath: rel,
			Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldB, Size: int64(len(oldB))},
			New:     changeset.Entry{Mode: changeset.ModeFile, Data: newB, Size: int64(len(newB))},
			Changes: []changeset.Change{{Kind: changeset.KindHunk, Path: rel, Hunks: res.Hunks}},
		}
	}
	cs := &changeset.ChangeSet{
		Dir:    root,
		Base:   changeset.Rev{Spec: "HEAD", ID: "0123456789abcdef0123456789abcdef01234567", Tree: "fedcba9876543210fedcba9876543210fedcba98", Source: changeset.SourceRepository},
		Target: changeset.Rev{Spec: "worktree"},
		Files:  []*changeset.FileChange{mkFC("a/a.go", oldCode, newCode), mkFC("a/a_test.go", oldTest, newTest)},
	}
	store := newMemStore(map[string]string{
		filepath.Join(root, "a/a.go"):      newCode,
		filepath.Join(root, "a/a_test.go"): newTest,
	})
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()

	w, err := New(Config{
		Root:   root,
		Base:   "HEAD",
		Remote: true,
		Store:  store,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle}),
		Strict: true,
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return cs, nil, nil
		},
	}, "a/a.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if w.ids != nil {
		t.Fatal("premise: expected w.ids == nil in remote mode")
	}
	s := newSurface(t, w)
	d := s.driver()
	w.Run(s.h, CmdReviewPane)
	s.until("remote review built", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && len(w.rv.shown.Items) == 2 && w.rv.code.doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}

	at, ok := w.CodeRemovedPoint("x := 1")
	if !ok {
		t.Fatalf("premise: no removed row in remote review\n%s", dump(w))
	}
	d.Click(at, 1)
	d.Type("check removed line")
	d.Key(port.KeyEnter, 0)
	s.frame()

	vs := book.ListBase("")
	if len(vs) != 1 {
		t.Fatalf("premise: expected 1 base comment, got %d", len(vs))
	}

	// Hide Tests, then open the comment from the tray.
	w.Run(s.h, CmdHideTests)
	s.until("tests hidden", func() bool {
		return !w.codeBuilding() && w.rv.code.hide == w.rv.hide
	})
	s.frame()
	if _, ok := w.ReviewComposite().BaseHome(vs[0].Path, vs[0].Start); ok {
		t.Fatal("premise: hidden test's removed row should not be in composite")
	}

	w.jumpToComment(s.h, vs[0].ID)
	s.until("section shown after jump", func() bool { return !w.codeBuilding() })
	s.frame()

	if w.rv.hide.Has(reviewdoc.SectionTests) {
		t.Fatalf("opening base comment in remote workspace did not show hidden Tests section (msg=%q)", w.Message())
	}
	if _, ok := w.ReviewComposite().BaseHome(vs[0].Path, vs[0].Start); !ok || !w.box.open[vs[0].ID] {
		t.Fatalf("after opening comment: BaseHome=%v boxOpen=%v msg=%q", ok, w.box.open[vs[0].ID], w.Message())
	}
}

// BIG: Clicking a long (truncated, row.cut == true) removed-line comment in the
// tray while its section is hidden and the composite rebuild spans more than
// one frame hijacks focus into openStray on the file pane instead of waiting
// for the section to build and jumping to the comment in the review pane.
// In addition, the tray mislabels the hidden removed-line comment "base line"
// (the "no longer removed" label) instead of "removed".
func TestZZNeonHideTrayClickLongBaseCommentOpensStrayComposer(t *testing.T) {
	l, s, d := hsSurface(t, 2)
	defer l.Close()
	w := l.W

	at, ok := w.CodeRemovedPoint("x := 1")
	if !ok {
		t.Fatalf("premise: no removed row\n%s", dump(w))
	}
	longBody := strings.Repeat("please double check why this removed line was dropped; ", 6)
	d.Click(at, 1)
	d.Type(longBody)
	d.Key(port.KeyEnter, 0)
	s.frame()

	vs := l.Book.ListBase("")
	if len(vs) != 1 {
		t.Fatalf("premise: expected 1 base comment, got %d", len(vs))
	}

	w.Run(s.h, CmdHideTests)
	hsSettle(t, w, s, "tests hidden")
	s.frame()

	if len(w.lay.rows) != 1 || !w.lay.rows[0].cut {
		t.Fatalf("premise: expected 1 cut tray row, got %+v", w.lay.rows)
	}
	trayRowRect := w.lay.rows[0].r
	clickPt := port.Point{X: (trayRowRect.Min.X + trayRowRect.Max.X) / 2, Y: (trayRowRect.Min.Y + trayRowRect.Max.Y) / 2}

	// Force the rebuild triggered by showing Tests to span more than one frame
	// (as any medium/large review does under codeStep).
	savedStep := codeStep
	codeStep = 64
	defer func() { codeStep = savedStep }()

	d.Click(clickPt, 1)
	if w.Composing() {
		t.Fatalf("clicking a long removed-line comment of a hidden section opened a stray composer on the file pane (focus=%q)", w.Focus())
	}
	hsSettle(t, w, s, "tests shown after tray click")
	if w.Composing() {
		t.Fatalf("stray composer stayed open after Tests section built (focus=%q)", w.Focus())
	}
	if _, ok := w.ReviewComposite().BaseHome(vs[0].Path, vs[0].Start); !ok || !w.box.open[vs[0].ID] {
		t.Fatalf("comment not opened in review after tray click: BaseHome=%v boxOpen=%v", ok, w.box.open[vs[0].ID])
	}
}
