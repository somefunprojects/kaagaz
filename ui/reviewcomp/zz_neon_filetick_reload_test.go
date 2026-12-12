package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

func ftFileHeadOf(t *testing.T, s *Snapshot, title string) view.HeadCell {
	t.Helper()
	for i := 0; i < s.Len(); i++ {
		it := s.Item(i)
		if it.Head != nil && it.Head.Kind == view.HeadFile {
			if ri := s.ItemOf(it.ID); ri != nil && ri.Header.Title == title {
				return fileBox(t, s, i)
			}
		}
	}
	t.Fatalf("no file head for %q", title)
	return view.HeadCell{}
}

// BIG: PatchReload builds repl with nil segs (segRepl{k0, k1}) and passes it
// to refoldHeads, making refoldHeads a complete no-op on every patched reload.
// Whenever segment 0 of a multi-segment file is reused while segment 1 changes
// mark state on PatchReload (e.g. an in-flight mark/unmark racing with a
// background PlanReload, or reloaded marks on unchanged bytes), the file
// header's tick box goes stale in both directions.
func TestZZNeonFileTickPatchReloadStaleBox(t *testing.T) {
	t.Run("in_flight_tick_leaves_stale_done", func(t *testing.T) {
		sess, bufs := tickSession(t, 5)
		doc0 := sess.Doc()
		var first4 []reviewdoc.ContentID
		for _, it := range doc0.Items[:4] {
			first4 = append(first4, it.Content)
		}
		if _, err := sess.MarkAll(first4); err != nil {
			t.Fatal(err)
		}
		from := sess.Doc()
		to, err := reviewdoc.Build(from.Ledger, from.Marks, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		plan := PlanReload(from, to)

		src := New(bufs)
		t.Cleanup(src.Close)
		src.Update(from, Options{})
		// User ticks item 4 while PlanReload is in flight.
		if err := sess.Mark(from.Items[4].Content); err != nil {
			t.Fatal(err)
		}
		patchTo(t, src, sess)
		if box := ftFileHeadOf(t, src.Current(), "f.txt"); box.Mark != view.MarkDone {
			t.Fatalf("premise: after ticking item 4, file box = %v, want done", box.Mark)
		}
		if _, ok := src.PatchReload(Options{}, plan); !ok {
			t.Fatalf("premise: PatchReload refused: %s", src.Refusal())
		}
		if to.Items[4].State == reviewdoc.Reviewed {
			t.Fatal("premise: to's item 4 should be unreviewed")
		}
		if box := ftFileHeadOf(t, src.Current(), "f.txt"); box.Mark != view.MarkOpen {
			t.Errorf("after PatchReload with item 4 unreviewed: file box = %v, want open", box.Mark)
		}
	})

	t.Run("in_flight_untick_leaves_stale_open", func(t *testing.T) {
		sess, bufs := tickSession(t, 5)
		doc0 := sess.Doc()
		var all5 []reviewdoc.ContentID
		for _, it := range doc0.Items {
			all5 = append(all5, it.Content)
		}
		if _, err := sess.MarkAll(all5); err != nil {
			t.Fatal(err)
		}
		from := sess.Doc()
		to, err := reviewdoc.Build(from.Ledger, from.Marks, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		plan := PlanReload(from, to)

		src := New(bufs)
		t.Cleanup(src.Close)
		src.Update(from, Options{})
		// User unticks item 4 while PlanReload is in flight.
		if err := sess.Unmark(from.Items[4].Content); err != nil {
			t.Fatal(err)
		}
		patchTo(t, src, sess)
		if box := ftFileHeadOf(t, src.Current(), "f.txt"); box.Mark != view.MarkOpen {
			t.Fatalf("premise: after unticking item 4, file box = %v, want open", box.Mark)
		}
		if _, ok := src.PatchReload(Options{}, plan); !ok {
			t.Fatalf("premise: PatchReload refused: %s", src.Refusal())
		}
		for i, it := range to.Items {
			if it.State != reviewdoc.Reviewed {
				t.Fatalf("premise: to's item %d state = %v, want Reviewed", i, it.State)
			}
		}
		if box := ftFileHeadOf(t, src.Current(), "f.txt"); box.Mark != view.MarkDone {
			t.Errorf("after PatchReload with all 5 items reviewed: file box = %v, want done", box.Mark)
		}
	})

	t.Run("reloaded_marks_leave_stale_done_and_open", func(t *testing.T) {
		sess, bufs := tickSession(t, 5)
		doc0 := sess.Doc()
		var all5 []reviewdoc.ContentID
		for _, it := range doc0.Items {
			all5 = append(all5, it.Content)
		}
		if _, err := sess.MarkAll(all5); err != nil {
			t.Fatal(err)
		}
		allDoneDoc := sess.Doc()
		// Build a reload doc with item 4's mark removed (same file bytes).
		var marks4 []reviewdoc.Mark
		for _, m := range allDoneDoc.Marks {
			if m.Content != doc0.Items[4].Content {
				marks4 = append(marks4, m)
			}
		}
		fourDoneDoc, err := reviewdoc.Build(allDoneDoc.Ledger, marks4, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}

		// 1) All 5 done -> reload drops item 4's mark: seg 0 reused with stale MarkDone.
		src := New(bufs)
		t.Cleanup(src.Close)
		src.Update(allDoneDoc, Options{})
		if _, ok := src.PatchReload(Options{}, PlanReload(allDoneDoc, fourDoneDoc)); !ok {
			t.Fatalf("premise: PatchReload refused: %s", src.Refusal())
		}
		if box := ftFileHeadOf(t, src.Current(), "f.txt"); box.Mark != view.MarkOpen {
			t.Errorf("after reload dropped item 4's mark: file box = %v, want open", box.Mark)
		}

		// 2) Reverse: 4 of 5 done -> reload restores item 4's mark: seg 0 reused with stale MarkOpen.
		src2 := New(bufs)
		t.Cleanup(src2.Close)
		src2.Update(fourDoneDoc, Options{})
		if _, ok := src2.PatchReload(Options{}, PlanReload(fourDoneDoc, allDoneDoc)); !ok {
			t.Fatalf("premise: reverse PatchReload refused: %s", src2.Refusal())
		}
		if box := ftFileHeadOf(t, src2.Current(), "f.txt"); box.Mark != view.MarkDone {
			t.Errorf("after reload restored item 4's mark: file box = %v, want done", box.Mark)
		}
	})
}
