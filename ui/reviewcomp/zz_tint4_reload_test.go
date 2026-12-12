package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func buildReviewDocMulti(t *testing.T, oldFiles, newFiles map[string]string, splitGo bool) *reviewdoc.Doc {
	t.Helper()
	root := t.TempDir()
	for name, content := range oldFiles {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	baseID := gitCommitBase(t, root)
	// Replace tree with newFiles.
	for name := range oldFiles {
		if _, ok := newFiles[name]; !ok {
			_ = os.Remove(filepath.Join(root, filepath.FromSlash(name)))
		}
	}
	for name, content := range newFiles {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	if splitGo {
		cs = gounits.Split(cs)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// MUST BE TRUE (design: a whole-file diff off the UI thread is cancelled when
// a reload replaces or drops the tint): big.txt has an in-flight recompute
// (unknown == true, said == true, shown as "loading…") and keep.txt is also
// in the review. A reload via PatchReload drops big.txt (reverted on disk).
// finishPatch only stops and removes tints where !t.unknown && !t.said, so
// big.txt's in-flight diff is never cancelled and its tint leaks in s.tints.
func TestZZTint4PatchReloadRemovedLoadingFileStopsRecompute(t *testing.T) {
	var oldBig, newBig strings.Builder
	for i := range 60000 {
		fmt.Fprintf(&oldBig, "line_%05d\n", i)
		if i == 10 {
			fmt.Fprintf(&newBig, "added_%05d\n", i)
		} else {
			fmt.Fprintf(&newBig, "line_%05d\n", i)
		}
	}
	oldKeep := "k0\nk1\nk2\n"
	newKeep := "k0\nk1_changed\nk2\n"

	doc1 := buildReviewDocMulti(t,
		map[string]string{"big.txt": oldBig.String(), "keep.txt": oldKeep},
		map[string]string{"big.txt": newBig.String(), "keep.txt": newKeep},
		false,
	)
	// Pre-build doc2 and its reload plan so PatchReload runs immediately after
	// big.txt starts its background diff, while the job is still in flight.
	doc2 := buildReviewDocMulti(t,
		map[string]string{"big.txt": oldBig.String(), "keep.txt": oldKeep},
		map[string]string{"big.txt": oldBig.String(), "keep.txt": newKeep},
		false,
	)
	plan := PlanReload(doc1, doc2)
	vdBig := view.NewDocument(newBig.String(), buffer.Options{})
	t.Cleanup(vdBig.Close)
	vdKeep := view.NewDocument(newKeep, buffer.Options{})
	t.Cleanup(vdKeep.Close)
	bufs := &memBuffers{docs: map[string]*view.Document{"big.txt": vdBig, "keep.txt": vdKeep}}

	th := tintTheme()
	opts := tintOpts(th)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, opts)

	// Make a >128 KB edit in big.txt so its tint becomes unknown and starts a job.
	s0 := vdBig.Buf.Snapshot()
	text := s0.Text().String()
	at := strings.Index(text, "line_00020\n")
	cs, err := change.New(s0.Text().Len(), change.Replace{
		Start: at,
		End:   len(text),
		Text:  strings.ReplaceAll(text[at:], "line_", "LINE_"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vdBig.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	names := src.SettleTints()
	ft := src.tints[vdBig]
	if ft == nil || !ft.unknown || !ft.said || ft.job == nil || len(names) == 0 {
		t.Fatalf("premise: big.txt tint did not enter unknown+loading (ft=%v names=%v)", ft, names)
	}
	if !src.Patch(doc1, opts, Change{Tail: -1, Names: names}) {
		t.Fatalf("premise: loading patch refused: %q", src.Refusal())
	}
	j := ft.job

	// Reload via PatchReload with big.txt reverted (no longer in the review), keep.txt unchanged.
	if _, ok := src.PatchReload(opts, plan); !ok {
		t.Fatalf("premise: PatchReload refused: %q", src.Refusal())
	}
	if j.ctx.Err() == nil {
		t.Errorf("PatchReload removed big.txt while its recompute was in flight, but the job was not cancelled")
	}
	if _, still := src.tints[vdBig]; still {
		t.Errorf("PatchReload removed big.txt, but its fileTint remained in s.tints")
	}
}

// MUST BE TRUE (fileTint.at contract: "An older snapshot has none: nothing is
// said of it"; a completed whole-file diff must settle the file): if a
// whole-file diff job completes for rev R and Decor/at is queried with an
// older snapshot (rev < R) before at(snapR), land runs before the r < t.rev
// guard, clears t.job, sets t.failedRev = R, and discards the result —
// permanently stalling the file in unknown ("loading…") at rev R.
func TestZZTint4OldSnapAfterJobDoneStallsTint(t *testing.T) {
	var old, neu strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&old, "line_%05d\n", i)
		if i == 10 {
			fmt.Fprintf(&neu, "added_%05d\n", i)
		} else {
			fmt.Fprintf(&neu, "line_%05d\n", i)
		}
	}
	doc1, vd, bufs := buildReviewDocSplit(t, "big.txt", old.String(), neu.String(), false)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, tintOpts(th))

	oldSnap := vd.Buf.Snapshot()
	text := oldSnap.Text().String()
	at := strings.Index(text, "line_00020\n")
	cs, err := change.New(oldSnap.Text().Len(), change.Replace{
		Start: at,
		End:   len(text),
		Text:  strings.ReplaceAll(text[at:], "line_", "LINE_"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: oldSnap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	src.SettleTints()
	ft := src.tints[vd]
	if ft == nil || !ft.unknown || ft.job == nil {
		t.Fatal("premise: big.txt did not start a background diff")
	}
	j := ft.job
	deadline := time.Now().Add(10 * time.Second)
	for !j.done.Load() {
		if time.Now().After(deadline) {
			t.Fatal("premise: background diff did not finish")
		}
		time.Sleep(time.Millisecond)
	}

	// Query with the older snapshot before settling at the current snapshot.
	if spans := ft.at(oldSnap); spans != nil {
		t.Fatalf("premise: expected nil spans for older snapshot, got %v", spans)
	}
	// Now settle at the current snapshot: the tint must settle (unknown == false),
	// not stay stuck in unknown forever with no job running.
	src.SettleTints()
	if ft.unknown && ft.job == nil {
		t.Errorf("fileTint permanently stalled in unknown (badge=%q, rev=%d) after an older snapshot query landed between job completion and SettleTints",
			ft.badge(), vd.Buf.Snapshot().Rev())
	}
}
