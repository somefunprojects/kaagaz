package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func insertTop(t *testing.T, doc *view.Document, text string) {
	t.Helper()
	snap := doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
}

// TestZZNeonMarkingNonExactSegmentUncountsLiveFileAndMakesItReadOnly:
// File a.go has 5 items (> segItems=4): segment 0 (items 0..3) has normal live
// excerpts (so a.go is counted in mbuf.Builder.done), while segment 1 (item 4)
// has a non-exact change (a zero-width space, rendered as a read-only copy,
// never calling b.file("a.go") yet still recording "a.go" in seg.names).
// When item 4 is marked during a reload of unrelated file b.go, PatchReload
// reuses segment 0 and rebuilds segment 1, sees !b.counted["a.go"], and
// uncounts "a.go" even though segment 0 still shows live excerpts of "a.go".
// On the very next mark on item 0, PatchCap treats "a.go" as past MaxFiles,
// turning items 0..3 into read-only copies ("more than 64 files") in a 2-file review.
func TestZZNeonMarkingNonExactSegmentUncountsLiveFileAndMakesItReadOnly(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	makeA := func(changed bool) string {
		var b strings.Builder
		b.WriteString("package p\n\n")
		for h := 0; h < segItems+1; h++ {
			fmt.Fprintf(&b, "func F%d() int {\n", h)
			for l := 0; l < 10; l++ {
				if changed && l == 5 {
					if h == segItems {
						// Non-exact line (hidden U+200B): rendered as a read-only copy.
						fmt.Fprintf(&b, "\treturn %d // \u200bhidden\n", h)
					} else {
						fmt.Fprintf(&b, "\treturn %d // changed\n", h)
					}
				} else {
					fmt.Fprintf(&b, "\t_ = %d\n", l)
				}
			}
			b.WriteString("\treturn 0\n}\n\n")
		}
		return b.String()
	}
	write("a.go", makeA(false))
	write("b.go", "package p\n\nfunc B() int { return 1 }\n")

	baseID := gitCommitBase(t, root)
	aText := makeA(true)
	bText1 := "package p\n\nfunc B() int { return 2 }\n"
	write("a.go", aText)
	write("b.go", bText1)

	loadLedger := func() *ledger.Ledger {
		cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}

	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), loadLedger(), reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{"a.go": aText, "b.go": bText1}
	bufs := &lazyMemBuffers{t: t, texts: texts, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range bufs.docs {
			vd.Close()
		}
	})

	patched, whole := New(bufs), New(bufs)
	t.Cleanup(patched.Close)
	t.Cleanup(whole.Close)

	o := Options{}
	doc0 := sess.Doc()
	patched.Update(doc0, o)
	whole.Update(doc0, o)

	// Find the non-exact copy item (F4, in Decisions) and a live item (F0, in Logic) of a.go.
	var copyItem, liveItem *reviewdoc.Item
	for _, it := range doc0.Items {
		if it.NewPath != "a.go" {
			continue
		}
		if it.Lane == reviewdoc.Decisions {
			copyItem = it
		} else if liveItem == nil {
			liveItem = it
		}
	}
	if copyItem == nil || liveItem == nil {
		t.Fatalf("premise: expected both a Decisions (non-exact copy) and Logic (live) item in a.go (copy=%v, live=%v)", copyItem != nil, liveItem != nil)
	}
	if len(patched.Current().LiveItems()) == 0 {
		t.Fatal("premise: a.go should have live items initially")
	}

	// Simulate an in-flight reload of unrelated file b.go that took `from = doc0`
	// while the user marks copyItem (non-exact segment of a.go) on the UI thread.
	from := doc0
	if err := sess.Mark(copyItem.Content); err != nil {
		t.Fatal(err)
	}
	doc0Marked := sess.Doc()
	rows, tail, ok := doc0Marked.Since(doc0.Gen())
	if !ok || !patched.Patch(doc0Marked, o, Change{Rows: rows, Tail: tail}) {
		t.Fatalf("premise: mark of copyItem patch failed (%q)", patched.Refusal())
	}
	whole.Update(doc0Marked, o)

	// Reload of b.go completes: PlanReload(from, doc1). Because copyItem was marked
	// since `from`, copyItem's segment is dirty and rebuilt (calling no b.file("a.go"))
	// while liveItem's segment is reused -> PatchReload uncounts "a.go"!
	bText2 := "package p\n\nfunc B() int { return 3 }\n"
	write("b.go", bText2)
	texts["b.go"] = bText2
	if vd := bufs.docs["b.go"]; vd != nil {
		vd.Close()
		bufs.docs["b.go"] = view.NewDocument(bText2, buffer.Options{})
	}
	if err := sess.ReloadWith(loadLedger(), nil); err != nil {
		t.Fatal(err)
	}
	plan := PlanReload(from, sess.Doc())
	if _, ok := patched.PatchReload(o, plan); !ok {
		t.Fatalf("premise: PatchReload refused: %q", patched.Refusal())
	}
	doc1 := plan.To()
	whole.Update(doc1, o)

	// Now user marks liveItem (in a.go's reused live segment).
	if err := sess.Mark(liveItem.Content); err != nil {
		t.Fatal(err)
	}
	doc2 := sess.Doc()
	rows, tail, ok = doc2.Since(doc1.Gen())
	if !ok || !patched.Patch(doc2, o, Change{Rows: rows, Tail: tail}) {
		t.Fatalf("premise: mark of liveItem patch failed (%q)", patched.Refusal())
	}
	whole.Update(doc2, o)

	if got, want := len(patched.Current().LiveItems()), len(whole.Current().LiveItems()); got != want {
		t.Fatalf("in a 2-file review, marking live item after PatchReload turned a.go's live segment into read-only copies: patched has %d live items, fresh rebuild has %d", got, want)
	}
	if got, want := dumpShown(patched.Current()), dumpShown(whole.Current()); got != want {
		t.Fatalf("patched snapshot differs from fresh rebuild")
	}
}

