package reviewcomp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// R117 A, inexact diff: a diff that is not exact is never painted by the
// file's parts. A verified fallback (diffcore's own Verify failed on its
// refined diff) is painted, badged "diff approximate"; no diff (an error,
// a panic) paints the whole file put in, no removed row, badged "diff
// failed". The frame never paints a cost run-out.

type diffFn = func(context.Context, *bytetext.Text, *bytetext.Text, diffcore.Options) (diffcore.Result, error)

// withDiff has the tints diff with f until the test ends.
func withDiff(t *testing.T, f diffFn) {
	t.Helper()
	testDiff.Store(&f)
	t.Cleanup(func() { testDiff.Store(nil) })
}

// replaceAll is a verified fallback of diffcore's last kind: one hunk of
// every line between the common leading and trailing lines, unchanged ones
// among them too, marked Coarse with Fallback set.
func replaceAll(_ context.Context, base, now *bytetext.Text, _ diffcore.Options) (diffcore.Result, error) {
	bl := strings.SplitAfter(string(base.Bytes()), "\n")
	nl := strings.SplitAfter(string(now.Bytes()), "\n")
	bl, nl = slices.DeleteFunc(bl, func(s string) bool { return s == "" }), slices.DeleteFunc(nl, func(s string) bool { return s == "" })
	p, boff := 0, 0
	for p < len(bl) && p < len(nl) && bl[p] == nl[p] {
		boff += len(bl[p])
		p++
	}
	q := 0
	for q < len(bl)-p && q < len(nl)-p && bl[len(bl)-1-q] == nl[len(nl)-1-q] {
		q++
	}
	r := diffcore.Result{Precision: diffcore.Coarse, Fallback: errors.New("forced: refined diff failed verification")}
	if p == len(bl) && p == len(nl) {
		return r, nil
	}
	old, neu := strings.Join(bl[p:len(bl)-q], ""), strings.Join(nl[p:len(nl)-q], "")
	r.Hunks = []diffcore.Hunk{{
		Base: bytetext.LineRange{Start: p, End: len(bl) - q}, Target: bytetext.LineRange{Start: p, End: len(nl) - q},
		BaseOff: boff, TargetOff: boff,
		Old: base.Bytes()[boff : boff+len(old)], New: now.Bytes()[boff : boff+len(neu)],
	}}
	return r, nil
}

// plainFallback is a verified fallback of diffcore's first kind: Myers,
// exact hunks, marked Coarse with Fallback set.
func plainFallback(ctx context.Context, base, now *bytetext.Text, o diffcore.Options) (diffcore.Result, error) {
	o.Algorithm = diffcore.Myers
	r, err := diffcore.Diff(ctx, base, now, o)
	r.Precision, r.Fallback = diffcore.Coarse, errors.New("forced")
	return r, err
}

// noDiff is diffcore finding no diff that passes Verify.
func noDiff(context.Context, *bytetext.Text, *bytetext.Text, diffcore.Options) (diffcore.Result, error) {
	return diffcore.Result{}, errors.New("diffcore: no diff passed verification")
}

// panics panics off the UI goroutine; in the frame (MaxCost set) it is a
// cost run-out, which sends the diff off it.
func panics(ctx context.Context, base, now *bytetext.Text, o diffcore.Options) (diffcore.Result, error) {
	if o.MaxCost > 0 {
		r, err := diffcore.Diff(ctx, base, now, o)
		r.Precision = diffcore.Coarse
		return r, err
	}
	panic("forced diffcore panic")
}

// inexactRig is a source of one changed file, settled.
type inexactRig struct {
	t      *testing.T
	src    *Source
	vd     *view.Document
	opts   Options
	panics atomic.Int32
	patch  func()
}

func newInexactRig(t *testing.T, name, old, neu string) *inexactRig {
	t.Helper()
	doc, vd, bufs := buildReviewDocSplit(t, name, old, neu, false)
	r := &inexactRig{t: t, vd: vd, opts: tintOpts(tintTheme())}
	r.src = New(bufs)
	r.src.OnPanic = func(string, any, []byte) { r.panics.Add(1) }
	t.Cleanup(r.src.Close)
	r.src.Update(doc, r.opts)
	r.patch = func() {
		if names := r.src.SettleTints(); len(names) > 0 {
			r.src.Patch(doc, r.opts, Change{Tail: -1, Names: names})
		}
	}
	return r
}

// settle frames until the file's diff is known.
func (r *inexactRig) settle() *fileTint {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		r.patch()
		ft := r.src.tints[r.vd]
		if ft == nil {
			r.t.Fatal("no tint")
		}
		if !ft.loading(r.vd.Buf.Snapshot()) {
			r.patch() // the badge, once known
			return ft
		}
		if time.Now().After(deadline) {
			r.t.Fatal("loading for good")
		}
		time.Sleep(time.Millisecond)
	}
}

