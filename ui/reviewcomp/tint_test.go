package reviewcomp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
)

// snapOf is a buffer's snapshot of raw file bytes, read as a file is
// (a byte order mark taken into Format).
func snapOf(t *testing.T, raw string) *buffer.Snapshot {
	t.Helper()
	b, err := buffer.Open(strings.NewReader(raw), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return b.Snapshot()
}

// diffOf is diffFile of base (raw bytes) and now (raw file bytes).
func diffOf(t *testing.T, base, now string) (*tintRes, *buffer.Snapshot) {
	t.Helper()
	var ft fileTint
	if !ft.setBase([]byte(base)) {
		t.Fatal("base is not text")
	}
	snap := snapOf(t, now)
	r := diffFile(context.Background(), ft.base, ft.baseBOM, ft.baseCRs, snap, tintSyncCost)
	if r == nil {
		t.Fatal("no diff")
	}
	return r, snap
}

// R117 A: a change of line endings alone, or of the byte order mark
// alone, paints no line: the file's head says it.
func TestTintEndingsAndMarkAloneBadgeNoLine(t *testing.T) {
	cases := []struct{ name, base, now, badge string }{
		{"crlf to lf", "a\r\nb\r\nc\r\n", "a\nb\nc\n", "line endings changed"},
		{"lf to crlf", "a\nb\nc\n", "a\r\nb\r\nc\r\n", "line endings changed"},
		{"one line's ending", "a\nb\nc\n", "a\nb\r\nc\n", "line endings changed"},
		{"mark taken out", "\xef\xbb\xbfa\nb\n", "a\nb\n", "byte order mark changed"},
		{"mark put in", "a\nb\n", "\xef\xbb\xbfa\nb\n", "byte order mark changed"},
		{"both", "\xef\xbb\xbfa\r\nb\r\n", "a\nb\n", "line endings and byte order mark changed"},
		{"neither", "\xef\xbb\xbfa\r\nb\r\n", "\xef\xbb\xbfa\r\nb\r\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, _ := diffOf(t, c.base, c.now)
			if len(r.spans) != 0 || len(r.blocks) != 0 {
				t.Errorf("lines painted: spans %v, blocks %v", r.spans, r.blocks)
			}
			if r.badge != c.badge {
				t.Errorf("badge %q, want %q", r.badge, c.badge)
			}
		})
	}
}

// An ending changed beside a real change: the changed line is green, the
// ending elsewhere is badged, and the span is in the buffer's bytes (its
// CRs counted).
func TestTintCRLFSpansInBufferBytes(t *testing.T) {
	r, snap := diffOf(t, "x\r\ny\r\nz\r\nw\n", "x\r\nY\r\nz\r\nw\r\n")
	text := snap.Text().String()
	if len(r.spans) != 1 || text[r.spans[0][0]:r.spans[0][1]] != "Y\r\n" {
		t.Fatalf("spans %v of %q, want just Y's line", r.spans, text)
	}
	if len(r.blocks) != 1 || r.blocks[0].Line != 1 || strings.Join(r.blocks[0].Lines, "|") != "y" || r.blocks[0].BaseLine != 1 {
		t.Fatalf("blocks %+v, want y above line 1", r.blocks)
	}
	if r.badge != "line endings changed" {
		t.Fatalf("badge %q", r.badge)
	}
}

// Removed rows are the diff's: a pure deletion goes above the line after
// it, at the end of the file above the last (empty) line.
func TestTintRemovedRowsFromDiff(t *testing.T) {
	r, _ := diffOf(t, "a\nb\nc\nd\n", "a\nc\n")
	if len(r.blocks) != 2 || r.blocks[0].Line != 1 || r.blocks[0].Lines[0] != "b" || r.blocks[1].Line != 2 || r.blocks[1].Lines[0] != "d" || r.blocks[1].BaseLine != 3 {
		t.Fatalf("blocks %+v", r.blocks)
	}
	if len(r.spans) != 0 {
		t.Fatalf("spans %v", r.spans)
	}
	// trailing blanks on a removed row are drawn visibly
	r, _ = diffOf(t, "a\nb  \nc\n", "a\nb\nc\n")
	if len(r.blocks) != 1 || len(r.blocks[0].Blanks) != 1 || len(r.blocks[0].Blanks[0]) == 0 {
		t.Fatalf("blocks %+v: the removed trailing blanks not drawn", r.blocks)
	}
}

