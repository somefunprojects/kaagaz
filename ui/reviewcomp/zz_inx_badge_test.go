package reviewcomp

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// inxTwoRunLiveDoc builds a review where b_multi.go is a live file split into
// two runs (Run 0 in Decisions via //nolint, separated by m_mid.go, and Run 1
// in Routine) so it has two HeadFile headers in separate segments.
func inxTwoRunLiveDoc(t *testing.T, oldSrc, newSrc string) (*reviewdoc.Session, *view.Document, *memBuffers, reviewdoc.ContentID) {
	t.Helper()
	midOld := "package m\n\nfunc M() int {\n\treturn 1\n}\n"
	midNew := "package m\n\nfunc M() int {\n\treturn 2 //nolint\n}\n"
	base := buildReviewDocWithDeletes(t,
		map[string]string{"b_multi.go": oldSrc, "m_mid.go": midOld},
		map[string]string{"b_multi.go": newSrc, "m_mid.go": midNew},
	)
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), base.Ledger, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var items []*reviewdoc.Item
	for _, it := range sess.Doc().Items {
		if it.NewPath == "b_multi.go" {
			items = append(items, it)
		}
	}
	if len(items) < 2 {
		t.Fatalf("premise: expected >=2 items for b_multi.go, got %d", len(items))
	}
	vd, err := view.NewDocumentBytes([]byte(newSrc), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(vd.Close)
	vdMid, err := view.NewDocumentBytes([]byte(midNew), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(vdMid.Close)
	bufs := &memBuffers{docs: map[string]*view.Document{"b_multi.go": vd, "m_mid.go": vdMid}}
	return sess, vd, bufs, items[1].Content
}

func inxHeadBadges(snap *Snapshot, path string) []string {
	var out []string
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadFile {
			continue
		}
		ri := snap.ItemOf(it.ID)
		if ri == nil || (ri.NewPath != path && ri.OldPath != path) {
			continue
		}
		b := ""
		for _, c := range it.Head.Cells {
			if strings.Contains(c.Text, "diff ") || strings.Contains(c.Text, "line endings") || strings.Contains(c.Text, "byte order mark") {
				b = c.Text
			}
		}
		out = append(out, b)
	}
	return out
}