// heads is the cells' text of the file's heads.
func (r *inexactRig) heads() []string {
	var out []string
	snap := r.src.Current()
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadFile {
			for _, c := range it.Head.Cells {
				out = append(out, c.Text)
			}
		}
	}
	return out
}

// edit replaces the first old in the buffer with neu.
func (r *inexactRig) edit(old, neu string) {
	r.t.Helper()
	snap := r.vd.Buf.Snapshot()
	text := snap.Text().String()
	at := strings.Index(text, old)
	if at < 0 {
		r.t.Fatalf("no %q", old)
	}
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: at, End: at + len(old), Text: neu})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		r.t.Fatal(err)
	}
}

// painted is the buffer's lines the tint paints added, and its removed
// rows, at the buffer now.
func painted(ft *fileTint, snap *buffer.Snapshot) (added []string, removed []string) {
	r := ft.diffAt(snap)
	if r == nil {
		return nil, nil
	}
	text := snap.Text().String()
	for _, sp := range r.spans {
		added = append(added, strings.SplitAfter(text[sp[0]:sp[1]], "\n")...)
	}
	added = slices.DeleteFunc(added, func(s string) bool { return s == "" })
	for _, b := range r.blocks {
		removed = append(removed, b.Lines...)
	}
	return added, removed
}

func lines(n int, f string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, f, i)
	}
	return b.String()
}

// (1) A verified fallback is painted, every changed line with it, and the
// head says "diff approximate"; never painted by the parts, never loading.
func TestR117AInexactFallbackPainted(t *testing.T) {
	for _, c := range []struct {
		name string
		f    diffFn
		// unchanged lines painted too
		over bool
	}{{"plain", plainFallback, false}, {"replace everything", replaceAll, true}} {
		t.Run(c.name, func(t *testing.T) {
			withDiff(t, c.f)
			old := lines(40, "line %d\n")
			neu := strings.Replace(old, "line 20\n", "LINE 20\n", 1)
			neu = strings.Replace(neu, "line 24\n", "LINE 24\n", 1)
			r := newInexactRig(t, "f.txt", old, neu)
			ft := r.settle()
			if ft.noBase {
				t.Fatal("painted by its parts")
			}
			snap := r.vd.Buf.Snapshot()
			added, removed := painted(ft, snap)
			for _, l := range []string{"20", "24"} {
				if !slices.Contains(added, "LINE "+l+"\n") || !slices.Contains(removed, "line "+l) {
					t.Errorf("changed line %s is not painted: added %q, removed %q", l, added, removed)
				}
			}
			if over := len(added) > 2; over != c.over {
				t.Errorf("added %d lines, unchanged painted %v, want %v", len(added), over, c.over)
			}
			if !slices.Contains(r.heads(), "diff approximate") {
				t.Errorf("head %q, no %q", r.heads(), "diff approximate")
			}
		})
	}
}

// (2) No diff (no diff passes Verify; a panic): every line green, no red
// row, "diff failed" on the head; not loading; an edit diffs again and the
// badge clears.
func TestR117AInexactFailedWholeFile(t *testing.T) {
	for _, c := range []struct {
		name  string
		f     diffFn
		panic bool
	}{{"no diff passes verify", noDiff, false}, {"panic", panics, true}} {
		t.Run(c.name, func(t *testing.T) {
			withDiff(t, c.f)
			old := lines(40, "line %d\n")
			neu := strings.Replace(old, "line 20\n", "LINE 20\n", 1)
			r := newInexactRig(t, "f.txt", old, neu)
			ft := r.settle()
			if ft.noBase {
				t.Fatal("painted by its parts")
			}
			snap := r.vd.Buf.Snapshot()
			added, removed := painted(ft, snap)
			if len(added) != 40 || len(removed) != 0 {
				t.Errorf("painted %d added lines, removed %q; want all 40, none", len(added), removed)
			}
			if r := ft.diffAt(snap); len(r.spans) != 1 || r.spans[0] != [2]int{0, snap.Text().Len()} {
				t.Errorf("spans %v, want the whole buffer", r.spans)
			}
			if !slices.Contains(r.heads(), "diff failed") {
				t.Errorf("head %q, no %q", r.heads(), "diff failed")
			}
			if got := r.panics.Load(); c.panic != (got > 0) {
				t.Errorf("panics reported %d", got)
			}

			// fixed (the next diff works): an edit diffs again
			testDiff.Store(nil)
			r.edit("line 30\n", "LINE 30\n")
			ft = r.settle()
			added, removed = painted(ft, r.vd.Buf.Snapshot())
			if !slices.Equal(added, []string{"LINE 20\n", "LINE 30\n"}) || !slices.Equal(removed, []string{"line 20", "line 30"}) {
				t.Errorf("after an edit: added %q, removed %q", added, removed)
			}
			if h := r.heads(); slices.Contains(h, "diff failed") || slices.Contains(h, "diff approximate") {
				t.Errorf("head %q still badged after an exact diff", h)
			}
		})
	}
}

