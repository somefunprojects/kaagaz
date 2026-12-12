package reviewcomp

import (
	"context"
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

// alwaysPanics models a real panic bug inside diffcore.Diff: it panics on any
// call, including the in-frame call where o.MaxCost > 0.
func alwaysPanics(context.Context, *bytetext.Text, *bytetext.Text, diffcore.Options) (diffcore.Result, error) {
	panic("forced diffcore panic on any call")
}

// BIG: fileTint.diffAt calls diffFile(..., tintSyncCost) directly on the UI
// goroutine without safego recovery whenever t.cheap(snap) is true (any file
// up to tintSyncMax/tintFrameMax, i.e. almost every source file). A panic in
// diffcore.Diff therefore escapes unrecovered on the UI goroutine instead of
// reporting via OnPanic and painting failedRes (every line green, no red rows,
// head badge "diff failed").
func TestZZInxInFramePanicDoesNotCrash(t *testing.T) {
	withDiff(t, alwaysPanics)
	old := lines(40, "line %d\n")
	neu := strings.Replace(old, "line 20\n", "LINE 20\n", 1)

	doc, vd, bufs := buildReviewDocSplit(t, "f.txt", old, neu, false)
	opts := tintOpts(tintTheme())
	src := New(bufs)
	var panics atomic.Int32
	src.OnPanic = func(string, any, []byte) { panics.Add(1) }
	t.Cleanup(src.Close)

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("in-frame diffcore panic escaped unrecovered on UI goroutine: %v", r)
		}
	}()

	src.Update(doc, opts)
	settle := func() *fileTint {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if names := src.SettleTints(); len(names) > 0 {
				src.Patch(doc, opts, Change{Tail: -1, Names: names})
			}
			ft := src.tints[vd]
			if ft != nil && !ft.loading(vd.Buf.Snapshot()) {
				if names := src.SettleTints(); len(names) > 0 {
					src.Patch(doc, opts, Change{Tail: -1, Names: names})
				}
				return ft
			}
			if time.Now().After(deadline) {
				t.Fatal("stuck loading after in-frame panic")
			}
			time.Sleep(time.Millisecond)
		}
	}

	ft := settle()
	if ft.noBase {
		t.Fatal("fell back to noBase/parts after panic")
	}
	snap := vd.Buf.Snapshot()
	added, removed := painted(ft, snap)
	if len(added) != 40 || len(removed) != 0 {
		t.Errorf("got %d added lines and %d removed rows, want 40 and 0", len(added), len(removed))
	}
	if ft.badge() != badgeFailed {
		t.Errorf("badge = %q, want %q", ft.badge(), badgeFailed)
	}
	if panics.Load() == 0 {
		t.Errorf("OnPanic was not called for in-frame panic")
	}

	// Next edit with a working diff must diff again and clear the badge.
	testDiff.Store(nil)
	text := snap.Text().String()
	at := strings.Index(text, "line 30\n")
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: at, End: at + len("line 30\n"), Text: "LINE 30\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	ft = settle()
	added, removed = painted(ft, vd.Buf.Snapshot())
	if !slices.Equal(added, []string{"LINE 20\n", "LINE 30\n"}) || !slices.Equal(removed, []string{"line 20", "line 30"}) {
		t.Errorf("after edit: added=%q removed=%q", added, removed)
	}
	if ft.badge() != "" {
		t.Errorf("badge = %q after exact diff, want empty", ft.badge())
	}
}

// BIG: On a past-cap copy, lv.ensure() calls t.loading(doc.Buf.Snapshot())
// while holding src.mu.Lock() without defer src.mu.Unlock(). An in-frame panic
// in diffcore.Diff therefore escapes EnsureDoc unrecovered AND leaves Source.mu
// permanently locked, deadlocking any subsequent Source call (Current, Patch,
// Close) even if an outer guard recovers the panic.
func TestZZInxPastCapInFramePanicDeadlocksMu(t *testing.T) {
	oldLive := "package a\n\nfunc Cap() int {\n\treturn 1\n}\n"
	newLive := "package a\n\nfunc Cap() int {\n\treturn 2 //nolint\n}\n"
	oldCopy := lines(20, "copy %d\n")
	newCopy := strings.Replace(oldCopy, "copy 10\n", "COPY 10\n", 1)

	doc := buildReviewDocWithDeletes(t,
		map[string]string{"a_live.go": oldLive, "z_copy.txt": oldCopy},
		map[string]string{"a_live.go": newLive, "z_copy.txt": newCopy},
	)
	dLive, err := view.NewDocumentBytes([]byte(newLive), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dLive.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_live.go": dLive}})
	var panics atomic.Int32
	src.OnPanic = func(string, any, []byte) { panics.Add(1) }
	opts := Options{MaxFiles: 1}
	snap := src.Update(doc, opts)

	items := findFileTextItems(snap, "z_copy.txt")
	if len(items) == 0 || items[0].Text == nil || items[0].Text.EnsureDoc == nil {
		src.Close()
		t.Fatal("premise: expected deferred past-cap copy for z_copy.txt")
	}

	withDiff(t, alwaysPanics)
	var copyDoc *view.Document
	var escaped any
	func() {
		defer func() { escaped = recover() }()
		copyDoc = items[0].Text.EnsureDoc()
	}()
	if escaped != nil {
		done := make(chan struct{})
		go func() {
			_ = src.Current()
			close(done)
		}()
		select {
		case <-done:
			src.Close()
			t.Fatalf("EnsureDoc panicked unrecovered: %v", escaped)
		case <-time.After(200 * time.Millisecond):
			t.Fatalf("EnsureDoc panicked unrecovered (%v) AND permanently deadlocked Source.mu", escaped)
		}
	}
	t.Cleanup(src.Close)
	if copyDoc == nil {
		t.Fatal("EnsureDoc returned nil")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if names := src.SettleTints(); len(names) > 0 {
			src.Patch(doc, opts, Change{Tail: -1, Names: names})
		}
		if ft := src.tints[copyDoc]; ft != nil && !ft.loading(copyDoc.Buf.Snapshot()) {
			if names := src.SettleTints(); len(names) > 0 {
				src.Patch(doc, opts, Change{Tail: -1, Names: names})
			}
			if ft.badge() != badgeFailed {
				t.Errorf("past-cap copy badge = %q, want %q", ft.badge(), badgeFailed)
			}
			added, removed := painted(ft, copyDoc.Buf.Snapshot())
			if len(added) != 20 || len(removed) != 0 {
				t.Errorf("past-cap copy painted %d added, %d removed; want 20, 0", len(added), len(removed))
			}
			if panics.Load() == 0 {
				t.Errorf("OnPanic was not called")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("past-cap copy stuck loading")
		}
		time.Sleep(time.Millisecond)
	}
}