// TestZZNeonMarkingModifiedFileBreaksFileCapOnNextNewFile:
// With MaxFiles=2, 2 clean files and 1 file with unsaved edits are all live
// (unsaved files do not count against MaxFiles). Repeatedly marking/unmarking
// the modified file calls mbuf.Builder.PatchFile, whose else-if branch
// decrements doneCounted every time on an already-uncounted modified file.
// When an agent then edits a 4th clean file, PatchReload shows it live instead
// of as a read-only copy past MaxFiles, differing from a fresh rebuild.
func TestZZNeonMarkingModifiedFileBreaksFileCapOnNextNewFile(t *testing.T) {
	fx := newFixture(t, 4, 2)
	// Start with files 0, 1, 2 changed; file 3 clean (unchanged).
	for i := 0; i < 3; i++ {
		fx.ver[i][0] = 1
		fx.ver[i][1] = 0
		fx.extra[i] = false
		s := fx.write(i)
		fx.bufs.texts[fx.name(i)] = s
	}
	fx.ver[3][0], fx.ver[3][1], fx.extra[3] = 0, 0, false
	fx.bufs.texts[fx.name(3)] = fx.write(3)
	if err := fx.sess.ReloadWith(fx.ledger(), nil); err != nil {
		t.Fatal(err)
	}

	// Open file 0 and give it an unsaved edit (Modified() == true).
	docFile0, err := fx.bufs.Acquire(fx.name(0))
	if err != nil {
		t.Fatal(err)
	}
	insertTop(t, docFile0, "// unsaved edit\n")
	if !docFile0.Modified() {
		t.Fatal("premise: file 0 must be Modified()")
	}

	patched, whole := New(fx.bufs), New(fx.bufs)
	t.Cleanup(patched.Close)
	t.Cleanup(whole.Close)

	o := Options{MaxFiles: 2}
	doc := fx.sess.Doc()
	patched.Update(doc, o)
	whole.Update(doc, o)

	// Mark and unmark file 0's item twice: each Patch calls PatchFile on the
	// already-modified file, corrupting doneCounted downward.
	var item0 *reviewdoc.Item
	for _, it := range doc.Items {
		if it.NewPath == fx.name(0) {
			item0 = it
			break
		}
	}
	if item0 == nil {
		t.Fatal("premise: file 0 has an item")
	}
	for round := 0; round < 2; round++ {
		if err := fx.sess.Mark(item0.Content); err != nil {
			t.Fatal(err)
		}
		next := fx.sess.Doc()
		rows, tail, ok := next.Since(doc.Gen())
		if !ok || !patched.Patch(next, o, Change{Rows: rows, Tail: tail}) {
			t.Fatalf("premise: mark patch %d failed (%q)", round, patched.Refusal())
		}
		doc = next

		if err := fx.sess.Unmark(item0.Content); err != nil {
			t.Fatal(err)
		}
		next = fx.sess.Doc()
		rows, tail, ok = next.Since(doc.Gen())
		if !ok || !patched.Patch(next, o, Change{Rows: rows, Tail: tail}) {
			t.Fatalf("premise: unmark patch %d failed (%q)", round, patched.Refusal())
		}
		doc = next
	}

	// Agent now modifies clean file 3 (a 3rd clean file, exceeding MaxFiles=2).
	fx.ver[3][0] = 1
	s3 := fx.write(3)
	fx.bufs.texts[fx.name(3)] = s3
	from := fx.sess.Doc()
	if err := fx.sess.ReloadWith(fx.ledger(), nil); err != nil {
		t.Fatal(err)
	}
	plan := PlanReload(from, fx.sess.Doc())
	if _, ok := patched.PatchReload(o, plan); !ok {
		patched.Update(plan.To(), o)
	}
	doc = plan.To()

	whole.Update(doc, o)
	if got, want := len(patched.Current().LiveItems()), len(whole.Current().LiveItems()); got != want {
		t.Fatalf("after marking modified file and adding a 3rd clean file with MaxFiles=2: patched has %d live items (exceeded MaxFiles cap), fresh rebuild has %d", got, want)
	}
	if got, want := dumpShown(patched.Current()), dumpShown(whole.Current()); got != want {
		t.Fatalf("after marking a modified file and adding a clean file past MaxFiles=2, patched snapshot differs from fresh rebuild")
	}
}