// A failed diff of a CR LF file with a byte order mark: the span is the
// buffer's bytes, the whole of them (the mark is not in the buffer); the
// fallback's ending badge is kept beside "diff approximate".
func TestR117AInexactCRLFAndBOM(t *testing.T) {
	old := "\xef\xbb\xbf" + strings.ReplaceAll(lines(10, "l%d\n"), "\n", "\r\n")
	neu := strings.Replace(old, "l5\r\n", "L5\r\n", 1)
	neu = strings.Replace(neu, "l7\r\n", "l7\n", 1)
	t.Run("failed", func(t *testing.T) {
		withDiff(t, noDiff)
		r := newInexactRig(t, "f.txt", old, neu)
		ft := r.settle()
		snap := r.vd.Buf.Snapshot()
		if res := ft.diffAt(snap); len(res.spans) != 1 || res.spans[0] != [2]int{0, snap.Text().Len()} || len(res.blocks) != 0 {
			t.Errorf("spans %v (buffer %d bytes), blocks %d", res.spans, snap.Text().Len(), len(res.blocks))
		}
		if res := ft.diffAt(snap); res.badge != "diff failed" {
			t.Errorf("badge %q", res.badge)
		}
	})
	t.Run("approximate", func(t *testing.T) {
		withDiff(t, plainFallback)
		r := newInexactRig(t, "f.txt", old, neu)
		ft := r.settle()
		snap := r.vd.Buf.Snapshot()
		added, removed := painted(ft, snap)
		if !slices.Contains(added, "L5\r\n") || !slices.Contains(removed, "l5") {
			t.Errorf("added %q, removed %q", added, removed)
		}
		// (this rig's buffer holds the mark as text: the mark is said changed too)
		if res := ft.diffAt(snap); !strings.HasPrefix(res.badge, "diff approximate, line endings") {
			t.Errorf("badge %q", res.badge)
		}
	})
}

// The frame never paints a cost run-out (it may be Coarse for budget): it
// goes off the UI goroutine, where the diff is exact and unbadged.
func TestR117AInexactFrameCostRunOutNotPainted(t *testing.T) {
	var frame atomic.Int32
	gate := make(chan struct{}) // the job off the UI goroutine waits for the premise
	withDiff(t, func(ctx context.Context, base, now *bytetext.Text, o diffcore.Options) (diffcore.Result, error) {
		if o.MaxCost == 0 {
			<-gate
		}
		r, err := diffcore.Diff(ctx, base, now, o)
		if o.MaxCost > 0 {
			frame.Add(1)
			r.Precision = diffcore.Coarse // ran out
		}
		return r, err
	})
	old := lines(40, "line %d\n")
	r := newInexactRig(t, "f.txt", old, strings.Replace(old, "line 20\n", "LINE 20\n", 1))
	ft := r.src.tints[r.vd]
	if ft == nil || !ft.loading(r.vd.Buf.Snapshot()) || frame.Load() == 0 {
		t.Fatal("premise: the frame's diff ran out and painted nothing")
	}
	close(gate)
	ft = r.settle()
	added, removed := painted(ft, r.vd.Buf.Snapshot())
	if !slices.Equal(added, []string{"LINE 20\n"}) || !slices.Equal(removed, []string{"line 20"}) {
		t.Errorf("added %q, removed %q", added, removed)
	}
	if ft.badge() != "" {
		t.Errorf("badge %q", ft.badge())
	}
}

