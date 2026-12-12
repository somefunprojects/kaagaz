package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZBCRCopiedToRenamedAsyncDiffFlickersPaintAndBadge (SMALL):
// A past-cap painted copy z_file.go whose diff is approximate/off-UI (so
// diffFile refuses to paint it in-frame) already has a settled tintRes for its
// immutable copy Document and base bytes. On Copied -> Renamed with the same
// BaseText.Key, OldPath and bytes, makeTint creates a fresh fileTint that
// copies base and open spans from priorTint but drops prior.res.
//
// Immediately after Update(doc2, opts), while the redundant off-UI re-diff is
// running, the copy flickers back to Loading=true, Decor=nil (added wash gone)
// and head badge "" until SettleTints + Patch restore the exact same diff.
func TestZZBCRCopiedToRenamedAsyncDiffFlickersPaintAndBadge(t *testing.T) {
	root := t.TempDir()
	baseSrc := "package z\r\n\nfunc Shared() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\te := 5\n\tf := 6\n\treturn a + b + c + d + e + f\n}\n"
	modSrc := "package z\r\n\nfunc Shared() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\te := 5\n\tf := 60\n\treturn a + b + c + d + e + f\n}\n"
	copyNew := "package z\n\nfunc Shared() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 40\n\te := 5\n\tf := 6\n\treturn a + b + c + d + e + f\n}\n"

	bcrWrite(t, root, "a_cap.go", po4CapOld)
	bcrWrite(t, root, "a_src.go", baseSrc)
	baseID := gitCommitBase(t, root)

	bcrWrite(t, root, "a_cap.go", po4CapNew)
	bcrWrite(t, root, "a_src.go", modSrc)
	bcrWrite(t, root, "z_file.go", copyNew)
	doc1 := bcrLoadDoc(t, root, baseID)
	if fc := bcrFileChange(doc1, "z_file.go"); fc == nil || fc.Status != changeset.Copied {
		t.Fatalf("premise: doc1 z_file.go = %+v, want Copied", fc)
	}

	gate := make(chan struct{})
	gateClosed := false
	release := func() {
		if !gateClosed {
			gateClosed = true
			close(gate)
		}
	}
	t.Cleanup(release)

	var blockAsync atomic.Bool
	fn := func(ctx context.Context, a, b *bytetext.Text, o diffcore.Options) (diffcore.Result, error) {
		if o.MaxCost == 0 && blockAsync.Load() {
			select {
			case <-gate:
			case <-ctx.Done():
				return diffcore.Result{}, ctx.Err()
			}
		}
		r, err := diffcore.Diff(ctx, a, b, diffcore.Options{InnerMaxBytes: -1})
		if err != nil {
			return r, err
		}
		r.Precision = diffcore.Coarse
		return r, nil
	}
	testDiff.Store(&fn)
	t.Cleanup(func() { testDiff.Store(nil) })

	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)

	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	opts.Base = &BaseText{
		Key:  baseID,
		Read: func(context.Context, string, int64) ([]byte, error) { return []byte(baseSrc), nil },
	}

	src.Update(doc1, opts)
	po5PaintCopy(t, src.Current(), "z_file.go")
	bcrSettle(t, src, doc1, opts)
	wantBadge := badgeApprox + ", line endings changed"
	got1 := bcrHeadBadges(src.Current(), "z_file.go")
	if len(got1) == 0 {
		t.Fatalf("premise: no Copied heads for z_file.go")
	}
	for i, b := range got1 {
		if b != wantBadge {
			t.Fatalf("premise: Copied head[%d] = %q (all=%q), want %q", i, b, got1, wantBadge)
		}
	}

	// Delete a_src.go: Copied -> Renamed on identical base and copy bytes.
	if err := os.Remove(filepath.Join(root, "a_src.go")); err != nil {
		t.Fatal(err)
	}
	doc2 := bcrLoadDoc(t, root, baseID)
	if fc := bcrFileChange(doc2, "z_file.go"); fc == nil || fc.Status != changeset.Renamed {
		t.Fatalf("premise: doc2 z_file.go = %+v, want Renamed", fc)
	}

	blockAsync.Store(true)
	src.Update(doc2, opts)

	// Check immediate state before any redundant async re-diff can finish.
	gotImm := bcrHeadBadges(src.Current(), "z_file.go")
	var loadingImm bool
	var decorLenImm int
	for _, it := range findFileTextItems(src.Current(), "z_file.go") {
		if it.Text.Doc != nil && it.Text.Window != nil {
			snap := it.Text.Doc.Buf.Snapshot()
			loadingImm = it.Text.Loading != nil && it.Text.Loading(snap, 0, 0)
			if it.Text.Decor != nil {
				decorLenImm = len(it.Text.Decor(snap, 0, snap.Text().Len()))
			}
			break
		}
	}

	release()
	bcrSettle(t, src, doc2, opts)
	gotSettled := bcrHeadBadges(src.Current(), "z_file.go")
	if len(gotSettled) == 0 {
		t.Fatalf("settled Renamed approx badge: no heads")
	}
	for i, b := range gotSettled {
		if b != wantBadge {
			t.Fatalf("settled Renamed head[%d] = %q (all=%q), want %q", i, b, gotSettled, wantBadge)
		}
	}

	immOK := len(gotImm) > 0
	for _, b := range gotImm {
		if b != wantBadge {
			immOK = false
		}
	}
	if loadingImm || decorLenImm == 0 || !immOK {
		t.Errorf("Copied->Renamed flickered already-settled approx diff: immediate badges=%q loading=%v decorSpans=%d (want all %q, loading=false, decorSpans>0)",
			gotImm, loadingImm, decorLenImm, wantBadge)
	}
}
