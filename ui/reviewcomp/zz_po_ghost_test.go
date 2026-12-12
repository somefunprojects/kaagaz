package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZPOGhostOfUnpaintedCopySurvivesSecondReload checks that a ghost left
// from an unpainted copy (past-cap or deleted) keeps its deferred TextWindow
// across a second reload while it remains unpainted and undismissed.
//
// In builder.ghost(), b.out.liveOf[id] is never populated for the ghost's
// excerpt, and an unpainted copy is not in s.live. On the second reload,
// b.liveAt(lv.key) checks b.live, s.live, and s.cur.liveOf(id) — all miss —
// so b.ghost() skips the excerpt and drops the ghost's code item completely.
func TestZZPOGhostOfUnpaintedCopySurvivesSecondReload(t *testing.T) {
	for _, tc := range []struct {
		name     string
		oldFiles map[string]string
		new1     map[string]string
		new2     map[string]string
		new3     map[string]string
		target   string
		maxFiles int
	}{
		{
			name:     "past_cap_copy",
			oldFiles: map[string]string{"a_cap.txt": "1\n", "b_keep.txt": "k1\n", "z_copy.txt": "old\n"},
			new1:     map[string]string{"a_cap.txt": "2\n", "b_keep.txt": "k2\n", "z_copy.txt": "new\n"},
			new2:     map[string]string{"a_cap.txt": "2\n", "b_keep.txt": "k2\n", "z_copy.txt": "old\n"},
			new3:     map[string]string{"a_cap.txt": "2\n", "b_keep.txt": "k3\n", "z_copy.txt": "old\n"},
			target:   "z_copy.txt",
			maxFiles: 1,
		},
		{
			name:     "deleted_file",
			oldFiles: map[string]string{"a_keep.txt": "1\n", "b_keep.txt": "k1\n", "gone.txt": "bye1\nbye2\n"},
			new1:     map[string]string{"a_keep.txt": "2\n", "b_keep.txt": "k2\n", "gone.txt": "\x00gone"},
			new2:     map[string]string{"a_keep.txt": "2\n", "b_keep.txt": "k2\n", "gone.txt": "bye1\nbye2\n"},
			new3:     map[string]string{"a_keep.txt": "2\n", "b_keep.txt": "k3\n", "gone.txt": "bye1\nbye2\n"},
			target:   "gone.txt",
			maxFiles: 64,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc1 := buildReviewDocWithDeletes(t, tc.oldFiles, tc.new1)
			doc2 := buildReviewDocWithDeletes(t, tc.oldFiles, tc.new2)
			doc3 := buildReviewDocWithDeletes(t, tc.oldFiles, tc.new3)
			docs := map[string]*view.Document{}
			for k, v := range tc.new1 {
				if v != "\x00gone" {
					d := view.NewDocument(v, buffer.Options{})
					t.Cleanup(d.Close)
					docs[k] = d
				}
			}
			src := New(&memBuffers{docs: docs})
			t.Cleanup(src.Close)
			opts := tintOpts(tintTheme())
			opts.MaxFiles = tc.maxFiles
			src.Update(doc1, opts)

			items := findFileTextItems(src.Current(), tc.target)
			if len(items) != 1 || items[0].Text.Doc != nil {
				t.Fatalf("premise: %s should be unpainted before ghost reload", tc.target)
			}
			opts.Reader = items[0].ID
			src.Update(doc2, opts)

			findGhostText := func(snap *Snapshot) *view.TextItem {
				for i := range snap.Len() {
					it := snap.Item(i)
					if snap.ItemOf(it.ID) == nil && it.Kind == view.TextWindow && it.Text != nil {
						return it.Text
					}
				}
				return nil
			}
			if gt := findGhostText(src.Current()); gt == nil || gt.Doc != nil || gt.EnsureDoc == nil {
				t.Fatalf("premise: expected unpainted ghost TextWindow after doc2, got %+v", gt)
			}

			// Second reload (another file changed, ghost still undismissed and unpainted).
			src.Update(doc3, opts)
			if got := ownedCopyCount(src); got != 0 {
				t.Fatalf("second reload of unpainted ghost materialized %d copy Documents, want 0", got)
			}
			gt := findGhostText(src.Current())
			if gt == nil {
				t.Fatalf("ghost of unpainted copy %s lost its TextWindow item on second reload", tc.target)
			}
			if gt.EnsureDoc == nil {
				t.Fatalf("ghost TextWindow after second reload has nil EnsureDoc")
			}
			d := gt.EnsureDoc()
			if d == nil || gt.Window == nil {
				t.Fatal("EnsureDoc on ghost after second reload returned nil")
			}
		})
	}
}

