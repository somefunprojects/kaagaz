package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/view"
)

func xfamBodyA(v0, v2 int) string {
	return "package m\n\n" +
		gfunc("F00000", 8, v0, "m/a.go") +
		gfunc("F00001", 8, 0, "m/a.go") +
		gfunc("F00002", 8, v2, "m/a.go")
}

func xfamFileChange(rel, oldText, newText string) *changeset.FileChange {
	ob, nb := []byte(oldText), []byte(newText)
	res, _ := diffcore.Diff(context.Background(), bytetext.New(ob), bytetext.New(nb), diffcore.Options{})
	changes := make([]changeset.Change, len(res.Hunks))
	for i := range res.Hunks {
		changes[i] = changeset.Change{Kind: changeset.KindHunk, Path: rel, Hunks: res.Hunks[i : i+1 : i+1]}
	}
	return &changeset.FileChange{
		Status: changeset.Modified, OldPath: rel, NewPath: rel,
		Old:     changeset.Entry{Mode: changeset.ModeFile, Data: ob, Size: int64(len(ob))},
		New:     changeset.Entry{Mode: changeset.ModeFile, Data: nb, Size: int64(len(nb))},
		Changes: changes,
	}
}

func xfamTornA() *changeset.FileChange {
	return &changeset.FileChange{
		Status:  changeset.Unreadable,
		NewPath: "m/a.go",
		Changes: []changeset.Change{{Kind: changeset.KindUnreadable, Path: "m/a.go", Detail: "changed during scan"}},
	}
}

func xfamCS(dir, baseSpec, baseID string, torn bool, fcs ...*changeset.FileChange) *changeset.ChangeSet {
	return &changeset.ChangeSet{
		Dir:   dir,
		Torn:  torn,
		Base:  changeset.Rev{Spec: baseSpec, ID: baseID, Tree: baseID, Source: changeset.SourceRepository},
		Files: fcs,
	}
}

type xfamRig struct {
	w     *Workspace
	s     *surface
	dir   string
	oldA  string
	peers []*changeset.FileChange
	loadN *atomic.Int32
}