// A huge file failing: one span, painted without a wall of work; a
// reload (a new build) keeps no stale failure once the diff works.
func TestR117AInexactHugeFailedThenReload(t *testing.T) {
	withDiff(t, noDiff)
	old := lines(200_000, "line %06d\n")
	neu := strings.Replace(old, "line 100000\n", "LINE 100000\n", 1)
	doc, vd, bufs := buildReviewDocSplit(t, "big.txt", old, neu, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Update(doc, opts)
	r := &inexactRig{t: t, src: src, vd: vd, opts: opts, patch: func() {
		if names := src.SettleTints(); len(names) > 0 {
			src.Patch(doc, opts, Change{Tail: -1, Names: names})
		}
	}}
	ft := r.settle()
	if res := ft.diffAt(vd.Buf.Snapshot()); res.badge != "diff failed" || len(res.spans) != 1 || len(res.blocks) != 0 {
		t.Fatalf("badge %q, %d spans, %d blocks", res.badge, len(res.spans), len(res.blocks))
	}
	testDiff.Store(nil)
	src.Update(doc, opts) // the same change set again: its tint is kept (the failure is of a revision)
	r.settle()
	r.edit("line 100001\n", "LINE 100001\n")
	ft = r.settle()
	if ft.badge() != "" {
		t.Errorf("badge %q after an edit with a working diff", ft.badge())
	}
	added, _ := painted(ft, vd.Buf.Snapshot())
	if len(added) != 2 {
		t.Errorf("added %d lines, want 2", len(added))
	}
}

// Comments on removed rows: under a fallback that replaces everything, the
// changed line's removed row is painted (the fallback's run, not the
// focus's), so a comment on it has its row and its home. Under a failed
// diff no removed row is painted: none is offered to comment on.
func TestR117AInexactRemovedRowComments(t *testing.T) {
	old := lines(40, "line %d\n")
	neu := strings.Replace(old, "line 6\n", "LINE 6\n", 1)
	neu = strings.Replace(neu, "line 30\n", "LINE 30\n", 1)
	rows := func(t *testing.T, f diffFn) (*inexactRig, []BaseBlock) {
		withDiff(t, f)
		r := newInexactRig(t, "f.txt", old, neu)
		r.settle()
		snap := r.src.Current()
		var bs []BaseBlock
		n := 0
		for i := range snap.Len() {
			if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == r.vd {
				bs = append(bs, snap.BaseBlocks(it.ID, r.vd.Buf.Snapshot())...)
				n++
			}
		}
		if n != 2 {
			t.Fatalf("premise: %d live items, want 2", n)
		}
		return r, bs
	}
	t.Run("approximate", func(t *testing.T) {
		r, bs := rows(t, replaceAll)
		// one run from line 6 to line 30, painted above line 6 (the first
		// item's window): line 30's removed row has its home there
		for _, l := range []string{"line 6\n", "line 30\n"} {
			at := strings.Index(old, l)
			home := false
			for _, b := range bs {
				if b.Start <= at && at < b.End {
					_, home = r.src.Current().BaseHome(b.Path, at)
				}
			}
			if !home {
				t.Errorf("%q: removed row has no home under the fallback: blocks %+v", l, bs)
			}
		}
	})
	t.Run("failed", func(t *testing.T) {
		_, bs := rows(t, noDiff)
		if len(bs) != 0 {
			t.Errorf("removed rows offered under a failed diff: %+v", bs)
		}
	})
}

// The same hole for the line-endings badge (it was on editor before R117 A
// inexact): a live file in two runs, an edit that changes one line's ending,
// and a partial Patch of one run before the frame settles: both heads say
// it once settled.
func TestR117AMultiRunEndingsBadge(t *testing.T) {
	oldSrc := "package p\n\nfunc Dec() int {\n\treturn 1\n}\n\n" +
		"func Pad1() {}\nfunc Pad2() {}\nfunc Pad3() {}\nfunc Pad4() {}\nfunc Pad5() {}\n\n" +
		"func Rest() int {\n\treturn 10\n}\n"
	newSrc := strings.Replace(strings.Replace(oldSrc, "return 1\n", "return 2 //nolint\n", 1), "return 10\n", "return 20\n", 1)
	sess, vd, bufs, item1 := inxTwoRunLiveDoc(t, oldSrc, newSrc)
	doc := sess.Doc()
	r := &inexactRig{t: t, vd: vd, opts: tintOpts(tintTheme()), src: New(bufs)}
	t.Cleanup(r.src.Close)
	r.patch = func() {
		if names := r.src.SettleTints(); len(names) > 0 {
			r.src.Patch(sess.Doc(), r.opts, Change{Tail: -1, Names: names})
		}
	}
	r.src.Update(doc, r.opts)
	r.settle()
	if hs := inxHeadBadges(r.src.Current(), "b_multi.go"); len(hs) != 2 || hs[0] != "" || hs[1] != "" {
		t.Fatalf("premise: heads %q", hs)
	}
	r.edit("func Pad3() {}\n", "func Pad3() {}\r\n")
	if err := sess.Mark(item1); err != nil {
		t.Fatal(err)
	}
	doc2 := sess.Doc()
	rows, tail, _ := doc2.Since(doc.Gen())
	if !r.src.Patch(doc2, r.opts, Change{Rows: rows, Tail: tail}) {
		t.Fatalf("premise: partial Patch refused: %s", r.src.Refusal())
	}
	r.settle()
	if hs := inxHeadBadges(r.src.Current(), "b_multi.go"); len(hs) != 2 || hs[0] != "line endings changed" || hs[1] != "line endings changed" {
		t.Errorf("heads %q, want both %q", hs, "line endings changed")
	}
}