// A removed block taller than tintRemovedMax shows its first lines and a
// note of the rest; one of tintRemovedMax lines is shown whole.
func TestTintRemovedTallBlockCut(t *testing.T) {
	gone := func(n int) string { return strings.Repeat("gone\n", n) }
	r, _ := diffOf(t, "a\n"+gone(tintRemovedMax+1)+"z\n", "a\nz\n")
	if len(r.blocks) != 1 || len(r.blocks[0].Lines) != tintRemovedMax+1 {
		t.Fatalf("diff blocks %d", len(r.blocks))
	}
	bs := cutBlock(r.blocks[0], r.blocks[0].BaseLine)
	if len(bs) != 2 || len(bs[0].Lines) != tintRemovedShown || bs[0].BaseLine != 1 || bs[0].Note ||
		!bs[1].Note || bs[1].Line != 1 || bs[1].Key == bs[0].Key || bs[1].Key != keyRemovedMore+1 ||
		strings.Join(bs[1].Lines, "") != "⋯ 191 more removed lines" {
		t.Fatalf("blocks %+v", bs)
	}
}

// One rule for every tall removed run, the load's own too (front's ruling
// on R117 A): its first rows and "⋯ N more removed lines", a control
// (OpenRemoved, by press or key) that shows the rest in every item of the
// file; a run with a comment on it (KeepRemoved) is whole. BaseBlocks
// names the rows painted, never a hidden one.
func TestTintRemovedOneCutRule(t *testing.T) {
	gone := strings.Repeat("gone\n", 300)
	for _, c := range []struct {
		name     string
		old, now string
		own      bool // the run is the load's (a focus's block)
	}{
		{"load's own run", "a\n" + gone + "z\n", "a\nz\n", true},
		{"run removed since", "a\n" + gone + "z\nq\n", "a\n" + gone + "z\nQ\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc, vd, bufs := buildReviewDocSplit(t, "f.txt", c.old, c.now, false)
			src := New(bufs)
			t.Cleanup(src.Close)
			src.Update(doc, tintOpts(tintTheme()))
			if !c.own { // deleted by an edit after the load
				bs := vd.Buf.Snapshot()
				i := strings.Index(bs.Text().String(), "gone\n")
				ch, err := change.New(bs.Text().Len(), change.Replace{Start: i, End: i + len(gone)})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
					t.Fatal(err)
				}
			}
			snap := src.Current()
			var id view.ItemID
			for i := 0; i < snap.Len(); i++ {
				if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == vd {
					id = it.ID
				}
			}
			bsnap := vd.Buf.Snapshot()
			win := func() view.Window {
				t.Helper()
				w, ok := windowOf(t, src.Current(), vd)
				if !ok {
					t.Fatal("no window")
				}
				w.Blocks = slices.DeleteFunc(w.Blocks, func(b view.RowBlock) bool { return b.Line != 1 })
				return w
			}
			w := win()
			if len(w.Blocks) != 2 || len(w.Blocks[0].Lines) != tintRemovedShown || !w.Blocks[1].Note ||
				strings.Join(w.Blocks[1].Lines, "") != "⋯ 290 more removed lines" || (w.Blocks[0].Key < keyRemoved) != c.own {
				t.Fatalf("blocks %+v", w.Blocks)
			}
			for _, b := range snap.BaseBlocks(id, bsnap) {
				if b.Rows[0] != "gone" {
					continue
				}
				if len(b.Rows) != tintRemovedShown || b.End-b.Start != tintRemovedShown*len("gone\n") {
					t.Fatalf("base block %d names %d rows, bytes %d..%d: not the rows painted", b.Key, len(b.Rows), b.Start, b.End)
				}
			}
			// a comment on a hidden row: the run is whole
			src.KeepRemoved = func(path string, start, end int) bool { return path == "f.txt" && start <= 2+5*150 && 2+5*150 < end }
			if w := win(); len(w.Blocks) != 1 || len(w.Blocks[0].Lines) != 300 {
				t.Fatalf("kept: blocks %+v", w.Blocks)
			}
			src.KeepRemoved = nil
			// the key: the run is right above line 1 (z)
			if src.OpenRemovedAt(id, bsnap, 0, true) {
				t.Fatal("opened from a line the run is not above")
			}
			if !src.OpenRemovedAt(id, bsnap, 0, false) {
				t.Fatal("the key below line 0 did not open the run")
			}
			if w := win(); len(w.Blocks) != 1 || len(w.Blocks[0].Lines) != 300 {
				t.Fatalf("opened: blocks %+v", w.Blocks)
			}
			if bs := slices.DeleteFunc(src.Current().BaseBlocks(id, bsnap), func(b BaseBlock) bool { return b.Rows[0] != "gone" }); len(bs) != 1 || len(bs[0].Rows) != 300 {
				t.Fatalf("opened: base blocks %d", len(bs))
			}
			if src.OpenRemoved(id, 1) || src.OpenRemoved(id, keyRemoved+1) {
				t.Fatal("a key that is no note opened something")
			}
		})
	}
}

