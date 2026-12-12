package reviewcomp

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZPOPatchReloadOfLoadingPaintedCopyClosesOldDoc checks that when a
// painted copy whose tint is still loading (t.unknown || t.said) changes on
// disk and reloads through PatchReload, finishPatch releases and closes the
// replaced copy Document instead of keeping it alive under the live-file
// loading guard (`if t != nil && (t.unknown || t.said) { if inReview[path] { continue } }`).
func TestZZPOPatchReloadOfLoadingPaintedCopyClosesOldDoc(t *testing.T) {
	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"
	baseBytes := "line 1\nline 2\nline 3\n"
	newV1 := "line 1 v1\nline 2\nline 3\n"
	newV2 := "line 1 v2\nline 2\nline 3\n"
	newV3 := "line 1 v3\nline 2\nline 3\n"

	mkDoc := func(newBody string) *reviewdoc.Doc {
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.go": capOld, "z_copy.md": baseBytes},
			map[string]string{"a_cap.go": capNew, "z_copy.md": newBody},
		)
		// Clear Old.Data on z_copy.md so makeTint reads base asynchronously via Options.Base.Read.
		for _, it := range doc.Items {
			if it.NewPath == "z_copy.md" {
				if fc := it.FileChange(); fc != nil {
					fc.Old.Data = nil
				}
			}
		}
		return doc
	}

	doc1 := mkDoc(newV1)
	doc2 := mkDoc(newV2)
	doc3 := mkDoc(newV3)

	dCap := view.NewDocument(capNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)

	block := make(chan struct{})
	defer close(block)
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	opts.Base = &BaseText{
		Key: "base1",
		Read: func(ctx context.Context, path string, max int64) ([]byte, error) {
			select {
			case <-block:
				return []byte(baseBytes), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}

	src.Update(doc1, opts)
	if got := ownedCopyCount(src); got != 0 {
		t.Fatalf("premise: build created %d copies, want 0", got)
	}

	// Paint z_copy.md (v1): starts async base read so t.unknown == true && t.said == true.
	items1 := findFileTextItems(src.Current(), "z_copy.md")
	if len(items1) != 1 || items1[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: expected deferred copy for z_copy.md, got %+v", items1)
	}
	d1 := items1[0].Text.EnsureDoc()
	if d1 == nil {
		t.Fatal("premise: EnsureDoc returned nil")
	}
	if got := ownedCopyCount(src); got != 1 {
		t.Fatalf("premise: expected 1 owned copy after paint, got %d", got)
	}

	// Reload to v2 via PatchReload while d1's tint is still loading (t.said == true).
	p12 := PlanReload(doc1, doc2)
	if _, ok := src.PatchReload(opts, p12); !ok {
		t.Fatalf("premise: PatchReload(doc1->doc2) refused: %q", src.Refusal())
	}
	if src.tints[d1] != nil || ownedCopyCount(src) != 0 {
		t.Fatalf("PatchReload(v1->v2) leaked replaced loading copy Document d1: inTints=%v ownedCopyCount=%d",
			src.tints[d1] != nil, ownedCopyCount(src))
	}

	// Paint v2 and reload to v3 via PatchReload: must also release d2.
	items2 := findFileTextItems(src.Current(), "z_copy.md")
	d2 := items2[0].Text.EnsureDoc()
	if d2 == nil {
		t.Fatal("premise: EnsureDoc(v2) returned nil")
	}
	p23 := PlanReload(doc2, doc3)
	if _, ok := src.PatchReload(opts, p23); !ok {
		t.Fatalf("premise: PatchReload(doc2->doc3) refused: %q", src.Refusal())
	}
	if src.tints[d2] != nil || ownedCopyCount(src) != 0 {
		t.Fatalf("PatchReload(v2->v3) leaked replaced loading copy Document d2: inTints=%v ownedCopyCount=%d",
			src.tints[d2] != nil, ownedCopyCount(src))
	}
}

// TestZZPOEnsureDocClosedBetweenLocksLeaksNoDoc checks the window in lv.ensure()
// where src.mu is released to build the Document and re-acquired to check
// src.closed: if Close runs in between, copyDocTint inserts the new owned
// Document into src.tints without src.mu, and the `if src.closed` branch
// returns nil without calling delTint or t.release(d), leaving a leaked
// Document in src.tints after Close (or racing on src.tints).
func TestZZPOEnsureDocClosedBetweenLocksLeaksNoDoc(t *testing.T) {
	// Make a ~100 KB past-cap file so NewDocumentBytes + diffFile takes noticeable
	// time outside src.mu inside copyDocTint.
	var oldB, newB strings.Builder
	for i := range 2500 {
		fmt.Fprintf(&oldB, "old line %04d padding padding padding padding\n", i)
		fmt.Fprintf(&newB, "new line %04d padding padding padding padding\n", i)
	}
	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"a_cap.go": capOld, "z_big.txt": oldB.String()},
		map[string]string{"a_cap.go": capNew, "z_big.txt": newB.String()},
	)
	dCap := view.NewDocument(capNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1

	for iter := range 40 {
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
		src.Update(doc, opts)
		items := findFileTextItems(src.Current(), "z_big.txt")
		if len(items) != 1 || items[0].Text.EnsureDoc == nil {
			src.Close()
			t.Fatalf("premise: expected deferred copy for z_big.txt")
		}
		ti := items[0].Text
		start := make(chan struct{})
		delay := time.Duration(iter%10) * 100 * time.Microsecond
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			ti.EnsureDoc()
		}()
		go func() {
			defer wg.Done()
			<-start
			if delay > 0 {
				time.Sleep(delay)
			}
			src.Close()
		}()
		close(start)
		wg.Wait()
		if got := ownedCopyCount(src); got != 0 {
			t.Fatalf("iter %d: Close concurrent with EnsureDoc left %d owned copy Documents alive in src.tints, want 0", iter, got)
		}
		if got := len(src.live); got != 0 {
			t.Fatalf("iter %d: Close concurrent with EnsureDoc left %d entries in src.live, want 0", iter, got)
		}
	}
}