// TestZZNeonUnsavedEditInPastCapFileStaysReadOnlyAfterOtherFileReloads:
// With MaxFiles=2 and 3 changed files, file 2 starts past the cap as a read-only
// copy. The user opens file 2 and makes an unsaved edit (Modified()==true), so a
// fresh rebuild shows file 2 live. When an agent edits file 0, PatchReload reuses
// file 2's segment because seg.docs is empty for past-cap copies, leaving file 2
// stuck as a read-only copy hiding the user's unsaved edit.
func TestZZNeonUnsavedEditInPastCapFileStaysReadOnlyAfterOtherFileReloads(t *testing.T) {
	fx := newFixture(t, 3, 2)
	for i := 0; i < 3; i++ {
		fx.ver[i][0], fx.ver[i][1], fx.extra[i] = 1, 0, false
		fx.bufs.texts[fx.name(i)] = fx.write(i)
	}
	if err := fx.sess.ReloadWith(fx.ledger(), nil); err != nil {
		t.Fatal(err)
	}

	patched, whole := New(fx.bufs), New(fx.bufs)
	t.Cleanup(patched.Close)
	t.Cleanup(whole.Close)

	o := Options{MaxFiles: 2}
	doc0 := fx.sess.Doc()
	patched.Update(doc0, o)
	whole.Update(doc0, o)

	// Find which file is shown past MaxFiles (read-only copy).
	var pastFile string
	snap0 := patched.Current()
	for i := 0; i < snap0.Len(); i++ {
		it := snap0.Item(i)
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Path == "" {
			if rv := snap0.ItemOf(it.ID); rv != nil && rv.NewPath != "" {
				pastFile = rv.NewPath
				break
			}
		}
	}
	if pastFile == "" {
		t.Fatal("premise: expected one file past MaxFiles=2")
	}
	var otherIdx int
	for i := 0; i < 3; i++ {
		if fx.name(i) != pastFile {
			otherIdx = i
			break
		}
	}

	// User opens pastFile and makes an unsaved edit.
	vd, err := fx.bufs.Acquire(pastFile)
	if err != nil {
		t.Fatal(err)
	}
	insertTop(t, vd, "// user unsaved edit\n")
	if !vd.Modified() {
		t.Fatal("premise: pastFile must be Modified()")
	}

	// Agent edits a different file.
	fx.ver[otherIdx][0]++
	s := fx.write(otherIdx)
	fx.bufs.texts[fx.name(otherIdx)] = s
	if od := fx.bufs.docs[fx.name(otherIdx)]; od != nil {
		od.Close()
		fx.bufs.docs[fx.name(otherIdx)] = view.NewDocument(s, buffer.Options{})
	}
	from := fx.sess.Doc()
	if err := fx.sess.ReloadWith(fx.ledger(), nil); err != nil {
		t.Fatal(err)
	}
	plan := PlanReload(from, fx.sess.Doc())
	if _, ok := patched.PatchReload(o, plan); !ok {
		t.Skipf("PatchReload refused (%q); bug only triggers when PatchReload accepts", patched.Refusal())
	}

	doc1 := plan.To()
	whole.Update(doc1, o)
	if got, want := len(patched.Current().LiveItems()), len(whole.Current().LiveItems()); got != want {
		t.Fatalf("after user edited past-cap file %q and agent edited another file, patched has %d live items (past-cap file stayed read-only) while fresh rebuild has %d", pastFile, got, want)
	}
	if got, want := dumpShown(patched.Current()), dumpShown(whole.Current()); got != want {
		t.Fatalf("after user edited past-cap file %q and agent edited another file, patched snapshot differs from fresh rebuild", pastFile)
	}
}

