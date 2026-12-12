package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

func makeTwoFileCS(dir, baseID string, oldA, newA, oldB, newB []byte) *changeset.ChangeSet {
	buildFile := func(rel string, oldBytes, newBytes []byte) *changeset.FileChange {
		res, _ := diffcore.Diff(context.Background(), bytetext.New(oldBytes), bytetext.New(newBytes), diffcore.Options{})
		return &changeset.FileChange{
			Status:  changeset.Modified,
			OldPath: rel,
			NewPath: rel,
			Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldBytes, Size: int64(len(oldBytes))},
			New:     changeset.Entry{Mode: changeset.ModeFile, Data: newBytes, Size: int64(len(newBytes))},
			Changes: []changeset.Change{{Kind: changeset.KindHunk, Path: rel, Hunks: res.Hunks}},
		}
	}
	return &changeset.ChangeSet{
		Dir:  dir,
		Base: changeset.Rev{Spec: "HEAD", ID: baseID, Tree: baseID, Source: changeset.SourceRepository},
		Files: []*changeset.FileChange{
			buildFile("a.go", oldA, newA),
			buildFile("b.go", oldB, newB),
		},
	}
}

// BIG: attachBasePath sets w.baseDoc = doc when w.baseDoc != doc, which
// causes attachBases(doc) on review reopen to return early (doc == w.baseDoc)
// without re-attaching existing base comments on other files to the new
// document's base text and Scope (violating R84 base comment accuracy).
func TestZZRevPerfAttachBasePathDoesNotSkipExistingBaseCommentsOnReload(t *testing.T) {
	dir := t.TempDir()
	newA := []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n")
	newB := []byte("package p\n\nfunc B() int {\n\treturn 20\n}\n")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), newA, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.go"), newB, 0o644); err != nil {
		t.Fatal(err)
	}

	oldA1 := []byte("package p\n\nfunc A() int {\n\treturn 1\n}\n")
	oldA2 := []byte("package p\n\nfunc A() int {\n\treturn 999\n}\n")
	oldB := []byte("package p\n\nfunc B() int {\n\treturn 10\n}\n")

	cs1 := makeTwoFileCS(dir, "0000000000000000000000000000000000000001", oldA1, newA, oldB, newB)
	cs2 := makeTwoFileCS(dir, "0000000000000000000000000000000000000002", oldA2, newA, oldB, newB)

	var loadN atomic.Int32
	gate := make(chan struct{})
	load2Started := make(chan struct{}, 1)

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })

	w, err := New(Config{
		Root:  dir,
		Base:  "HEAD",
		Book:  book,
		Marks: reviewdoc.NewMemStore(),
		Port:  fake.New(),
		ReviewLoad: func(ctx context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			n := loadN.Add(1)
			if n == 1 {
				return cs1, nil, nil
			}
			select {
			case load2Started <- struct{}{}:
			default:
			}
			select {
			case <-gate:
				return cs2, nil, nil
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		},
		Strict: true,
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	s := newSurface(t, w)
	s.settle()
	if w.rv.shown == nil {
		t.Fatal("initial review did not load")
	}
	scope1 := w.rv.shown.Scope

	// Add a base comment on a.go against doc1 so a.go is attached in Book.
	startA := strings.Index(string(oldA1), "\treturn 1\n")
	endA := startA + len("\treturn 1\n")
	cA, err := book.AddBase("a.go", comments.BaseSelection{
		Base:  scope1,
		Label: w.rv.shown.BaseLabel(),
		Text:  string(oldA1),
		Start: startA,
		End:   endA,
		Quote: "\treturn 1\n",
	}, "check a.go removed line", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	w.BookChanged()
	s.frame()
	vA, ok := w.baseView(cA.ID)
	if !ok || vA.Status != comments.Current || vA.NowBase != scope1 {
		t.Fatalf("setup: expected cA Current on %q, got ok=%v status=%v nowBase=%q", scope1, ok, vA.Status, vA.NowBase)
	}

	// Start reload to doc2, then close the review tab while reload is in flight.
	w.Run(s.h, CmdReviewReload)
	s.frame()
	select {
	case <-load2Started:
	case <-time.After(2 * time.Second):
		t.Fatal("reload did not start")
	}
	rvTab := w.reviewTab()
	if rvTab == nil {
		t.Fatal("expected review tab open before closing")
	}
	w.closeReviewNow(s.h, w.whereIs(rvTab), rvTab)

	// Let doc2 finish loading while review tab is closed.
	close(gate)
	deadline := time.Now().Add(3 * time.Second)
	for w.rv.shown.Scope == scope1 && time.Now().Before(deadline) {
		s.frame()
		time.Sleep(2 * time.Millisecond)
	}
	if w.rv.shown.Scope == scope1 {
		t.Fatal("doc2 did not become rv.shown")
	}
	scope2 := w.rv.shown.Scope

	// Add an unchecked base comment on b.go while review tab is closed.
	// Painting the tray calls baseList() -> attachBasePath("b.go").
	startB := strings.Index(string(oldB), "\treturn 10\n")
	endB := startB + len("\treturn 10\n")
	if _, err := book.AddBase("b.go", comments.BaseSelection{
		Base:  scope2,
		Label: w.rv.shown.BaseLabel(),
		Text:  string(oldB),
		Start: startB,
		End:   endB,
		Quote: "\treturn 10\n",
	}, "check b.go removed line", comments.Human); err != nil {
		t.Fatal(err)
	}
	w.BookChanged()
	s.frame()

	// Reopen the review tab: attachBases(doc2) must re-attach a.go against doc2.
	w.toReview(s.h)
	s.frame()
	s.settle()

	vA2, ok := w.baseView(cA.ID)
	if !ok {
		t.Fatal("cA missing after reopen")
	}
	if vA2.NowBase != scope2 {
		t.Fatalf("after reopen, cA.NowBase = %q, want %q (attachBases skipped a.go because attachBasePath set baseDoc=doc2)", vA2.NowBase, scope2)
	}
	if vA2.Status != comments.Orphaned {
		t.Fatalf("after reopen against oldA2, cA.Status = %v, want Orphaned", vA2.Status)
	}
}