// The change set's bytes of the pinned base blob are painted at once:
// git's reader (Options.Base) is never asked, and no item says "loading…"
// for a round trip whose answer the review holds. A file the change set
// did not hold is read through the reader off the UI goroutine, loading
// till it lands; a read that fails leaves it painted by its parts, never
// loading for good.
func TestTintBaseThroughReader(t *testing.T) {
	t.Run("held: no read", func(t *testing.T) {
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", "ctx\nold_line\nctx2\n", "ctx\nadded_line\nctx2\n", false)
		src := New(bufs)
		t.Cleanup(src.Close)
		var reads atomic.Int32
		opts := tintOpts(tintTheme())
		opts.Base = &BaseText{Key: "c0ffee", Read: func(context.Context, string, int64) ([]byte, error) {
			reads.Add(1)
			return []byte("ctx\nadded_line\nctx3\n"), nil
		}}
		src.Update(doc, opts)
		ft := src.tints[vd]
		if ft == nil || ft.loading(vd.Buf.Snapshot()) {
			t.Fatal("a file whose base the change set holds is loading")
		}
		spans := ft.at(vd.Buf.Snapshot())
		text := vd.Buf.Snapshot().Text().String()
		var got bytes.Buffer
		for _, sp := range spans {
			got.WriteString(text[sp[0]:sp[1]])
		}
		if got.String() != "added_line\n" || reads.Load() != 0 {
			t.Fatalf("painted %q after %d reads, want the added line after none", got.String(), reads.Load())
		}
	})
	t.Run("not held: read", func(t *testing.T) {
		var ft fileTint
		gate := make(chan struct{})
		ft.read = func(ctx context.Context) ([]byte, error) {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []byte("a\nb\n"), nil
		}
		snap := buffer.New(rope.FromString("a\nB\n"), buffer.Options{}).Snapshot()
		if ft.diffAt(snap); !ft.loading(snap) {
			t.Fatal("premise: not loading while its base is read")
		}
		close(gate)
		deadline := time.Now().Add(5 * time.Second)
		for ft.loading(snap) {
			if time.Now().After(deadline) {
				t.Fatal("still loading")
			}
			time.Sleep(time.Millisecond)
		}
		if sp := ft.at(snap); ft.noBase || len(sp) != 1 || snap.Text().String()[sp[0][0]:sp[0][1]] != "B\n" {
			t.Fatalf("painted %v (by parts %v), want B's line", sp, ft.noBase)
		}
	})
	t.Run("not held: read fails", func(t *testing.T) {
		var ft fileTint
		ft.read = func(context.Context) ([]byte, error) { return nil, errors.New("pruned") }
		snap := buffer.New(rope.FromString("x\n"), buffer.Options{}).Snapshot()
		ft.diffAt(snap)
		deadline := time.Now().Add(5 * time.Second)
		for ft.loading(snap) {
			if time.Now().After(deadline) {
				t.Fatal("loading for good after the base could not be read")
			}
			time.Sleep(time.Millisecond)
		}
		if !ft.noBase {
			t.Fatal("not painted by its parts")
		}
	})
}

