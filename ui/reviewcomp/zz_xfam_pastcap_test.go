package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func xfamSnapSummary(doc *reviewdoc.Doc, s *Snapshot) string {
	var b strings.Builder
	for _, it := range doc.Items {
		id, ok := s.Head(it.Content)
		if !ok {
			fmt.Fprintf(&b, "%s (%v): no head\n", it.NewPath, it.Decls)
			continue
		}
		i, ok := s.Index(id)
		if !ok {
			fmt.Fprintf(&b, "%s (%v): head not indexed\n", it.NewPath, it.Decls)
			continue
		}
		var words []string
		for _, c := range s.Item(i).Head.Cells {
			if c.Text != "" {
				words = append(words, c.Text)
			}
		}
		fmt.Fprintf(&b, "%s (%v) past=%v pastCopy=%v needsGuard=%v head=%q\n",
			it.NewPath, it.Decls, s.IsPastCap(it.Content), s.IsPastCapCopy(it.Content), s.NeedsTabGuard(it.Content), strings.Join(words, "|"))
	}
	return b.String()
}

func xfamDirty(t *testing.T, d *view.Document) {
	t.Helper()
	s := d.Buf.Snapshot()
	n := s.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: "// unsaved\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !d.Modified() {
		t.Fatal("premise: document not modified after edit")
	}
}

func xfamItemOrder(doc *reviewdoc.Doc) []string {
	var out []string
	for _, r := range doc.Rows {
		if ir, ok := r.(*reviewdoc.ItemRow); ok {
			out = append(out, ir.Item.NewPath)
		}
	}
	return out
}