// TestZZNeonCollapsedPlaceholderLapsedCountAttributedToWrongLane:
// When a non-Decisions lane (e.g. Changes) has a collapsed Placeholder row
// containing a lapsed item, builder.row fails to set seg.lane = ph.Lane (it
// stays 0 = Decisions). On PatchReload, the Placeholder's lapsed count is added
// to Decisions instead of Changes, giving both lane headers wrong Lapsed counts.
func TestZZNeonCollapsedPlaceholderLapsedCountAttributedToWrongLane(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// File A: normal Go file (Changes lane). File B: another Go file (Changes lane).
	// File C: test file (Tests lane) — we'll also include a Decisions item via an
	// exported API change or two distinct lanes.
	write("a.go", "package p\n\nfunc Alpha() int { return 1 }\n")
	write("b.go", "package p\n\nfunc Beta() int { return 1 }\n")
	write("c_test.go", "package p\n\nfunc TestC() {}\n")

	baseID := gitCommitBase(t, root)
	write("a.go", "package p\n\nfunc Alpha() int { return 2 }\n")
	write("b.go", "package p\n\nfunc Beta() int { return 2 }\n")
	write("c_test.go", "package p\n\nfunc TestC() { _ = 1 }\n")

	loadLedger := func() *ledger.Ledger {
		cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}

	store := reviewdoc.NewMemStore()
	// First mark c_test.go while expanded, then open with c_test.go collapsed
	// after an agent edits c_test.go so the collapsed Placeholder holds a lapsed mark.
	uncollapsed, err := reviewdoc.Open(store, loadLedger(), reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var testItem *reviewdoc.Item
	for _, it := range uncollapsed.Doc().Items {
		if it.NewPath == "c_test.go" {
			testItem = it
			break
		}
	}
	if testItem == nil {
		t.Fatal("premise: expected an item for c_test.go")
	}
	if err := uncollapsed.Mark(testItem.Content); err != nil {
		t.Fatal(err)
	}

	// Now edit c_test.go and open with c_test.go collapsed so its Placeholder has Lapsed=1.
	write("c_test.go", "package p\n\nfunc TestC() { _ = 2 }\n")
	collapseTests := func(it *reviewdoc.Item) bool { return it.NewPath == "c_test.go" }
	sess, err := reviewdoc.Open(store, loadLedger(), reviewdoc.Options{Collapse: collapseTests})
	if err != nil {
		t.Fatal(err)
	}
	doc0 := sess.Doc()
	var phLane reviewdoc.Section
	for _, r := range doc0.Rows {
		if ph, ok := r.(*reviewdoc.Placeholder); ok && ph.Lapsed > 0 {
			phLane = ph.Section
		}
	}
	if phLane == 0 {
		t.Fatalf("premise: expected Placeholder with Lapsed > 0 (rows=%#v)", doc0.Rows)
	}

	texts := map[string]string{
		"a.go":      "package p\n\nfunc Alpha() int { return 2 }\n",
		"b.go":      "package p\n\nfunc Beta() int { return 2 }\n",
		"c_test.go": "package p\n\nfunc TestC() { _ = 2 }\n",
	}
	bufs := &lazyMemBuffers{t: t, texts: texts, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range bufs.docs {
			vd.Close()
		}
	})

	patched, whole := New(bufs), New(bufs)
	t.Cleanup(patched.Close)
	t.Cleanup(whole.Close)

	o := Options{}
	patched.Update(doc0, o)
	whole.Update(doc0, o)

	// Agent edits a.go (unrelated file); reload runs PatchReload.
	newA := "package p\n\nfunc Alpha() int { return 3 }\n"
	write("a.go", newA)
	texts["a.go"] = newA
	if vd := bufs.docs["a.go"]; vd != nil {
		vd.Close()
		bufs.docs["a.go"] = view.NewDocument(newA, buffer.Options{})
	}
	from := sess.Doc()
	if err := sess.ReloadWith(loadLedger(), nil); err != nil {
		t.Fatal(err)
	}
	plan := PlanReload(from, sess.Doc())
	if _, ok := patched.PatchReload(o, plan); !ok {
		t.Fatalf("premise: PatchReload refused: %q", patched.Refusal())
	}

	doc1 := plan.To()
	whole.Update(doc1, o)
	for idx, pi := range patched.Current().LaneHeads() {
		wi := whole.Current().LaneHeads()[idx]
		pLane := patched.Current().Item(pi).Head
		wLane := whole.Current().Item(wi).Head
		if pLane.Lapsed != wLane.Lapsed {
			t.Fatalf("after PatchReload with a lapsed item in a collapsed %v Placeholder, lane header %q has Lapsed=%d, fresh rebuild has Lapsed=%d",
				phLane, wLane.Cells[0].Text, pLane.Lapsed, wLane.Lapsed)
		}
	}
	if got, want := dumpShown(patched.Current()), dumpShown(whole.Current()); got != want {
		t.Fatalf("after PatchReload with a lapsed item in a collapsed Placeholder, patched snapshot differs from fresh rebuild")
	}
}