// shownBlanks is reviewdoc.ShownBlanks, its fast path for lines only put
// in among them.
func TestTintShownBlanksAsReviewdoc(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	alpha := []byte("ab \t\n\r")
	for range 5000 {
		var old, neu []byte
		for range rng.IntN(3) * rng.IntN(12) {
			old = append(old, alpha[rng.IntN(len(alpha))])
		}
		for range rng.IntN(40) {
			neu = append(neu, alpha[rng.IntN(len(alpha))])
		}
		o1, n1 := shownBlanks(old, neu)
		o2, n2 := reviewdoc.ShownBlanks(old, neu)
		if !slices.Equal(o1, o2) || !slices.Equal(n1, n2) {
			t.Fatalf("shownBlanks(%q, %q) = %v %v, ShownBlanks %v %v", old, neu, o1, n1, o2, n2)
		}
	}
}

// A ghost's excerpt paints no removed rows (the front's ruling 12-04),
// but a build dropped before its commit leaves a shared excerpt as it was:
// still painting the file's diff (review BIG4 on R117 A, its premise watched
// the bug itself).
func TestTintGhostDroppedBuildKeepsRemoved(t *testing.T) {
	oldA := "package a\n\nfunc A() int {\n\tx := 1 // OLD\n\ty := 2 // KEEP\n\treturn x + y\n}\n"
	newA := "package a\n\nfunc A() int {\n\tx := 9 // NEW\n\ty := 2 // KEEP\n\treturn x + y\n}\n"
	oldFiles, new1, new2 := map[string]string{"a.go": oldA}, map[string]string{"a.go": newA}, map[string]string{"a.go": oldA}
	for i := 1; i <= 4; i++ {
		n := fmt.Sprintf("z%d.go", i)
		oldFiles[n] = fmt.Sprintf("package z%d\n\nfunc F%d() int { return 1 }\n", i, i)
		new1[n] = fmt.Sprintf("package z%d\n\nfunc F%d() int { return 2 }\n", i, i)
		new2[n] = new1[n]
	}
	doc1, doc2 := buildReviewDocMulti(t, oldFiles, new1, true), buildReviewDocMulti(t, oldFiles, new2, true)
	setup := func() (*Source, *view.Document, view.ItemID) {
		docs := map[string]*view.Document{}
		for name, body := range new1 {
			d := view.NewDocument(body, buffer.Options{})
			t.Cleanup(d.Close)
			docs[name] = d
		}
		src := New(&memBuffers{docs: docs})
		t.Cleanup(src.Close)
		src.Update(doc1, tintOpts(tintTheme()))
		snap := src.Current()
		for i := range snap.Len() {
			if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == docs["a.go"] {
				return src, docs["a.go"], it.ID
			}
		}
		t.Fatal("premise: a.go's excerpt not shown")
		return nil, nil, 0
	}
	ghostOpts := tintOpts(tintTheme())
	// the steps a build of doc2 with a.go a ghost takes to its commit
	src, _, id := setup()
	ghostOpts.Reader = id
	shared := src.Current().liveOf(id)
	src.Begin(doc2, ghostOpts)
	steps := 1
	for ; !src.Step(64, 0); steps++ {
		if steps > 1000 {
			t.Fatal("premise: the build never ends")
		}
	}
	if steps < 2 {
		t.Fatal("premise: the build ends in one step: nothing to drop before its commit")
	}
	red := func(lv *excerpt) int {
		win, ok := lv.Window(lv.Doc.Buf.Snapshot())
		if !ok {
			t.Fatal("premise: no window")
		}
		return len(win.Blocks)
	}
	if len(src.ghosts) != 1 || len(src.ghosts[0].lives) != 1 || src.ghosts[0].lives[0] != shared || red(shared) != 0 {
		t.Fatal("premise: the committed ghost's excerpt paints removed rows")
	}
	// the same build dropped one step before its commit
	src, vd, id := setup()
	ghostOpts.Reader = id
	src.Begin(doc2, ghostOpts)
	for range steps - 1 {
		if src.Step(64, 0) {
			t.Fatal("premise: committed early")
		}
	}
	src.Drop()
	lv := src.Current().liveOf(id)
	if lv == nil || lv.Removed == nil || red(lv) == 0 {
		t.Fatal("a dropped build's ghost took the shown excerpt's removed rows from the file's diff")
	}
	_ = vd
}