// TestZZXfamReorderNonCountedPastCap: a clean file whose item did not call
// b.file before the cap (look-alike letters, invalid UTF-8, or a binary file
// in Code) is not recorded in seg.counts. When a reload moves a counted file
// above it, PatchReload accepts because sameLive never sees the non-counted
// file (and if its segment is remade while Waiting, project.go:2544 skips
// OverCap when prev.pastCap is false). Patched keeps IsPastCap=false and the
// old copy label, while a rebuild puts it past the cap (IsPastCap=true, and
// "over 1 files" for line-part items).
func TestZZXfamReorderNonCountedPastCap(t *testing.T) {
	cases := []struct {
		name     string
		file     string
		oldText  string
		nowText  string
		waiting  bool
		markAlso bool
	}{
		{
			name:    "lookalike_reused",
			file:    "m_look.go",
			oldText: "package p\n\nfunc look() int { return 0 }\n",
			nowText: "package p\n\nfunc look() int { return 0 } // a\u0430\n",
		},
		{
			name:     "lookalike_remade_prev_not_past",
			file:     "m_look.go",
			oldText:  "package p\n\nfunc look() int { return 0 }\n",
			nowText:  "package p\n\nfunc look() int { return 0 } // a\u0430\n",
			waiting:  true,
			markAlso: true,
		},
		{
			name:    "invalid_utf8_reused",
			file:    "m_utf8.go",
			oldText: "package p\n\nfunc bad() int { return 0 }\n",
			nowText: "package p\n\nfunc bad() int { return 0 } // \xff\xfe\n",
		},
		{
			name:    "binary_code_reused",
			file:    "m_bin.go",
			oldText: "package p\n\nfunc bin() int { return 0 }\n",
			nowText: "\x00\x02new",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			old := map[string]string{
				tc.file: tc.oldText,
				"a0.go": "package p\n\nfunc Exported0() error {\n\tif err := work(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc helper() int { return 0 }\n",
			}
			now := map[string]string{
				tc.file: tc.nowText,
				"a0.go": "package p\n\nfunc Exported0() error {\n\tif err := work(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc helper() int { return 1 }\n",
			}
			if tc.waiting {
				old["z_wait_test.go"] = sbBody("z_wait_test.go", false)
				now["z_wait_test.go"] = sbBody("z_wait_test.go", true)
			}
			bufs := &memBuffers{docs: map[string]*view.Document{
				"a0.go": view.NewDocument(now["a0.go"], buffer.Options{}),
			}}
			if tc.waiting {
				bufs.docs["z_wait_test.go"] = view.NewDocument(now["z_wait_test.go"], buffer.Options{})
			}
			if d, err := view.NewDocumentBytes([]byte(now[tc.file]), buffer.Options{}); err == nil {
				bufs.docs[tc.file] = d
			}
			t.Cleanup(func() {
				for _, d := range bufs.docs {
					d.Close()
				}
			})
			opts := Options{MaxFiles: 1}
			doc1 := buildReviewDocWithDeletes(t, old, now)
			ord1 := xfamItemOrder(doc1)
			if len(ord1) < 2 || ord1[0] != tc.file || ord1[1] != "a0.go" {
				t.Fatalf("premise: initial order %v, want [%s a0.go ...]", ord1, tc.file)
			}
			patched := New(bufs)
			t.Cleanup(patched.Close)
			s1 := patched.Update(doc1, opts)
			for _, it := range doc1.Items {
				if it.NewPath == tc.file && s1.IsPastCap(it.Content) {
					t.Fatalf("premise: %s is already past cap before reorder", tc.file)
				}
			}
			if tc.waiting && !patched.mb.Waiting() {
				t.Fatal("premise: expected Waiting() == true")
			}

			// a0.go gains multiple Decisions signals (API change + error handling + nolint),
			// moving above tc.file in SectionCode.
			now["a0.go"] = "package p\n\n//nolint:all\nfunc Exported0(x int) error {\n\t_ = work()\n\treturn nil\n}\n\nfunc helper() int { return 0 }\n"
			bufs.docs["a0.go"].Close()
			bufs.docs["a0.go"] = view.NewDocument(now["a0.go"], buffer.Options{})
			store := reviewdoc.NewMemStore()
			sess2 := pnrDoc(t, store, old, now)
			if tc.markAlso {
				for _, it := range sess2.Doc().Items {
					if it.NewPath == tc.file {
						if err := sess2.Mark(it.Content); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			doc2 := sess2.Doc()
			ord2 := xfamItemOrder(doc2)
			if len(ord2) < 2 || ord2[0] != "a0.go" {
				t.Fatalf("premise: reloaded order %v, want a0.go first", ord2)
			}

			_, ok := patched.PatchReload(opts, PlanReload(doc1, doc2))
			if !ok {
				patched.Update(doc2, opts)
			}

			whole := New(bufs)
			t.Cleanup(whole.Close)
			want := xfamSnapSummary(doc2, whole.Update(doc2, opts))
			got := xfamSnapSummary(doc2, patched.Current())
			if got != want {
				t.Errorf("patch accepted=%v; patched disagrees with rebuild:\npatched:\n%srebuilt:\n%s", ok, got, want)
			}
		})
	}
}

// TestZZXfamCleanSplitFileMarkPatchFlipsPastCap: a 100% clean file (no unsaved
// edits) has two items split across the MaxFiles=1 boundary: Item 1 before b.go
// (look-alike letters, not counted, IsPastCap=false) and Item 2 after b.go
// (past the cap, setting donePastSet["a.go"]=true). Marking Item 1 via Patch
// hits PatchCap -> donePastSet["a.go"]==true and flips Item 1 to IsPastCap=true
// and "over 1 files", disagreeing with a rebuild.
func TestZZXfamCleanSplitFileMarkPatchFlipsPastCap(t *testing.T) {
	old := map[string]string{
		"a.go": "package p\n\nfunc ExportedA() int { return 0 }\n\nfunc helperA() int { return 0 }\n",
		"b.go": "package p\n\nfunc ExportedB() int { return 0 }\n",
	}
	now := map[string]string{
		"a.go": "package p\n\nfunc ExportedA(x int) int { return 0 } // a\u0430\n\nfunc helperA() int { return 1 }\n",
		"b.go": "package p\n\nfunc ExportedB(x int) int { return 1 }\n",
	}
	bufs := &memBuffers{docs: map[string]*view.Document{
		"a.go": view.NewDocument(now["a.go"], buffer.Options{}),
		"b.go": view.NewDocument(now["b.go"], buffer.Options{}),
	}}
	t.Cleanup(func() {
		for _, d := range bufs.docs {
			d.Close()
		}
	})
	opts := Options{MaxFiles: 1}
	store := reviewdoc.NewMemStore()
	sess := pnrDoc(t, store, old, now)
	doc1 := sess.Doc()
	ord := xfamItemOrder(doc1)
	if len(ord) != 3 || ord[0] != "a.go" || ord[1] != "b.go" || ord[2] != "a.go" {
		t.Fatalf("premise: order %v, want [a.go b.go a.go]", ord)
	}
	var item1 *reviewdoc.Item
	for _, r := range doc1.Rows {
		if ir, ok := r.(*reviewdoc.ItemRow); ok && ir.Item.NewPath == "a.go" {
			item1 = ir.Item
			break
		}
	}
	patched := New(bufs)
	t.Cleanup(patched.Close)
	s1 := patched.Update(doc1, opts)
	if s1.IsPastCap(item1.Content) {
		t.Fatal("premise: a.go item 1 is already past cap")
	}

	if err := sess.Mark(item1.Content); err != nil {
		t.Fatal(err)
	}
	doc2 := sess.Doc()
	rows, tail, sinceOK := doc2.Since(doc1.Gen())
	if !sinceOK {
		t.Fatal("premise: doc2.Since failed")
	}
	ok := patched.Patch(doc2, opts, Change{Rows: rows, Tail: tail})
	if !ok {
		patched.Update(doc2, opts)
	}

	whole := New(bufs)
	t.Cleanup(whole.Close)
	want := xfamSnapSummary(doc2, whole.Update(doc2, opts))
	got := xfamSnapSummary(doc2, patched.Current())
	if got != want {
		t.Errorf("Patch accepted=%v; patched disagrees with rebuild:\npatched:\n%srebuilt:\n%s", ok, got, want)
	}
}

// TestZZXfamCarveOutFileModifiedMissedByLiveSetSame: a clean file placed past
// the cap by PatchReload's placeable carve-out (hidden char or CRLF-only) is
// never recorded in mbuf.Builder's donePastSet. When the user later makes
// unsaved edits in that file, LiveSetSame still returns true:
//   - a subsequent Patch (e.g. marking another file) succeeds while leaving the
//     carve-out file's head saying "over 1 files" (or missing its live badge),
//     whereas a rebuild makes it live (head "hidden characters" / badge shown).
//   - when the file was already in doneOver (binary -> hidden/CRLF), even a
//     subsequent PatchReload succeeds because sameLive checks
//     OverPlaced(n) == (live >= max), which is true == true.
func TestZZXfamCarveOutFileModifiedMissedByLiveSetSame(t *testing.T) {
	t.Run("Patch_after_carveout_hidden", func(t *testing.T) {
		old := map[string]string{
			"c00.go":    sbBody("c00.go", false),
			"c01.go":    sbBody("c01.go", false),
			"z_test.go": sbBody("z_test.go", false),
		}
		now := map[string]string{
			"c00.go":    sbBody("c00.go", true),
			"c01.go":    sbBody("c01.go", true),
			"z_test.go": sbBody("z_test.go", false),
		}
		bufs := &memBuffers{docs: map[string]*view.Document{
			"c00.go":    view.NewDocument(now["c00.go"], buffer.Options{}),
			"c01.go":    view.NewDocument(now["c01.go"], buffer.Options{}),
			"z_test.go": view.NewDocument(now["z_test.go"], buffer.Options{}),
		}}
		t.Cleanup(func() {
			for _, d := range bufs.docs {
				d.Close()
			}
		})
		opts := Options{MaxFiles: 1}
		doc1 := buildReviewDocWithDeletes(t, old, now)
		patched := New(bufs)
		t.Cleanup(patched.Close)
		patched.Update(doc1, opts)

		// Reload 1: z_test.go gets a hidden char and is placed via the carve-out.
		now["z_test.go"] = prvHidden("z_test.go")
		bufs.docs["z_test.go"].Close()
		bufs.docs["z_test.go"] = view.NewDocument(now["z_test.go"], buffer.Options{})
		store := reviewdoc.NewMemStore()
		sess2 := pnrDoc(t, store, old, now)
		doc2 := sess2.Doc()
		if _, ok := patched.PatchReload(opts, PlanReload(doc1, doc2)); !ok {
			t.Fatalf("premise: carve-out PatchReload refused: %s", patched.Refusal())
		}

		// User types unsaved edits into z_test.go, then marks c00.go (Patch).
		xfamDirty(t, bufs.docs["z_test.go"])
		var c00 *reviewdoc.Item
		for _, it := range doc2.Items {
			if it.NewPath == "c00.go" {
				c00 = it
				break
			}
		}
		if err := sess2.Mark(c00.Content); err != nil {
			t.Fatal(err)
		}
		doc3 := sess2.Doc()
		rows, tail, _ := doc3.Since(doc2.Gen())
		ok := patched.Patch(doc3, opts, Change{Rows: rows, Tail: tail})
		if !ok {
			patched.Update(doc3, opts)
		}

		whole := New(bufs)
		t.Cleanup(whole.Close)
		want := xfamSnapSummary(doc3, whole.Update(doc3, opts))
		got := xfamSnapSummary(doc3, patched.Current())
		if got != want {
			t.Errorf("Patch accepted=%v; patched disagrees with rebuild:\npatched:\n%srebuilt:\n%s", ok, got, want)
		}
	})

	t.Run("PatchReload_after_doneOver_to_carveout_hidden", func(t *testing.T) {
		old := map[string]string{
			"c00.go":    sbBody("c00.go", false),
			"c01.go":    sbBody("c01.go", false),
			"z_test.go": sbBody("z_test.go", false),
		}
		now := map[string]string{
			"c00.go":    sbBody("c00.go", true),
			"c01.go":    sbBody("c01.go", true),
			"z_test.go": "\x00\x01bin", // binary -> OverCapPlace sets doneOver["z_test.go"]=true
		}
		bufs := &memBuffers{docs: map[string]*view.Document{
			"c00.go":    view.NewDocument(now["c00.go"], buffer.Options{}),
			"c01.go":    view.NewDocument(now["c01.go"], buffer.Options{}),
			"z_test.go": view.NewDocument(now["z_test.go"], buffer.Options{}),
		}}
		t.Cleanup(func() {
			for _, d := range bufs.docs {
				d.Close()
			}
		})
		opts := Options{MaxFiles: 1}
		doc1 := buildReviewDocWithDeletes(t, old, now)
		patched := New(bufs)
		t.Cleanup(patched.Close)
		patched.Update(doc1, opts)
		if !patched.mb.OverPlaced("z_test.go") {
			t.Fatal("premise: z_test.go not OverPlaced")
		}

		// Reload 1: z_test.go (clean) becomes hidden-char-only -> carve-out accepts.
		now["z_test.go"] = prvHidden("z_test.go")
		bufs.docs["z_test.go"].Close()
		bufs.docs["z_test.go"] = view.NewDocument(now["z_test.go"], buffer.Options{})
		doc2 := buildReviewDocWithDeletes(t, old, now)
		if _, ok := patched.PatchReload(opts, PlanReload(doc1, doc2)); !ok {
			t.Fatalf("premise: carve-out PatchReload refused: %s", patched.Refusal())
		}

		// User types unsaved edits into z_test.go, then c00.go changes on disk.
		xfamDirty(t, bufs.docs["z_test.go"])
		now["c00.go"] = sbBody("c00.go", true) + "// agent edit\n"
		bufs.docs["c00.go"].Close()
		bufs.docs["c00.go"] = view.NewDocument(now["c00.go"], buffer.Options{})
		doc3 := buildReviewDocWithDeletes(t, old, now)
		_, ok := patched.PatchReload(opts, PlanReload(doc2, doc3))
		if !ok {
			patched.Update(doc3, opts)
		}

		whole := New(bufs)
		t.Cleanup(whole.Close)
		want := xfamSnapSummary(doc3, whole.Update(doc3, opts))
		got := xfamSnapSummary(doc3, patched.Current())
		if got != want {
			t.Errorf("PatchReload accepted=%v; patched disagrees with rebuild:\npatched:\n%srebuilt:\n%s", ok, got, want)
		}
	})

	t.Run("PatchReload_after_doneOver_to_carveout_crlf_badge", func(t *testing.T) {
		old := map[string]string{
			"c00.go":    sbBody("c00.go", false),
			"c01.go":    sbBody("c01.go", false),
			"z_test.go": sbBody("z_test.go", false),
		}
		now := map[string]string{
			"c00.go":    sbBody("c00.go", true),
			"c01.go":    sbBody("c01.go", true),
			"z_test.go": "\x00\x01bin", // binary -> OverCapPlace sets doneOver["z_test.go"]=true
		}
		bufs := &memBuffers{docs: map[string]*view.Document{
			"c00.go":    view.NewDocument(now["c00.go"], buffer.Options{}),
			"c01.go":    view.NewDocument(now["c01.go"], buffer.Options{}),
			"z_test.go": view.NewDocument(now["z_test.go"], buffer.Options{}),
		}}
		t.Cleanup(func() {
			for _, d := range bufs.docs {
				d.Close()
			}
		})
		opts := Options{MaxFiles: 1}
		doc1 := buildReviewDocWithDeletes(t, old, now)
		patched := New(bufs)
		t.Cleanup(patched.Close)
		patched.Update(doc1, opts)
		if !patched.mb.OverPlaced("z_test.go") {
			t.Fatal("premise: z_test.go not OverPlaced")
		}

		// Reload 1: z_test.go (clean) becomes CRLF-only -> badgeTint carve-out accepts.
		now["z_test.go"] = prvCRLF("z_test.go")
		bufs.docs["z_test.go"].Close()
		bufs.docs["z_test.go"] = view.NewDocument(now["z_test.go"], buffer.Options{})
		doc2 := buildReviewDocWithDeletes(t, old, now)
		if _, ok := patched.PatchReload(opts, PlanReload(doc1, doc2)); !ok {
			t.Fatalf("premise: CRLF carve-out PatchReload refused: %s", patched.Refusal())
		}

		// User types unsaved edits into z_test.go, then c00.go changes on disk.
		xfamDirty(t, bufs.docs["z_test.go"])
		now["c00.go"] = sbBody("c00.go", true) + "// agent edit\n"
		bufs.docs["c00.go"].Close()
		bufs.docs["c00.go"] = view.NewDocument(now["c00.go"], buffer.Options{})
		doc3 := buildReviewDocWithDeletes(t, old, now)
		_, ok := patched.PatchReload(opts, PlanReload(doc2, doc3))
		if !ok {
			patched.Update(doc3, opts)
		}

		whole := New(bufs)
		t.Cleanup(whole.Close)
		whole.Update(doc3, opts)
		settle(t, patched, doc3, opts)
		settle(t, whole, doc3, opts)
		want := cbrBadges(whole.Current(), "z_test.go")
		got := cbrBadges(patched.Current(), "z_test.go")
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("PatchReload accepted=%v; z_test.go badges patched=%q rebuilt=%q", ok, got, want)
		}
	})
}

// TestZZXfamRefusedPatchReloadMutatesCapState: PatchReload promises "It reports
// false, changing nothing, when it cannot". Because PatchFile mutates mbuf's
// done/doneCounted/doneUncounted/held in place as segments are built, a
// PatchReload that binds one new clean file and then refuses on a second file
// leaves the builder's cap state permanently mutated for subsequent checks
// (e.g. while a sliced rebuild is under way).
func TestZZXfamRefusedPatchReloadMutatesCapState(t *testing.T) {
	old := map[string]string{
		"a.go": sbBody("a.go", false),
		"b.go": sbBody("b.go", false),
		"c.go": sbBody("c.go", false),
		"d.go": sbBody("d.go", false),
	}
	now := map[string]string{
		"a.go": sbBody("a.go", true),
		"b.go": sbBody("b.go", true),
		"c.go": sbBody("c.go", false),
		"d.go": sbBody("d.go", false),
	}
	bufs := &memBuffers{docs: map[string]*view.Document{
		"a.go": view.NewDocument(now["a.go"], buffer.Options{}),
		"b.go": view.NewDocument(now["b.go"], buffer.Options{}),
		"c.go": view.NewDocument(now["c.go"], buffer.Options{}),
		"d.go": view.NewDocument(now["d.go"], buffer.Options{}),
	}}
	t.Cleanup(func() {
		for _, d := range bufs.docs {
			d.Close()
		}
	})
	xfamDirty(t, bufs.docs["b.go"]) // uncounted in initial build (doneCounted = 1)
	opts := Options{MaxFiles: 3}
	doc1 := buildReviewDocWithDeletes(t, old, now)
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, opts)

	// Reload adds two new clean files c.go and d.go: c.go passes PatchCap (1+0+1 < 3)
	// and calls PatchFile (mutating doneCounted to 2 and adding c.go to done),
	// then d.go fails PatchCap (2+0+1 < 3 is false), refusing PatchReload.
	now["c.go"] = sbBody("c.go", true)
	now["d.go"] = sbBody("d.go", true)
	bufs.docs["c.go"].Close()
	bufs.docs["d.go"].Close()
	bufs.docs["c.go"] = view.NewDocument(now["c.go"], buffer.Options{})
	bufs.docs["d.go"] = view.NewDocument(now["d.go"], buffer.Options{})
	doc2 := buildReviewDocWithDeletes(t, old, now)
	if _, ok := src.PatchReload(opts, PlanReload(doc1, doc2)); ok {
		t.Fatal("premise: expected PatchReload to be refused")
	}
	if src.mb.Placed("c.go") || src.mb.LivePlaced("c.go") {
		t.Errorf("refused PatchReload mutated mbuf cap state: Placed(c.go)=%v LivePlaced(c.go)=%v",
			src.mb.Placed("c.go"), src.mb.LivePlaced("c.go"))
	}
	// Saving b.go would leave doneCounted(1)+gone(1) < 3 on the shown snapshot,
	// but the leaked doneCounted(2) makes LiveSetSame return false.
	bufs.docs["b.go"].Close()
	bufs.docs["b.go"] = view.NewDocument(now["b.go"], buffer.Options{})
	if !src.mb.LiveSetSame(nil) {
		t.Errorf("refused PatchReload corrupted doneCounted so LiveSetSame returned false on the unchanged snapshot")
	}
}