// TestZZNeonContinuationSegmentBreaksSecondFileRunHeaderID:
// In a lane where file A has a first run of 5 items (> segItems=4, spanning two
// segments: head segment 0 and continuation segment 1), followed by file B,
// followed by a second run of file A: patching continuation segment 1 causes
// builder.row to falsely set g.head = true (because b.seg == nil). Patching the
// second run of file A then over-counts prior file heads (2 instead of 1) and
// assigns run 1's file header a different ItemID ("file|...|2" instead of "file|...|1").
func TestZZNeonContinuationSegmentBreaksSecondFileRunHeaderID(t *testing.T) {
	// Build a synthetic doc where file A has 5 items, then file B has 1 item,
	// then file A has 1 more item in the same lane (ranked apart).
	mkItem := func(path, decl string, idx int) *reviewdoc.Item {
		var cid reviewdoc.ContentID
		cid[0] = byte(idx + 1)
		return &reviewdoc.Item{
			Content: cid,
			Lane:    reviewdoc.Logic,
			OldPath: path,
			NewPath: path,
			Decls:   []string{decl},
			Header:  reviewdoc.Header{Title: path, Status: changeset.Modified},
			Excerpts: []reviewdoc.Excerpt{{
				Parts: []reviewdoc.Part{{
					Lines:    true,
					BaseLine: idx,
					Old:      []byte(fmt.Sprintf("old %d\n", idx)),
					New:      []byte(fmt.Sprintf("new %d\n", idx)),
				}},
			}},
		}
	}

	var items []*reviewdoc.Item
	for i := 0; i < segItems+1; i++ {
		items = append(items, mkItem("a.go", fmt.Sprintf("func A%d", i), i))
	}
	items = append(items, mkItem("b.go", "func B0", 10))
	items = append(items, mkItem("a.go", "func A_second_run", 11))

	rows := []reviewdoc.Row{
		&reviewdoc.SectionHeader{Section: reviewdoc.SectionCode, Items: len(items)},
	}
	for _, it := range items {
		rows = append(rows, &reviewdoc.ItemRow{Item: it})
	}
	doc0 := &reviewdoc.Doc{Items: items, Rows: rows}

	bufs := &lazyMemBuffers{t: t, texts: map[string]string{
		"a.go": strings.Repeat("x\n", 40),
		"b.go": strings.Repeat("y\n", 40),
	}, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range bufs.docs {
			vd.Close()
		}
	})

	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{}
	src.Update(doc0, o)

	// Record the file header ItemID of the second run of a.go (last HeadFile in the snapshot).
	findSecondAFileHead := func(s *Snapshot) view.ItemID {
		var last view.ItemID
		for i := 0; i < s.Len(); i++ {
			it := s.Item(i)
			if it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadFile {
				for _, c := range it.Head.Cells {
					if c.Text == "a.go" {
						last = it.ID
					}
				}
			}
		}
		return last
	}
	wantHeadID := findSecondAFileHead(src.Current())
	if wantHeadID == 0 {
		t.Fatal("premise: expected second run file header for a.go")
	}

	// 1. Patch row of item 4 (the continuation segment of run 0 of a.go).
	contRow := 1 + segItems // row 0 is SectionHeader, rows 1..segItems are items 0..3, row 1+segItems is item 4
	if !src.Patch(doc0, o, Change{Rows: []int{contRow}, Tail: -1}) {
		t.Fatalf("premise: continuation patch refused: %q", src.Refusal())
	}

	// 2. Patch row of run 1 of a.go (last row).
	secondRunRow := len(rows) - 1
	if !src.Patch(doc0, o, Change{Rows: []int{secondRunRow}, Tail: -1}) {
		t.Fatalf("premise: second run patch refused: %q", src.Refusal())
	}

	gotHeadID := findSecondAFileHead(src.Current())
	if gotHeadID != wantHeadID {
		t.Fatalf("second run of a.go changed file header ItemID from %d to %d after patching continuation segment (g.head falsely set true)", wantHeadID, gotHeadID)
	}
}