// TestZZPOEnsureDocReloadBetweenLocksDoesNotAttachDeadCopy checks the window in
// lv.ensure() between its first src.mu.Unlock() and second src.mu.Lock(): the
// second lock only re-checks src.closed, not whether lv is still alive in
// src.cur / src.ghosts. If a reload replaces lv in between, ensure() attaches
// the dead lv into src.live and leaks its stale copy Document in src.tints.
func TestZZPOEnsureDocReloadBetweenLocksDoesNotAttachDeadCopy(t *testing.T) {
	var oldB, new1B, new2B strings.Builder
	for i := range 2500 {
		fmt.Fprintf(&oldB, "old line %04d padding padding padding padding\n", i)
		fmt.Fprintf(&new1B, "v1  line %04d padding padding padding padding\n", i)
		fmt.Fprintf(&new2B, "v2  line %04d padding padding padding padding\n", i)
	}
	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"
	doc1 := buildReviewDocWithDeletes(t,
		map[string]string{"a_cap.go": capOld, "z_big.txt": oldB.String()},
		map[string]string{"a_cap.go": capNew, "z_big.txt": new1B.String()},
	)
	doc2 := buildReviewDocWithDeletes(t,
		map[string]string{"a_cap.go": capOld, "z_big.txt": oldB.String()},
		map[string]string{"a_cap.go": capNew, "z_big.txt": new2B.String()},
	)
	dCap := view.NewDocument(capNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1

	for iter := range 40 {
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
		src.Update(doc1, opts)
		items1 := findFileTextItems(src.Current(), "z_big.txt")
		if len(items1) != 1 || items1[0].Text.EnsureDoc == nil {
			src.Close()
			t.Fatal("premise: expected deferred copy for z_big.txt")
		}
		ti1 := items1[0].Text
		// Advance doc2's build to the final index/commit step so commit() runs
		// right while ti1.EnsureDoc() is inside copyDocTint between its two src.mu locks.
		src.Begin(doc2, opts)
		for src.bd != nil && src.bd.phase < passIndex {
			if src.Step(64, 0) {
				break
			}
		}
		if !src.Building() {
			src.Close()
			t.Fatal("premise: doc2 build finished before passIndex")
		}
		start := make(chan struct{})
		delay := time.Duration(iter%10) * 100 * time.Microsecond
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			ti1.EnsureDoc()
		}()
		go func() {
			defer wg.Done()
			<-start
			if delay > 0 {
				time.Sleep(delay)
			}
			src.Step(0, 0)
		}()
		close(start)
		wg.Wait()
		// After doc2 committed (and nobody painted doc2's copy), ownedCopyCount must be 0
		// and no stale doc1 excerpt may sit in src.live.
		gotOwned := ownedCopyCount(src)
		src.mu.Lock()
		staleLive := 0
		for _, x := range src.live {
			if x != nil && !x.mutable() {
				staleLive++
			}
		}
		src.mu.Unlock()
		src.Close()
		if gotOwned != 0 || staleLive != 0 {
			t.Fatalf("iter %d: reload commit concurrent with stale EnsureDoc attached dead copy: ownedCopyCount=%d staleLive=%d, want 0/0", iter, gotOwned, staleLive)
		}
	}
}