// BIG: builder.badgeOf sets t.saidBadge = t.badge() whenever !owned || !b.patch.
// For a live file (owned == false) split into two runs (e.g. Decisions + Routine),
// a partial Patch rebuilding only Run 1 (such as ticking Run 1's item) overwrites
// t.saidBadge to the newly computed badge while Run 0's HeadFile is untouched.
// Subsequent SettleTints then sees t.badge() == t.saidBadge and never repairs
// Run 0, leaving Run 0 permanently carrying a stale "diff approximate"/"diff failed"
// badge over an exact paint, or permanently missing the badge over an approximate/
// failed paint.
func TestZZInxMultiRunLiveBadge(t *testing.T) {
	oldSrc := "package p\n\nfunc Dec() int {\n\treturn 1\n}\n\n" +
		"func Pad1() {}\nfunc Pad2() {}\nfunc Pad3() {}\nfunc Pad4() {}\nfunc Pad5() {}\n\n" +
		"func Rest() int {\n\treturn 10\n}\n"
	newSrc := "package p\n\nfunc Dec() int {\n\treturn 2 //nolint\n}\n\n" +
		"func Pad1() {}\nfunc Pad2() {}\nfunc Pad3() {}\nfunc Pad4() {}\nfunc Pad5() {}\n\n" +
		"func Rest() int {\n\treturn 20\n}\n"

	settle := func(t *testing.T, src *Source, doc *reviewdoc.Doc, opts Options, vd *view.Document) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if names := src.SettleTints(); len(names) > 0 {
				if !src.Patch(doc, opts, Change{Tail: -1, Names: names}) {
					src.Update(doc, opts)
				}
			}
			ft := src.tints[vd]
			if ft != nil && !ft.loading(vd.Buf.Snapshot()) {
				if names := src.SettleTints(); len(names) > 0 {
					if !src.Patch(doc, opts, Change{Tail: -1, Names: names}) {
						src.Update(doc, opts)
					}
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("stuck loading")
			}
			time.Sleep(time.Millisecond)
		}
	}

	editBuf := func(t *testing.T, vd *view.Document, old, neu string) {
		t.Helper()
		snap := vd.Buf.Snapshot()
		text := snap.Text().String()
		at := strings.Index(text, old)
		if at < 0 {
			t.Fatalf("missing %q", old)
		}
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: at, End: at + len(old), Text: neu})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name string
		fn   diffFn
		want string
	}{
		{"stale_approx_on_exact", replaceAll, badgeApprox},
		{"stale_failed_on_exact", noDiff, badgeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withDiff(t, tc.fn)
			sess, vd, bufs, item1 := inxTwoRunLiveDoc(t, oldSrc, newSrc)
			doc := sess.Doc()
			opts := tintOpts(tintTheme())
			src := New(bufs)
			t.Cleanup(src.Close)
			src.Update(doc, opts)
			settle(t, src, doc, opts, vd)

			hs := inxHeadBadges(src.Current(), "b_multi.go")
			if len(hs) != 2 || hs[0] != tc.want || hs[1] != tc.want {
				t.Fatalf("premise: want 2 heads with %q, got %q", tc.want, hs)
			}

			// Diff succeeds exact on the next revision; edit the buffer, then
			// mark Run 1 (partial Patch) before SettleTints runs.
			testDiff.Store(nil)
			editBuf(t, vd, "return 20", "return 21")
			if err := sess.Mark(item1); err != nil {
				t.Fatal(err)
			}
			doc2 := sess.Doc()
			rows, tail, ok := doc2.Since(doc.Gen())
			if !ok {
				t.Fatal("premise: Since failed")
			}
			if !src.Patch(doc2, opts, Change{Rows: rows, Tail: tail}) {
				t.Fatalf("premise: partial mark Patch refused: %s", src.Refusal())
			}

			settle(t, src, doc2, opts, vd)
			hs = inxHeadBadges(src.Current(), "b_multi.go")
			for i, b := range hs {
				if b != "" {
					t.Errorf("run %d head still carries stale %q over exact paint (all heads=%q)", i, b, hs)
				}
			}
		})
	}

	for _, tc := range []struct {
		name string
		fn   diffFn
		want string
	}{
		{"missing_approx_on_approx", replaceAll, badgeApprox},
		{"missing_failed_on_failed", noDiff, badgeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess, vd, bufs, item1 := inxTwoRunLiveDoc(t, oldSrc, newSrc)
			doc := sess.Doc()
			opts := tintOpts(tintTheme())
			src := New(bufs)
			t.Cleanup(src.Close)
			src.Update(doc, opts)
			settle(t, src, doc, opts, vd)

			hs := inxHeadBadges(src.Current(), "b_multi.go")
			if len(hs) != 2 || hs[0] != "" || hs[1] != "" {
				t.Fatalf("premise: want 2 unbadged heads, got %q", hs)
			}

			// Diff becomes inexact/failed on the next revision; edit buffer and
			// start its background job (as paint does), wait for it to finish,
			// then mark Run 1 (partial Patch) before SettleTints runs.
			withDiff(t, tc.fn)
			editBuf(t, vd, "return 20", "return 21")
			ft := src.tints[vd]
			if !ft.loading(vd.Buf.Snapshot()) || ft.job == nil {
				t.Fatal("premise: expected background diff job to start")
			}
			deadline := time.Now().Add(5 * time.Second)
			for !ft.job.done.Load() {
				if time.Now().After(deadline) {
					t.Fatal("premise: background diff job did not finish")
				}
				time.Sleep(time.Millisecond)
			}

			if err := sess.Mark(item1); err != nil {
				t.Fatal(err)
			}
			doc2 := sess.Doc()
			rows, tail, ok := doc2.Since(doc.Gen())
			if !ok {
				t.Fatal("premise: Since failed")
			}
			if !src.Patch(doc2, opts, Change{Rows: rows, Tail: tail}) {
				t.Fatalf("premise: partial mark Patch refused: %s", src.Refusal())
			}

			settle(t, src, doc2, opts, vd)
			hs = inxHeadBadges(src.Current(), "b_multi.go")
			for i, b := range hs {
				if b != tc.want {
					t.Errorf("run %d head badge = %q, want %q (all heads=%q)", i, b, tc.want, hs)
				}
			}
		})
	}
}
