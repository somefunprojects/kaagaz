package reviewcomp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/view"
)

// TestDiffKnownReportsSettledStates verifies Source.DiffKnown across all
// termination paths: held base read (false while blocked, true after),
// failed base read (noBase -> true, no base highlight), and failed diff (failedRes -> true).
func TestDiffKnownReportsSettledStates(t *testing.T) {
	firstTextID := func(t *testing.T, src *Source) view.ItemID {
		t.Helper()
		snap := src.Current()
		for i := range snap.Len() {
			if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil {
				return it.ID
			}
		}
		t.Fatal("premise: no TextWindow item")
		return 0
	}

	t.Run("held_base_read_then_ready", func(t *testing.T) {
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", "a\nold\nb\n", "a\nnew\nb\n", false)
		doc.Ledger.ChangeSet.Files[0].Old.Data = nil
		doc.Ledger.ChangeSet.Files[0].Old.Size = int64(len("a\nold\nb\n"))

		gate := make(chan struct{})
		woke := make(chan struct{}, 4)
		src := New(bufs)
		t.Cleanup(src.Close)
		src.Wake = func() {
			select {
			case woke <- struct{}{}:
			default:
			}
		}
		opts := tintOpts(tintTheme())
		opts.Base = &BaseText{Key: "held-ok", Read: func(ctx context.Context, _ string, _ int64) ([]byte, error) {
			select {
			case <-gate:
				return []byte("a\nold\nb\n"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
		src.Update(doc, opts)
		id0 := firstTextID(t, src)
		bs := vd.Buf.Snapshot()
		if known, _ := src.DiffKnown(id0, bs); known {
			t.Fatal("DiffKnown returned true while base read was held")
		}
		close(gate)
		select {
		case <-woke:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for tint wake")
		}
		if names := src.SettleTints(); len(names) > 0 {
			src.Patch(doc, opts, Change{Tail: -1, Names: names})
		}
		id := firstTextID(t, src)
		if known, hasBase := src.DiffKnown(id, bs); !known || !hasBase {
			t.Fatalf("DiffKnown after base read = (%v, %v), want (true, true)", known, hasBase)
		}
	})

	t.Run("failed_base_read_noBase_is_done", func(t *testing.T) {
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", "a\nold\nb\n", "a\nnew\nb\n", false)
		doc.Ledger.ChangeSet.Files[0].Old.Data = nil
		doc.Ledger.ChangeSet.Files[0].Old.Size = int64(len("a\nold\nb\n"))

		gate := make(chan struct{})
		woke := make(chan struct{}, 4)
		src := New(bufs)
		t.Cleanup(src.Close)
		src.Wake = func() {
			select {
			case woke <- struct{}{}:
			default:
			}
		}
		src.BlockHighlight = func(d *view.Document, baseLine, rows int) [2]int {
			if d == vd && baseLine == 1 && rows == 1 {
				return [2]int{0, 1}
			}
			return [2]int{}
		}
		opts := tintOpts(tintTheme())
		opts.Base = &BaseText{Key: "held-err", Read: func(ctx context.Context, _ string, _ int64) ([]byte, error) {
			select {
			case <-gate:
				return nil, errors.New("boom")
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
		src.Update(doc, opts)
		id0 := firstTextID(t, src)
		bs := vd.Buf.Snapshot()
		if known, _ := src.DiffKnown(id0, bs); known {
			t.Fatal("DiffKnown returned true while base read was held")
		}
		close(gate)
		select {
		case <-woke:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for tint wake")
		}
		names := src.SettleTints()
		if len(names) > 0 {
			src.Patch(doc, opts, Change{Tail: -1, Names: names})
		}
		bs = vd.Buf.Snapshot()
		id := firstTextID(t, src)
		if known, hasBase := src.DiffKnown(id, bs); !known || hasBase {
			t.Fatalf("DiffKnown after failed base read = (%v, %v), want (true, false)", known, hasBase)
		}
		// noBase leaves focus blocks unhighlighted (walk falls back to anchor).
		snap := src.Current()
		idx, _ := snap.Index(id)
		win, ok := snap.Item(idx).Text.Window(bs)
		if !ok || len(win.Blocks) != 1 || win.Blocks[0].Highlight != ([2]int{}) {
			t.Fatalf("noBase focus block highlight: ok=%v blocks=%+v, want [0 0]", ok, win.Blocks)
		}
	})

	t.Run("failed_diff_failedRes_is_done", func(t *testing.T) {
		withDiff(t, func(context.Context, *bytetext.Text, *bytetext.Text, diffcore.Options) (diffcore.Result, error) {
			return diffcore.Result{}, errors.New("diffcore failed")
		})
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", "a\nold\nb\n", "a\nnew\nb\n", false)
		woke := make(chan struct{}, 4)
		src := New(bufs)
		t.Cleanup(src.Close)
		src.Wake = func() {
			select {
			case woke <- struct{}{}:
			default:
			}
		}
		opts := tintOpts(tintTheme())
		src.Update(doc, opts)
		id0 := firstTextID(t, src)
		if known, _ := src.DiffKnown(id0, nil); !known {
			select {
			case <-woke:
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for failed diff wake")
			}
		}
		names := src.SettleTints()
		if len(names) > 0 {
			src.Patch(doc, opts, Change{Tail: -1, Names: names})
		}
		bs := vd.Buf.Snapshot()
		id := firstTextID(t, src)
		if known, _ := src.DiffKnown(id, bs); !known {
			t.Fatal("DiffKnown still false after failed diff (failedRes must count as done)")
		}
		snap := src.Current()
		idx, _ := snap.Index(id)
		win, ok := snap.Item(idx).Text.Window(bs)
		if !ok || len(win.Blocks) != 0 {
			t.Fatalf("failedRes should have 0 removed blocks, got ok=%v blocks=%d", ok, len(win.Blocks))
		}
	})
}