// A stepped build whose first item of a file is made "loading…" (its base
// read off the UI goroutine: a file the change set did not hold) and whose
// later item finds the diff known: the first is made again once the build
// ends, never "loading…" for good (review BIG2 on R117 A, its premise on a
// file the change set holds, which no longer reads).
func TestTintSteppedBuildItemNotLoadingForGood(t *testing.T) {
	oldSrc := "package p\n\nfunc First() int {\n\treturn 1\n}\n\n" + strings.Repeat("// pad\n", 20) + "func Second() int {\n\treturn 2\n}\n"
	newSrc := "package p\n\nfunc First() int {\n\treturn 10\n}\n\n" + strings.Repeat("// pad\n", 20) + "func Second() int {\n\treturn 20\n}\n"
	doc, vd, bufs := buildReviewDocSplit(t, "p.go", oldSrc, newSrc, true)
	if len(doc.Items) < 2 {
		t.Fatalf("premise: %d items in p.go, want 2", len(doc.Items))
	}
	for _, fc := range doc.Ledger.ChangeSet.Files {
		if fc.NewPath == "p.go" {
			fc.Old.Data = nil // too large for the change set to hold: read through Options.Base
		}
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	gate, done := make(chan struct{}), make(chan struct{}, 1)
	src.Wake = func() {
		select {
		case done <- struct{}{}:
		default:
		}
	}
	opts := tintOpts(tintTheme())
	opts.Base = &BaseText{Key: "pinned", Read: func(ctx context.Context, _ string, _ int64) ([]byte, error) {
		select {
		case <-gate:
			return []byte(oldSrc), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	src.Begin(doc, opts)
	started := false
	for range 200 {
		if src.Step(64, 0) {
			t.Fatal("premise: the build ended before an item of p.go was made loading")
		}
		if src.bd != nil && src.bd.b.tints[vd] != nil && src.bd.b.tints[vd].job != nil {
			started = true
			break
		}
	}
	if !started {
		t.Fatal("premise: no base read started")
	}
	close(gate)
	deadline := time.Now().Add(5 * time.Second)
	for !src.bd.b.tints[vd].job.done.Load() {
		if time.Now().After(deadline) {
			t.Fatal("premise: the read did not land")
		}
		time.Sleep(time.Millisecond)
	}
	for !src.Step(1<<20, 0) {
	}
	if names := src.SettleTints(); len(names) > 0 {
		src.Patch(doc, opts, Change{Tail: -1, Names: names})
	}
	snap := src.Current()
	for i := range snap.Len() {
		if it := snap.Item(i); it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadItem {
			for _, c := range it.Head.Cells {
				if strings.Contains(c.Text, "loading") {
					t.Fatalf("an item says %q after the build ended and the diff landed", c.Text)
				}
			}
		}
	}
}