// TestZZPODroppedGhostBuildKeepsUnpaintedCopyRemovedRows checks that a sliced
// build creating a ghost of an unpainted copy does not mutate lv.Removed to
// noRemoved before commit. Because an unpainted copy is not in s.live,
// builder.ghost()'s `if b.s.live[lv.key] == lv` check is false and immediately
// overwrites lv.Removed = noRemoved; if the build is dropped (or while it runs),
// painting the live non-ghost copy in s.Current() shows zero removed rows.
func TestZZPODroppedGhostBuildKeepsUnpaintedCopyRemovedRows(t *testing.T) {
	oldFiles := map[string]string{
		"a_keep.txt": "keep1\n",
		"gone.txt":   "bye1\nbye2\nbye3\nbye4\nbye5\n",
	}
	new1 := map[string]string{
		"a_keep.txt": "keep2\n",
		"gone.txt":   "\x00gone",
	}
	new2 := map[string]string{
		"a_keep.txt": "keep2\n",
		"gone.txt":   "bye1\nbye2\nbye3\nbye4\nbye5\n", // restored -> becomes ghost in doc2
	}
	doc1 := buildReviewDocWithDeletes(t, oldFiles, new1)
	doc2 := buildReviewDocWithDeletes(t, oldFiles, new2)
	dKeep := view.NewDocument("keep2\n", buffer.Options{})
	t.Cleanup(dKeep.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_keep.txt": dKeep}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Update(doc1, opts)

	items := findFileTextItems(src.Current(), "gone.txt")
	if len(items) != 1 || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: gone.txt should be unpainted deferred copy, got %+v", items)
	}

	// Start a sliced build of doc2 with Reader on gone.txt so builder.ghost() runs
	// for gone.txt's unpainted excerpt, then drop the build before commit.
	opts2 := opts
	opts2.Reader = items[0].ID
	src.Begin(doc2, opts2)
	for !src.Step(1, 0) {
		if src.bd != nil && src.bd.phase > passRows {
			break
		}
	}
	if !src.Building() {
		t.Fatal("premise: sliced build finished before we could drop it")
	}
	src.Drop()

	// doc1 is still current; gone.txt is NOT a ghost. Painting it must still
	// show its 5 removed rows.
	curItems := findFileTextItems(src.Current(), "gone.txt")
	if len(curItems) != 1 {
		t.Fatalf("premise: gone.txt missing from doc1 after Drop")
	}
	d := curItems[0].Text.EnsureDoc()
	if d == nil || curItems[0].Text.Window == nil {
		t.Fatal("EnsureDoc failed on gone.txt after dropped ghost build")
	}
	win, ok := curItems[0].Text.Window(d.Buf.Snapshot())
	if !ok {
		t.Fatal("Window returned !ok for gone.txt after dropped ghost build")
	}
	removed := 0
	for _, blk := range win.Blocks {
		if !blk.Note {
			removed += len(blk.Lines)
		}
	}
	if removed != 5 {
		t.Fatalf("dropped ghost build wiped lv.Removed on live unpainted deleted file: got %d removed rows, want 5", removed)
	}
}