func newXfamRig(t *testing.T, base string, loadFn func(ctx context.Context, n int32, reqBase, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error)) *xfamRig {
	t.Helper()
	dir := t.TempDir()
	oldA := xfamBodyA(0, 0)
	writeF := func(rel, body string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeF("m/a.go", xfamBodyA(1, 1))
	var peers []*changeset.FileChange
	for _, pref := range []string{"aa", "zz"} {
		for i := 0; i < 10; i++ {
			pkg := fmt.Sprintf("%s%02d", pref, i)
			rel := pkg + "/f.go"
			oldB := fmt.Sprintf("package %s\n\n", pkg) + gfunc("G00000", 8, 0, rel)
			newB := fmt.Sprintf("package %s\n\n", pkg) + gfunc("G00000", 8, 1, rel)
			writeF(rel, newB)
			peers = append(peers, xfamFileChange(rel, oldB, newB))
		}
	}
	var loadN atomic.Int32
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	w, err := New(Config{
		Root: dir, Base: base, Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(ctx context.Context, reqBase string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			n := loadN.Add(1)
			cs, err := loadFn(ctx, n, reqBase, dir, oldA, peers)
			return cs, nil, err
		},
	}, "aa00/f.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	s := newSurface(t, w)
	s.settle()
	w.Run(s.h, CmdReviewPane)
	return &xfamRig{w: w, s: s, dir: dir, oldA: oldA, peers: peers, loadN: &loadN}
}

func xfamRest(w *Workspace) bool {
	return !w.Busy() && !w.rv.loading && !w.rv.again && !w.codeBuilding() && w.rv.shown != nil
}

func xfamItemIdx(t *testing.T, w *Workspace, c reviewdoc.ContentID) int {
	t.Helper()
	hd, ok := w.ReviewComposite().Head(c)
	if !ok {
		t.Fatalf("no head for %v", c)
	}
	for i, h := range w.codeHeads() {
		if h == hd {
			return i + 1
		}
	}
	t.Fatalf("head of %v not in codeHeads", c)
	return 0
}

func xfamLastItemIn(t *testing.T, w *Workspace, path string) reviewdoc.ContentID {
	t.Helper()
	var c reviewdoc.ContentID
	found := false
	for _, it := range w.rv.shown.Items {
		if it.NewPath == path {
			c, found = it.Content, true
		}
	}
	if !found {
		t.Fatalf("premise: no item of %s", path)
	}
	return c
}

func xfamGhostTexts(w *Workspace) []string {
	snap := w.ReviewComposite()
	var out []string
	for i := 0; i < snap.Len(); i++ {
		hd := snap.Item(i).Head
		if hd == nil {
			continue
		}
		for _, c := range hd.Cells {
			if c.Role == view.CellMark && c.Mark == view.MarkChanged {
				var parts []string
				for _, tc := range hd.Cells {
					if tc.Text != "" {
						parts = append(parts, tc.Text)
					}
				}
				out = append(out, strings.Join(parts, " | "))
				break
			}
		}
	}
	return out
}

// BIG (piece's own): held := res.torn && w.rv.again && w.rv.shown != nil
// conflates w.rv.again with the 5-retry torn cap. When an agent writes to a
// file continuously and the host calls CheckDisk during each review load
// (setting w.rv.again = true), every torn load past the cap of 5 is still held
// out of the pane forever: other files' updates are hidden and Coverage never
// shows "read while files were changing".
func TestZZXfamCheckDiskPastTornCapStaysStaleForever(t *testing.T) {
	const totalTorn = 8 // well past the 5-retry cap
	entered := make([]chan struct{}, totalTorn+2)
	release := make([]chan struct{}, totalTorn+2)
	var once [totalTorn + 2]sync.Once
	for i := range entered {
		entered[i] = make(chan struct{})
		release[i] = make(chan struct{})
	}

	const baseID = "0000000000000000000000000000000000000001"
	r := newXfamRig(t, "HEAD", func(ctx context.Context, n int32, _, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		if n == 1 {
			out := append([]*changeset.FileChange{}, peers[:10]...)
			out = append(out, xfamFileChange("m/a.go", oldA, xfamBodyA(1, 1)))
			out = append(out, peers[10:]...)
			return xfamCS(dir, "HEAD", baseID, false, out...), nil
		}
		if int(n) < len(entered) {
			close(entered[n])
			select {
			case <-release[n]:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		// Load 2..N: m/a.go is torn, while zz00/f.go has a real new edit (variant 2).
		out := append([]*changeset.FileChange{}, peers[:10]...)
		out = append(out, xfamTornA())
		for i, p := range peers[10:] {
			if i == 0 {
				oldB := "package zz00\n\n" + gfunc("G00000", 8, 0, "zz00/f.go")
				newB := "package zz00\n\n" + gfunc("G00000", 8, 2, "zz00/f.go")
				out = append(out, xfamFileChange("zz00/f.go", oldB, newB))
			} else {
				out = append(out, p)
			}
		}
		return xfamCS(dir, "HEAD", baseID, true, out...), nil
	})
	for i := range release {
		idx := i
		t.Cleanup(func() { once[idx].Do(func() { close(release[idx]) }) })
	}

	r.s.until("load 1 clean", func() bool { return r.loadN.Load() >= 1 && xfamRest(r.w) })
	r.s.settle()
	zzBefore := xfamLastItemIn(t, r.w, "zz00/f.go")

	// Start load 2.
	r.w.reviewDirty.Store(true)
	for k := 2; k <= totalTorn; k++ {
		r.s.until(fmt.Sprintf("load %d entered", k), func() bool {
			select {
			case <-entered[k]:
				return true
			default:
				return false
			}
		})
		// While load k is running (as when an agent writes continuously), the host
		// notifies CheckDisk for m/a.go, setting w.rv.again = true.
		r.w.CheckDisk(filepath.Join(r.dir, "m/a.go"))
		r.s.until(fmt.Sprintf("CheckDisk set again on load %d", k), func() bool {
			return r.w.rv.again
		})
		once[k].Do(func() { close(release[k]) })
		// Pump frames until load k has been processed by poll.
		r.s.until(fmt.Sprintf("load %d landed", k), func() bool {
			return r.w.rv.loads >= k
		})
	}

	// Past the 5-retry torn cap, the pane must have let a torn load in, showing
	// the torn warning and the updated zz00/f.go change instead of staying frozen
	// on load 1 forever.
	if !r.w.rv.shown.Progress().Torn {
		cov, _ := r.w.Coverage()
		t.Errorf("after %d torn loads in a row with CheckDisk, pane is still frozen on load 1 (torn=%d, cov=%q)",
			r.w.rv.loads-1, r.w.rv.torn, cov)
	}
	if zzAfter := xfamLastItemIn(t, r.w, "zz00/f.go"); zzAfter == zzBefore {
		t.Errorf("after %d torn loads, zz00/f.go change is still hidden behind stale load 1", r.w.rv.loads-1)
	}
	if cov, _ := r.w.Coverage(); !strings.Contains(cov, tornWords) {
		t.Errorf("after %d torn loads, Coverage has no torn sign: %q", r.w.rv.loads-1, cov)
	}
}

// SMALL (piece's own): when a ghost g1 stands for item C1 (from a 0-byte read)
// and the reader moves onto a live edited version C2 at the same place, an
// in-place revert C2 -> C1 triggers backGhosts BEFORE leaveGhost: backGhosts
// overwrites C1's in-place slot (inherited from C2) with g1's slot, so
// leaveGhost thinks C2's slot vanished and creates a bogus "moved to code"
// ghost g2 for C2, stranding the reader on g2 and blocking patching.
func TestZZXfamBackGhostStealsInPlaceEditSlot(t *testing.T) {
	const baseID = "0000000000000000000000000000000000000001"
	r := newXfamRig(t, "HEAD", func(_ context.Context, n int32, _, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		var a *changeset.FileChange
		switch n {
		case 1:
			a = xfamFileChange("m/a.go", oldA, xfamBodyA(1, 1))
		case 2:
			// 0-byte read mid-write: F00002 vanishes -> ghost g1 created for C1.
			a = xfamFileChange("m/a.go", oldA, "")
		case 3:
			// File returns with F00002 edited to v2 (C2): g1 stays, live C2 gets a new slot.
			a = xfamFileChange("m/a.go", oldA, xfamBodyA(1, 2))
		default:
			// In-place revert back to F00002 v1 (exact C1).
			a = xfamFileChange("m/a.go", oldA, xfamBodyA(1, 1))
		}
		out := append([]*changeset.FileChange{}, peers[:10]...)
		out = append(out, a)
		out = append(out, peers[10:]...)
		return xfamCS(dir, "HEAD", baseID, false, out...), nil
	})

	// Load 1: put reader on F00002 v1 (C1).
	r.s.until("load 1", func() bool { return r.loadN.Load() >= 1 && xfamRest(r.w) })
	r.s.settle()
	c1 := xfamLastItemIn(t, r.w, "m/a.go")
	if err := r.w.CodeReveal(xfamItemIdx(t, r.w, c1)); err != nil {
		t.Fatal(err)
	}
	r.s.settle()

	// Load 2: 0-byte read leaves ghost g1 for C1.
	r.w.reviewDirty.Store(true)
	r.s.until("load 2", func() bool { return r.loadN.Load() >= 2 && xfamRest(r.w) })
	r.s.settle()
	if len(xfamGhostTexts(r.w)) == 0 {
		t.Fatal("premise: expected ghost g1 after 0-byte read")
	}

	// Load 3: F00002 returns as v2 (C2). Move reader onto live item C2.
	r.w.reviewDirty.Store(true)
	r.s.until("load 3", func() bool { return r.loadN.Load() >= 3 && xfamRest(r.w) })
	r.s.settle()
	c2 := xfamLastItemIn(t, r.w, "m/a.go")
	if c2 == c1 {
		t.Fatal("premise: C2 should differ from C1")
	}
	if err := r.w.CodeReveal(xfamItemIdx(t, r.w, c2)); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	if rr, ok := r.w.ReviewList().ReaderRow(); !ok || r.w.ReviewComposite().ItemOf(rr) == nil || r.w.ReviewComposite().ItemOf(rr).Content != c2 {
		t.Fatalf("premise: reader should be on live C2, got ok=%v it=%v", ok, r.w.ReviewComposite().ItemOf(rr))
	}

	// Load 4: C2 reverts in place to C1. An in-place edit at the same place must
	// keep the reader on live C1 rather than stranding the reader on a new ghost
	// created for C2 because backGhosts stole C1's in-place slot.
	r.w.reviewDirty.Store(true)
	r.s.until("load 4", func() bool { return r.loadN.Load() >= 4 && xfamRest(r.w) })
	r.s.settle()

	rr, ok := r.w.ReviewList().ReaderRow()
	gotIt := r.w.ReviewComposite().ItemOf(rr)
	if !ok || gotIt == nil || gotIt.Content != c1 {
		t.Errorf("after in-place revert C2 -> C1, reader stranded off live C1 onto a new ghost for C2 (ok=%v, item=%v, ghosts=%v)",
			ok, gotIt, xfamGhostTexts(r.w))
	}
}

// BIG (editor's own): CmdReviewReload (cmd-R) does not reset w.rv.torn. After
// hitting the 5-retry torn cap, an explicit cmd-R that hits a single transient
// torn read performs 0 retries and leaves the pane stuck on the torn view
// forever even though the tree is now clean.
func TestZZXfamCmdRAfterTornCapGetsNoRetries(t *testing.T) {
	const baseID = "0000000000000000000000000000000000000001"
	r := newXfamRig(t, "HEAD", func(_ context.Context, n int32, _, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		var a *changeset.FileChange
		torn := false
		switch {
		case n == 1:
			a = xfamFileChange("m/a.go", oldA, xfamBodyA(1, 1))
		case n >= 2 && n <= 7:
			// 6 torn loads exhaust the 5-retry cap; load 7 lands torn.
			a, torn = xfamTornA(), true
		case n == 8:
			// Explicit cmd-R hits one transient torn read.
			a, torn = xfamTornA(), true
		default:
			// Retry 1 for cmd-R would succeed cleanly.
			a = xfamFileChange("m/a.go", oldA, xfamBodyA(2, 1))
		}
		out := append([]*changeset.FileChange{}, peers[:10]...)
		out = append(out, a)
		out = append(out, peers[10:]...)
		return xfamCS(dir, "HEAD", baseID, torn, out...), nil
	})

	r.s.until("load 1", func() bool { return r.loadN.Load() >= 1 && xfamRest(r.w) })
	r.s.settle()

	// Exhaust the 5 torn retries (loads 2..7).
	r.w.reviewDirty.Store(true)
	r.s.until("torn cap reached", func() bool { return r.loadN.Load() >= 7 && xfamRest(r.w) })
	r.s.settle()
	if !r.w.rv.shown.Progress().Torn {
		t.Fatal("premise: expected load 7 to land torn after 5 retries")
	}

	// User explicitly presses cmd-R; load 8 is transiently torn, load 9 is clean.
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("cmd-R settled", func() bool { return r.loadN.Load() >= 8 && xfamRest(r.w) })
	r.s.settle()

	if r.w.rv.shown.Progress().Torn || r.loadN.Load() < 9 {
		t.Errorf("cmd-R after torn cap got 0 retries and stayed stuck torn (loads=%d, torn=%d)",
			r.loadN.Load(), r.w.rv.torn)
	}
}

// BIG (editor's own): UseHeadAsBase (base change after ErrBaseMissing) does not
// reset w.rv.torn. If the previous base hit 5 torn loads and then failed with
// ErrBaseMissing, switching to HEAD gets 0 torn retries and stays stuck on a
// transient torn read forever.
func TestZZXfamUseHeadAsBaseAfterTornCapGetsNoRetries(t *testing.T) {
	const oldBase = "1111111111111111111111111111111111111111"
	const headBase = "2222222222222222222222222222222222222222"
	r := newXfamRig(t, oldBase, func(_ context.Context, n int32, reqBase, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		switch {
		case n == 1:
			out := append([]*changeset.FileChange{}, peers[:10]...)
			out = append(out, xfamFileChange("m/a.go", oldA, xfamBodyA(1, 1)))
			out = append(out, peers[10:]...)
			return xfamCS(dir, oldBase, oldBase, false, out...), nil
		case n >= 2 && n <= 6:
			// 5 torn retries raise w.rv.torn to 5.
			out := append([]*changeset.FileChange{}, peers[:10]...)
			out = append(out, xfamTornA())
			out = append(out, peers[10:]...)
			return xfamCS(dir, oldBase, oldBase, true, out...), nil
		case n == 7:
			// Base commit disappears (ErrBaseMissing); w.rv.torn stays 5.
			return nil, changeset.ErrBaseMissing
		case n == 8:
			// First load on HEAD after UseHeadAsBase hits one transient torn read.
			out := append([]*changeset.FileChange{}, peers[:10]...)
			out = append(out, xfamTornA())
			out = append(out, peers[10:]...)
			return xfamCS(dir, reqBase, headBase, true, out...), nil
		default:
			// Retry 1 on HEAD would succeed cleanly.
			out := append([]*changeset.FileChange{}, peers[:10]...)
			out = append(out, xfamFileChange("m/a.go", oldA, xfamBodyA(2, 1)))
			out = append(out, peers[10:]...)
			return xfamCS(dir, reqBase, headBase, false, out...), nil
		}
	})

	r.s.until("load 1", func() bool { return r.loadN.Load() >= 1 && xfamRest(r.w) })
	r.s.settle()

	r.w.reviewDirty.Store(true)
	r.s.until("base gone", func() bool { return r.loadN.Load() >= 7 && xfamRest(r.w) })
	r.s.settle()
	if r.w.rv.baseGone == "" {
		t.Fatal("premise: expected baseGone after ErrBaseMissing")
	}

	r.w.UseHeadAsBase(r.s.h)
	r.s.until("HEAD load settled", func() bool { return r.loadN.Load() >= 8 && xfamRest(r.w) })
	r.s.settle()

	if r.w.rv.shown.Progress().Torn || r.loadN.Load() < 9 {
		t.Errorf("UseHeadAsBase after torn cap got 0 retries and stayed stuck torn (loads=%d, torn=%d)",
			r.loadN.Load(), r.w.rv.torn)
	}
}

// SMALL (editor's own): switching to a new base (UseHeadAsBase) does not clear
// ghosts from the old base; a ghost whose neighbours still exist in the new
// base's review survives the base change and keeps blocking patching.
func TestZZXfamBaseChangeLeavesOldBaseGhost(t *testing.T) {
	const oldBase = "1111111111111111111111111111111111111111"
	const headBase = "2222222222222222222222222222222222222222"
	r := newXfamRig(t, oldBase, func(_ context.Context, n int32, reqBase, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		switch n {
		case 1:
			out := append([]*changeset.FileChange{}, peers[:10]...)
			out = append(out, xfamFileChange("m/a.go", oldA, xfamBodyA(1, 1)))
			out = append(out, peers[10:]...)
			return xfamCS(dir, oldBase, oldBase, false, out...), nil
		case 2:
			// m/a.go vanishes -> ghost created on oldBase.
			out := append([]*changeset.FileChange{}, peers[:10]...)
			out = append(out, xfamFileChange("m/a.go", oldA, ""))
			out = append(out, peers[10:]...)
			return xfamCS(dir, oldBase, oldBase, false, out...), nil
		case 3:
			return nil, changeset.ErrBaseMissing
		default:
			// New base HEAD: m/a.go is clean against HEAD (not in review), peers still changed.
			return xfamCS(dir, reqBase, headBase, false, peers...), nil
		}
	})

	r.s.until("load 1", func() bool { return r.loadN.Load() >= 1 && xfamRest(r.w) })
	r.s.settle()
	c1 := xfamLastItemIn(t, r.w, "m/a.go")
	if err := r.w.CodeReveal(xfamItemIdx(t, r.w, c1)); err != nil {
		t.Fatal(err)
	}
	r.s.settle()

	r.w.reviewDirty.Store(true)
	r.s.until("load 2 ghost", func() bool { return r.loadN.Load() >= 2 && xfamRest(r.w) })
	r.s.settle()
	if len(xfamGhostTexts(r.w)) == 0 {
		t.Fatal("premise: expected ghost after load 2")
	}

	r.w.reviewDirty.Store(true)
	r.s.until("load 3 baseGone", func() bool { return r.loadN.Load() >= 3 && xfamRest(r.w) })
	r.s.settle()
	if r.w.rv.baseGone == "" {
		t.Fatal("premise: expected baseGone after load 3")
	}

	r.w.UseHeadAsBase(r.s.h)
	r.s.until("load 4 HEAD", func() bool { return r.loadN.Load() >= 4 && xfamRest(r.w) })
	r.s.settle()

	if ghosts := xfamGhostTexts(r.w); len(ghosts) > 0 {
		t.Errorf("old-base ghost survived UseHeadAsBase into new base's review: %v", ghosts)
	}
}
