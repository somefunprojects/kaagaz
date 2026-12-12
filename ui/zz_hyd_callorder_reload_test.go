package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// BIG: when a reload comes back torn (or coarse so refineCoarse keeps the
// previous document shown), ui/review.go updates w.rv.order from the unshown
// load before checking !res.torn && !w.refineCoarse(). Any declaration missing
// or collapsed in that transient unshown load is evicted from w.rv.order, so
// when the next fine load on the same base lands, those items jump to the end
// of the call order instead of keeping their places.
func TestZZHydCallOrderTornOrCoarseLoadDoesNotCorruptOrder(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a/aaa.go":       "package a\n\nfunc Zed() int { return 2 }\n",
		"cmd/main.go":    "package main\n\nimport \"x/srv\"\n\nfunc main() { srv.Handle(2) }\n",
		"srv/handler.go": "package srv\n\nfunc Handle(n int) { helper(n + 2) }\n",
		"srv/helper.go":  "package srv\n\nfunc helper(n int) int { return n * 2 }\n",
	}
	oldFiles := map[string]string{
		"a/aaa.go":       "package a\n\nfunc Zed() int { return 1 }\n",
		"cmd/main.go":    "package main\n\nimport \"x/srv\"\n\nfunc main() { srv.Handle(1) }\n",
		"srv/handler.go": "package srv\n\nfunc Handle(n int) { helper(n + 1) }\n",
		"srv/helper.go":  "package srv\n\nfunc helper(n int) int { return n * 1 }\n",
	}
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkCS := func(torn bool, dropHandler bool) *changeset.ChangeSet {
		var fcs []*changeset.FileChange
		for _, rel := range []string{"a/aaa.go", "cmd/main.go", "srv/handler.go", "srv/helper.go"} {
			if dropHandler && rel == "srv/handler.go" {
				continue
			}
			ob, nb := []byte(oldFiles[rel]), []byte(files[rel])
			res, _ := diffcore.Diff(context.Background(), bytetext.New(ob), bytetext.New(nb), diffcore.Options{})
			fcs = append(fcs, &changeset.FileChange{
				Status: changeset.Modified, OldPath: rel, NewPath: rel,
				Old:     changeset.Entry{Mode: changeset.ModeFile, Data: ob, Size: int64(len(ob))},
				New:     changeset.Entry{Mode: changeset.ModeFile, Data: nb, Size: int64(len(nb))},
				Changes: []changeset.Change{{Kind: changeset.KindHunk, Path: rel, Hunks: res.Hunks}},
			})
		}
		return &changeset.ChangeSet{
			Dir:   dir,
			Torn:  torn,
			Base:  changeset.Rev{Spec: "HEAD", ID: "0000000000000000000000000000000000000001", Tree: "0000000000000000000000000000000000000001", Source: changeset.SourceRepository},
			Files: fcs,
		}
	}

	var loadN atomic.Int32
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	w, err := New(Config{
		Root: dir, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			n := loadN.Add(1)
			if n == 2 {
				// Simulate a torn reload where srv/handler.go was transiently omitted.
				return mkCS(true, true), nil, nil
			}
			return mkCS(false, false), nil, nil
		},
	}, "cmd/main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	s := newSurface(t, w)
	s.settle()
	w.Run(s.h, CmdReviewPane)
	s.until("initial review of 4 items", func() bool {
		return !w.Busy() && len(w.ReviewItems()) == 4 && w.rv.order != nil
	})
	wantOrder := slices.Clone(w.rv.order.keys)

	// Trigger a reload: load 2 returns torn (unshown) without srv/handler.go,
	// then torn retry (load 3) returns the fine 4-item review on the same base.
	w.Run(s.h, CmdReviewReload)
	s.until("reload settled after torn retry", func() bool {
		return loadN.Load() >= 3 && !w.Busy() && len(w.ReviewItems()) == 4
	})
	if !slices.Equal(w.rv.order.keys, wantOrder) {
		t.Fatalf("transient torn reload corrupted call order:\ngot:  %q\nwant: %q", w.rv.order.keys, wantOrder)
	}
}

// BIG: when the reader steps in call order to an item (func Handle, 2/4),
// and an agent edits that declaration (keeping its name and OrderKey) and the
// review reloads, reviewcomp keys ItemID by ContentID so view.List drops the
// caret (w.caretItem() == nil), and the next alt-F6 jumps back to 1/4 (func main)
// instead of continuing from Handle to 3/4 (func helper).
func TestZZHydCallOrderCaretLostWhenFocusedItemEdited(t *testing.T) {
	r := newCallRig(t)
	r.wantSteps(CmdCallNext,
		"func main | call order 1/4",
		"func Handle | call order 2/4",
	)
	// Agent edits func Handle itself (same declaration name, new body).
	edited := callFiles(2, false)
	edited["srv/handler.go"] = "package srv\n\nfunc Handle(n int) { helper(n + 99) }\n"
	r.write(edited)
	r.w.Run(r.s.h, CmdReviewReload)
	r.waitItems(4)

	decl, note := r.step(CmdCallNext)
	if decl != "func helper" || note != "call order 3/4" {
		t.Fatalf("after editing focused item and reloading, next step got %q | %q; want %q | %q (caret lost and walk restarted at 1/4)",
			decl, note, "func helper", "call order 3/4")
	}
}

// SMALL: an item in the review with no TextWindow (e.g. a newly added empty Go
// file) is included in callHeads() / N, yet stepHeads silently skips it without
// landing on its head, making it unreachable and reporting "No more items in
// call order" before visiting item N/N.
func TestZZHydCallOrderEmptyAddedFileSkippedInWalk(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base := map[string]string{
		"cmd/main.go":    "package main\n\nimport \"x/srv\"\n\nfunc main() { srv.Handle(1) }\n",
		"srv/handler.go": "package srv\n\nfunc Handle(n int) { _ = n }\n",
	}
	if _, err := NewScratchWorkspace(root, base); err != nil {
		t.Fatal(err)
	}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "cmd/main.go", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r := &callRig{foldRig: foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}, root: root}
	r.s.settle()
	r.write(map[string]string{
		"cmd/main.go":    "package main\n\nimport \"x/srv\"\n\nfunc main() { srv.Handle(2) }\n",
		"srv/handler.go": "package srv\n\nfunc Handle(n int) { _ = n + 1 }\n",
		"zempty.go":      "",
	})
	r.w.Run(r.s.h, CmdReviewPane)
	r.w.Run(r.s.h, CmdReviewReload)
	r.waitItems(3)

	r.wantSteps(CmdCallNext,
		"func main | call order 1/3",
		"func Handle | call order 2/3",
	)
	// Item 3/3 (zempty.go) is in callHeads (len 3), so step 3 should land on it
	// (or not count it in N), not report "No more items in call order".
	r.w.Run(r.s.h, CmdCallNext)
	r.frames()
	if got := r.w.Message(); got != "call order 3/3" {
		t.Fatalf("step 3/3 onto empty added file got %q, want %q", got, "call order 3/3")
	}
}
