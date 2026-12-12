package reviewcomp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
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

// findFileTextItems returns all TextWindow items in snap belonging to file path
// (matching either NewPath or OldPath).
func findFileTextItems(snap *Snapshot, path string) []view.Item {
	var out []view.Item
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil {
			continue
		}
		ri := snap.ItemOf(it.ID)
		if ri != nil && (ri.NewPath == path || ri.OldPath == path) {
			out = append(out, it)
		}
	}
	return out
}

// fileHeadCells returns the text of all cells in the file header for path.
func fileHeadCells(snap *Snapshot, path string) []string {
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadFile {
			continue
		}
		ri := snap.ItemOf(it.ID)
		if ri != nil && (ri.NewPath == path || ri.OldPath == path) {
			out := make([]string, len(it.Head.Cells))
			for j, c := range it.Head.Cells {
				out[j] = c.Text
			}
			return out
		}
	}
	return nil
}

// buildReviewDocWithDeletes builds a reviewdoc.Doc where target entries equal
// to "\x00gone" are deleted files.
func buildReviewDocWithDeletes(t *testing.T, oldFiles, newFiles map[string]string) *reviewdoc.Doc {
	t.Helper()
	root := t.TempDir()
	write := func(files map[string]string) {
		for rel, body := range files {
			p := filepath.Join(root, rel)
			if body == "\x00gone" {
				_ = os.Remove(p)
				continue
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(oldFiles)
	baseID := gitCommitBase(t, root)
	write(newFiles)
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return sess.Doc()
}

// Attack #1: A file shown live in one item and as a read-only copy in another
// (one base, two different texts — e.g. unsaved edits in the live buffer while
// a partial copy holds the change set's text). They must have independent
// fileTints sharing the immutable base bytes and never fight over asked/res.
func TestR117BCopyAndLiveSameFileDoNotFight(t *testing.T) {
	oldSrc := "package p\n\nfunc Live() int {\n\treturn 1\n}\n\n" +
		strings.Repeat("// spacer\n", 15) +
		"func Copy() int {\n\treturn 2\n}\n"
	// Live() and Copy() are two separate items; give the live buffer an edit in
	// Copy() so Live() binds live while Copy() cannot match in the live buffer
	// and falls back to a windowed read-only copy of the change set's text.
	newSrc := "package p\n\nfunc Live() int {\n\treturn 10\n}\n\n" +
		strings.Repeat("// spacer\n", 15) +
		"func Copy() int {\n\treturn 20\n}\n"

	doc := buildReviewDocWithDeletes(t, map[string]string{"p.go": oldSrc}, map[string]string{"p.go": newSrc})
	diskChanged := strings.Replace(newSrc, "return 20", "return 777", 1)
	liveDoc := view.NewDocument(diskChanged, buffer.Options{})
	t.Cleanup(liveDoc.Close)
	// Also give the live buffer an unsaved edit in Live() so live and copy hold
	// different texts for the same base.
	s0 := liveDoc.Buf.Snapshot()
	idx := strings.Index(s0.Text().String(), "return 10")
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: idx, End: idx + len("return 10"), Text: "return 999"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := liveDoc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	src := New(&memBuffers{docs: map[string]*view.Document{"p.go": liveDoc}})
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(tintTheme()))

	items := findFileTextItems(src.Current(), "p.go")
	var liveIt, copyIt *view.Item
	for i := range items {
		if items[i].Text.Path != "" {
			liveIt = &items[i]
		} else {
			copyIt = &items[i]
		}
	}
	if liveIt == nil || copyIt == nil {
		t.Fatalf("expected both a live item and a copy item for p.go, got %d items", len(items))
	}
	if copyIt.Text.Doc != nil || copyIt.Text.EnsureDoc == nil {
		t.Fatalf("expected deferred paint-only copy before paint, got Doc=%v EnsureDoc=%v", copyIt.Text.Doc != nil, copyIt.Text.EnsureDoc != nil)
	}
	copyIt.Text.EnsureDoc()
	if copyIt.Text.Window == nil || copyIt.Text.Doc == nil {
		t.Fatalf("expected windowed copy with doc after EnsureDoc, got Window=%v Doc=%v", copyIt.Text.Window != nil, copyIt.Text.Doc != nil)
	}
	if liveIt.Text.Doc == copyIt.Text.Doc {
		t.Fatal("live item and copy item share the same Document pointer")
	}

	lt := src.tints[liveIt.Text.Doc]
	ct := src.tints[copyIt.Text.Doc]
	if lt == nil || ct == nil {
		t.Fatalf("missing fileTint: live=%v copy=%v", lt != nil, ct != nil)
	}
	if lt == ct {
		t.Fatal("live item and copy item share one *fileTint (would fight over asked/res)")
	}
	if len(lt.base) == 0 || &lt.base[0] != &ct.base[0] {
		t.Fatal("live and copy tints should share the immutable base slice")
	}

	// Verify each paints its own text's added lines accurately.
	liveSnap := liveIt.Text.Doc.Buf.Snapshot()
	liveSpans := liveIt.Text.Decor(liveSnap, 0, liveSnap.Text().Len())
	liveAdded := ""
	for _, sp := range liveSpans {
		if !sp.Blanks {
			liveAdded += liveSnap.Text().Slice(sp.From, sp.To).String()
		}
	}
	if !strings.Contains(liveAdded, "return 999") || strings.Contains(liveAdded, "return 10") {
		t.Fatalf("live decor wrong: %q", liveAdded)
	}

	copySnap := copyIt.Text.Doc.Buf.Snapshot()
	copySpans := copyIt.Text.Decor(copySnap, 0, copySnap.Text().Len())
	copyAdded := ""
	for _, sp := range copySpans {
		if !sp.Blanks {
			copyAdded += copySnap.Text().Slice(sp.From, sp.To).String()
		}
	}
	if !strings.Contains(copyAdded, "return 20") || strings.Contains(copyAdded, "return 999") {
		t.Fatalf("copy decor wrong: %q", copyAdded)
	}

	// Edit the live buffer again: copy's tint must remain unaffected and never blink loading.
	s1 := liveDoc.Buf.Snapshot()
	idx2 := strings.Index(s1.Text().String(), "return 999")
	cs2, err := change.New(s1.Text().Len(), change.Replace{Start: idx2, End: idx2 + len("return 999"), Text: "return 777"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := liveDoc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s1.Rev(), Changes: cs2}); err != nil {
		t.Fatal(err)
	}
	if copyIt.Text.Loading(copySnap, 0, copySnap.Text().Len()) {
		t.Fatal("editing live doc made copy doc Loading=true")
	}
	win, ok := copyIt.Text.Window(copySnap)
	if !ok || len(win.Blocks) != 1 || !strings.Contains(win.Blocks[0].Lines[0], "return 2") {
		t.Fatalf("copy removed block corrupted after live edit: ok=%v blocks=%+v", ok, win.Blocks)
	}
}

// Attack #2: A deleted file of 5,000 lines paints every base line removed from
// ONE whole-file diff under the one cut rule (10 rows + "⋯ 4990 more removed
// lines"), opens whole via OpenRemoved, and is fast on the first frame.
func TestR117BDeleted5000LinesCutRuleAndFirstFrameCost(t *testing.T) {
	var sb strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&sb, "gone line %04d\n", i)
	}
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"gone5k.txt": sb.String()},
		map[string]string{"gone5k.txt": "\x00gone"},
	)

	src := New(&memBuffers{docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())

	t0 := time.Now()
	src.Update(doc, opts)
	items := findFileTextItems(src.Current(), "gone5k.txt")
	if len(items) != 1 {
		t.Fatalf("expected 1 text item for gone5k.txt, got %d", len(items))
	}
	ti := items[0].Text
	if ti.Doc != nil || ti.EnsureDoc == nil {
		t.Fatalf("expected deferred paint-only deleted copy before paint, got Doc=%v EnsureDoc=%v", ti.Doc != nil, ti.EnsureDoc != nil)
	}
	ti.EnsureDoc()
	if ti.Path != "" || ti.Locked != "" || ti.Window == nil || ti.Doc == nil || ti.Doc.ReadOnlyReason() == "" {
		t.Fatalf("expected windowed read-only deleted copy, got Path=%q Locked=%q Window=%v Doc=%v ro=%q",
			ti.Path, ti.Locked, ti.Window != nil, ti.Doc != nil, func() string {
				if ti.Doc != nil {
					return ti.Doc.ReadOnlyReason()
				}
				return ""
			}())
	}
	snap := ti.Doc.Buf.Snapshot()
	win, ok := ti.Window(snap)
	firstFrame := time.Since(t0)

	if !ok || win.Hide {
		t.Fatalf("expected visible empty-Document window, got ok=%v Hide=%v", ok, win.Hide)
	}
	if len(win.Blocks) != 2 {
		t.Fatalf("expected 2 blocks (10 rows + note), got %d: %+v", len(win.Blocks), win.Blocks)
	}
	if len(win.Blocks[0].Lines) != tintRemovedShown || win.Blocks[0].Lines[0] != "gone line 0000" || win.Blocks[0].Lines[9] != "gone line 0009" {
		t.Fatalf("first block wrong: len=%d first=%q", len(win.Blocks[0].Lines), win.Blocks[0].Lines[0])
	}
	note := win.Blocks[1]
	if !note.Note || len(note.Lines) != 1 || note.Lines[0] != "⋯ 4990 more removed lines" {
		t.Fatalf("cut note wrong: %+v", note)
	}
	if items[0].EstLines > tintRemovedShown+2 {
		t.Fatalf("EstLines=%d should reflect cut size, not 5000", items[0].EstLines)
	}

	// OpenRemoved expands the deleted file to all 5,000 rows.
	if !src.OpenRemoved(items[0].ID, note.Key) {
		t.Fatalf("OpenRemoved returned false for key %d", note.Key)
	}
	winOpen, ok := ti.Window(snap)
	if !ok || len(winOpen.Blocks) != 1 || len(winOpen.Blocks[0].Lines) != 5000 {
		t.Fatalf("after OpenRemoved: ok=%v blocks=%d lines=%d", ok, len(winOpen.Blocks), len(winOpen.Blocks[0].Lines))
	}
	if winOpen.Blocks[0].Lines[4999] != "gone line 4999" {
		t.Fatalf("last line = %q, want %q", winOpen.Blocks[0].Lines[4999], "gone line 4999")
	}

	// Also verify a deleted Go file is ONE review item (front ruling 2026-12-04)
	// showing both declarations in its one removed block.
	goSrc := "package p\n\nfunc Alpha() int {\n\treturn 1\n}\n\nfunc Beta() int {\n\treturn 2\n}\n"
	goDoc := buildReviewDocWithDeletes(t,
		map[string]string{"gone.go": goSrc},
		map[string]string{"gone.go": "\x00gone"},
	)
	if len(goDoc.Items) != 1 {
		t.Fatalf("expected 1 review item for deleted gone.go, got %d", len(goDoc.Items))
	}
	src2 := New(&memBuffers{docs: map[string]*view.Document{}})
	t.Cleanup(src2.Close)
	src2.Update(goDoc, opts)
	goItems := findFileTextItems(src2.Current(), "gone.go")
	if len(goItems) != 1 {
		t.Fatalf("expected 1 text item for deleted gone.go, got %d", len(goItems))
	}
	if goItems[0].Text.Doc == nil && goItems[0].Text.EnsureDoc != nil {
		goItems[0].Text.EnsureDoc()
	}
	w, ok := goItems[0].Text.Window(goItems[0].Text.Doc.Buf.Snapshot())
	if !ok || w.Hide {
		t.Fatalf("deleted Go item window invalid: ok=%v hide=%v", ok, w.Hide)
	}
	var allLines []string
	for _, b := range w.Blocks {
		allLines = append(allLines, b.Lines...)
	}
	joined := strings.Join(allLines, "\n")
	if !strings.Contains(joined, "func Alpha") || !strings.Contains(joined, "func Beta") {
		t.Fatalf("deleted Go item missing declarations: %q", joined)
	}
	t.Logf("deleted 5,000-line file first-frame Update+Window: %v", firstFrame)
}

// Attack #3: A copy past the cap whose base has CRLF or a BOM paints no green
// or red lines and puts the badge on the file header.
func TestR117BCopyPastCapCRLFAndBOMBadgeOnly(t *testing.T) {
	cases := []struct {
		name      string
		oldText   string
		newText   string
		wantBadge string
		wantDiff  bool
	}{
		{"crlf_only", "a\r\nb\r\nc\r\n", "a\nb\nc\n", "line endings changed", false},
		{"crlf_and_bom", "\xef\xbb\xbfa\r\nb\r\nc\r\n", "a\nb\nc\n", "line endings and byte order mark changed", false},
		{"bom_preserved_with_edit", "\xef\xbb\xbfa\nb\nc\n", "\xef\xbb\xbfa\nB\nc\n", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			oldFiles := map[string]string{
				"a_cap.txt":  "line1\n",
				"z_copy.txt": tc.oldText,
			}
			newFiles := map[string]string{
				"a_cap.txt":  "line1_changed\n",
				"z_copy.txt": tc.newText,
			}
			doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
			liveCap := view.NewDocument("line1_changed\n", buffer.Options{})
			t.Cleanup(liveCap.Close)
			copyBuf, err := view.NewDocumentBytes([]byte(tc.newText), buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(copyBuf.Close)

			src := New(&memBuffers{docs: map[string]*view.Document{
				"a_cap.txt":  liveCap,
				"z_copy.txt": copyBuf,
			}})
			t.Cleanup(src.Close)
			opts := tintOpts(tintTheme())
			opts.MaxFiles = 1 // a_cap.txt takes the 1 live slot; z_copy.txt is past the cap
			src.Update(doc, opts)
			if names := src.SettleTints(); len(names) > 0 {
				src.Patch(doc, opts, Change{Tail: -1, Names: names})
			}

			snap := src.Current()
			items := findFileTextItems(snap, "z_copy.txt")
			if len(items) != 1 {
				t.Fatalf("expected 1 item for z_copy.txt, got %d", len(items))
			}
			ti := items[0].Text
			if ti.Doc == nil && ti.EnsureDoc != nil {
				ti.EnsureDoc()
			}
			if tc.wantDiff {
				if ti.Path != "" || ti.Window == nil || ti.Doc == nil {
					t.Fatalf("z_copy.txt should be a windowed copy, got Path=%q Window=%v Doc=%v", ti.Path, ti.Window != nil, ti.Doc != nil)
				}
				bs := ti.Doc.Buf.Snapshot()
				win, ok := ti.Window(bs)
				if !ok {
					t.Fatal("copy Window returned !ok")
				}
				decs := ti.Decor(bs, 0, bs.Text().Len())
				nAdded := 0
				for _, d := range decs {
					if !d.Blanks {
						nAdded++
					}
				}
				if nAdded == 0 || len(win.Blocks) == 0 {
					t.Fatalf("edited BOM-preserved copy painted green=%d red=%d, want >0/>0", nAdded, len(win.Blocks))
				}
			}

			cells := fileHeadCells(snap, "z_copy.txt")
			hasBadge := false
			for _, c := range cells {
				if c == "line endings changed" || c == "byte order mark changed" || c == "line endings and byte order mark changed" {
					if c == tc.wantBadge {
						hasBadge = true
					} else {
						t.Fatalf("unexpected badge %q (want %q) in cells=%q", c, tc.wantBadge, cells)
					}
				}
			}
			if tc.wantBadge != "" && !hasBadge {
				t.Fatalf("missing badge %q in file head cells=%q", tc.wantBadge, cells)
			}
		})
	}
}

// Attack #4: A reload that moves a file across the 64 cap in either direction
// (live -> copy and copy -> live) causes no "loading…" blink, makes zero extra
// base reads, and preserves opened tall removed runs (fileTint.open).
func TestR117BReloadAcrossCap64KeepsTintNoBlink(t *testing.T) {
	const capN = 64
	oldFiles1 := map[string]string{}
	newFiles1 := map[string]string{}
	docs := map[string]*view.Document{}

	// 63 filler Go files f01.go..f63.go (each with a //nolint suspicion so they
	// always rank before z_target.md in SectionDocs: slots 1..63), plus z_target.md
	// taking slot 64 (LIVE).
	for i := 1; i < capN; i++ {
		name := fmt.Sprintf("f%02d.go", i)
		oldFiles1[name] = fmt.Sprintf("package p\n\nfunc F%02d() int { return 1 }\n", i)
		newFiles1[name] = fmt.Sprintf("package p\n\nfunc F%02d() int { return 2 } //nolint\n", i)
		d := view.NewDocument(newFiles1[name], buffer.Options{})
		t.Cleanup(d.Close)
		docs[name] = d
	}
	var targetOld strings.Builder
	targetOld.WriteString("head\n")
	for i := range 250 {
		fmt.Fprintf(&targetOld, "old_%03d\n", i)
	}
	targetOld.WriteString("tail\n")
	targetNew := "head\nnew_line\ntail\n"
	oldFiles1["z_target.md"] = targetOld.String()
	newFiles1["z_target.md"] = targetNew
	targetDoc := view.NewDocument(targetNew, buffer.Options{})
	t.Cleanup(targetDoc.Close)
	docs["z_target.md"] = targetDoc

	// Doc 2 adds a_push.go (with //nolint), pushing z_target.md to #65 (past the 64 cap!).
	oldFiles2 := map[string]string{"a_push.go": "package p\n\nfunc Push() int { return 1 }\n"}
	newFiles2 := map[string]string{"a_push.go": "package p\n\nfunc Push() int { return 2 } //nolint\n"}
	for k, v := range oldFiles1 {
		oldFiles2[k] = v
		newFiles2[k] = newFiles1[k]
	}
	pushDoc := view.NewDocument(newFiles2["a_push.go"], buffer.Options{})
	t.Cleanup(pushDoc.Close)
	docs["a_push.go"] = pushDoc

	doc1 := buildReviewDocWithDeletes(t, oldFiles1, newFiles1)
	doc2 := buildReviewDocWithDeletes(t, oldFiles2, newFiles2)

	// Simulate unheld base blob for z_target.md in both docs so Options.Base.Read
	// would be required (and cause a "loading…" blink) if the tint were NOT kept!
	clearOld := func(doc *reviewdoc.Doc, path string) {
		for _, fc := range doc.Ledger.ChangeSet.Files {
			if fc.NewPath == path {
				fc.Old.Data = nil
				fc.Old.Size = int64(len(targetOld.String()))
			}
		}
	}
	clearOld(doc1, "z_target.md")
	clearOld(doc2, "z_target.md")

	var reads atomic.Int32
	done := make(chan struct{}, 4)
	src := New(&memBuffers{docs: docs})
	t.Cleanup(src.Close)
	src.Wake = func() {
		select {
		case done <- struct{}{}:
		default:
		}
	}
	opts := tintOpts(tintTheme())
	opts.MaxFiles = capN
	opts.Base = &BaseText{
		Key: "pinned-base-sha",
		Read: func(ctx context.Context, path string, max int64) ([]byte, error) {
			if path == "z_target.md" {
				reads.Add(1)
				return []byte(targetOld.String()), nil
			}
			return nil, errors.New("unexpected read: " + path)
		},
	}

	// Load doc1: z_target.md is #64 (live); wait for its initial async base read to land.
	src.Update(doc1, opts)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if names := src.SettleTints(); len(names) > 0 {
			src.Patch(doc1, opts, Change{Tail: -1, Names: names})
		}
		if !src.TintsBusy() {
			break
		}
		select {
		case <-done:
		case <-time.After(5 * time.Millisecond):
		}
	}
	if reads.Load() != 1 {
		t.Fatalf("premise: expected 1 base read for z_target.md, got %d", reads.Load())
	}

	// Verify z_target.md is live and open its 250-line cut removed block.
	liveItems := findFileTextItems(src.Current(), "z_target.md")
	if len(liveItems) != 1 || liveItems[0].Text.Path == "" {
		t.Fatalf("premise: z_target.md should be live in doc1, got %+v", liveItems)
	}
	w1, ok := liveItems[0].Text.Window(targetDoc.Buf.Snapshot())
	if !ok || len(w1.Blocks) != 2 || !w1.Blocks[1].Note {
		t.Fatalf("premise: expected cut 250-line block in doc1, got ok=%v blocks=%d", ok, len(w1.Blocks))
	}
	if !src.OpenRemoved(liveItems[0].ID, w1.Blocks[1].Key) {
		t.Fatal("premise: OpenRemoved failed")
	}

	// Direction 1: Reload doc2 -> z_target.md moves from #64 (live) to #65 (past cap copy).
	// Under paint-only copies, live->copy is deferred until painted (EnsureDoc).
	src.Update(doc2, opts)
	copyItems := findFileTextItems(src.Current(), "z_target.md")
	if len(copyItems) != 1 || copyItems[0].Text.Path != "" || copyItems[0].Text.Doc != nil || copyItems[0].Text.EnsureDoc == nil {
		t.Fatalf("live->copy: expected deferred paint-only copy for z_target.md, got %+v", copyItems)
	}
	copyItems[0].Text.EnsureDoc()
	if copyItems[0].Text.Window == nil || copyItems[0].Text.Doc == nil {
		t.Fatalf("live->copy: EnsureDoc did not install windowed copy")
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if names := src.SettleTints(); len(names) > 0 {
			src.Patch(doc2, opts, Change{Tail: -1, Names: names})
		}
		if !src.TintsBusy() {
			break
		}
		select {
		case <-done:
		case <-time.After(5 * time.Millisecond):
		}
	}
	copyItems = findFileTextItems(src.Current(), "z_target.md")
	csnap := copyItems[0].Text.Doc.Buf.Snapshot()
	w2, ok := copyItems[0].Text.Window(csnap)
	if !ok || len(w2.Blocks) != 2 || !w2.Blocks[1].Note {
		t.Fatalf("live->copy: expected cut 250-line block after paint, got ok=%v blocks=%d", ok, len(w2.Blocks))
	}
	if !src.OpenRemoved(copyItems[0].ID, w2.Blocks[1].Key) {
		t.Fatal("live->copy: OpenRemoved failed")
	}
	readsAfterPaint := reads.Load()

	// Direction 2: Reload doc1 -> z_target.md moves back from #65 (painted copy) to #64 (live).
	src.Update(doc1, opts)
	backItems := findFileTextItems(src.Current(), "z_target.md")
	if len(backItems) != 1 || backItems[0].Text.Path == "" {
		t.Fatalf("copy->live: expected live item for z_target.md, got %+v", backItems)
	}
	if reads.Load() != readsAfterPaint {
		t.Fatalf("copy->live: expected 0 extra base reads (kept tint), got total %d (was %d)", reads.Load(), readsAfterPaint)
	}
	lsnap := targetDoc.Buf.Snapshot()
	if backItems[0].Text.Loading(lsnap, 0, lsnap.Text().Len()) {
		t.Fatal("copy->live: blinked Loading=true on first frame after crossing cap")
	}
	w3, ok := backItems[0].Text.Window(lsnap)
	if !ok || len(w3.Blocks) != 1 || len(w3.Blocks[0].Lines) != 250 {
		t.Fatalf("copy->live: opened 250-line removed run was not kept across cap crossing: ok=%v blocks=%d", ok, len(w3.Blocks))
	}
}

// Attack #5: A comment on a removed row of a copy (past-cap or deleted) keeps
// the run uncut via KeepRemoved, and BaseBlocks + BaseHome find the row.
func TestR117BCommentOnRemovedRowOfCopyNeverCut(t *testing.T) {
	var oldRun strings.Builder
	oldRun.WriteString("top\n")
	for i := range 250 {
		fmt.Fprintf(&oldRun, "rem_%03d\n", i)
	}
	oldRun.WriteString("bot\n")
	oldBytes := oldRun.String()
	commentTargetOff := strings.Index(oldBytes, "rem_150\n")

	t.Run("past_cap_copy", func(t *testing.T) {
		// a_cap.go is in SectionCode; z_copy.md is in SectionDocs (always after SectionCode),
		// so a_cap.go takes the 1 live slot and z_copy.md is past the cap.
		capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
		capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.go": capOld, "z_copy.md": oldBytes},
			map[string]string{"a_cap.go": capNew, "z_copy.md": "top\nnew\nbot\n"},
		)
		dCap := view.NewDocument(capNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		dCopy := view.NewDocument("top\nnew\nbot\n", buffer.Options{})
		t.Cleanup(dCopy.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_copy.md": dCopy}})
		t.Cleanup(src.Close)
		src.KeepRemoved = func(path string, start, end int) bool {
			return path == "z_copy.md" && start <= commentTargetOff && commentTargetOff < end
		}
		opts := tintOpts(tintTheme())
		opts.MaxFiles = 1
		src.Update(doc, opts)

		snap := src.Current()
		items := findFileTextItems(snap, "z_copy.md")
		if len(items) != 1 || items[0].Text.Path != "" || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
			t.Fatalf("expected deferred paint-only copy for commented past-cap file, got %+v", items)
		}
		if homeID, ok := snap.BaseHome("z_copy.md", commentTargetOff); !ok || homeID != items[0].ID {
			t.Fatalf("BaseHome before paint = (%d, %v), want (%d, true)", homeID, ok, items[0].ID)
		}
		items[0].Text.EnsureDoc()
		bs := items[0].Text.Doc.Buf.Snapshot()
		win, ok := items[0].Text.Window(bs)
		if !ok || len(win.Blocks) != 1 || len(win.Blocks[0].Lines) != 250 {
			t.Fatalf("commented removed run was cut: ok=%v blocks=%d", ok, len(win.Blocks))
		}
		bbs := snap.BaseBlocks(items[0].ID, bs)
		if len(bbs) != 1 || len(bbs[0].Rows) != 250 {
			t.Fatalf("BaseBlocks returned %d blocks (want 1 with 250 rows)", len(bbs))
		}
		if homeID, ok := snap.BaseHome("z_copy.md", commentTargetOff); !ok || homeID != items[0].ID {
			t.Fatalf("BaseHome = (%d, %v), want (%d, true)", homeID, ok, items[0].ID)
		}
	})

	t.Run("deleted_file", func(t *testing.T) {
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"gone.txt": oldBytes},
			map[string]string{"gone.txt": "\x00gone"},
		)
		src := New(&memBuffers{docs: map[string]*view.Document{}})
		t.Cleanup(src.Close)
		src.KeepRemoved = func(path string, start, end int) bool {
			return path == "gone.txt" && start <= commentTargetOff && commentTargetOff < end
		}
		src.Update(doc, tintOpts(tintTheme()))

		snap := src.Current()
		items := findFileTextItems(snap, "gone.txt")
		if len(items) != 1 || items[0].Text.Doc != nil || items[0].Text.EnsureDoc == nil {
			t.Fatalf("expected deferred paint-only deleted file item, got %+v", items)
		}
		if homeID, ok := snap.BaseHome("gone.txt", commentTargetOff); !ok || homeID != items[0].ID {
			t.Fatalf("BaseHome on deleted file before paint = (%d, %v), want (%d, true)", homeID, ok, items[0].ID)
		}
		items[0].Text.EnsureDoc()
		bs := items[0].Text.Doc.Buf.Snapshot()
		win, ok := items[0].Text.Window(bs)
		if !ok || win.Hide || len(win.Blocks) != 1 || len(win.Blocks[0].Lines) != 252 {
			t.Fatalf("commented deleted file was cut: ok=%v hide=%v blocks=%d", ok, win.Hide, len(win.Blocks))
		}
		bbs := snap.BaseBlocks(items[0].ID, bs)
		if len(bbs) != 1 || len(bbs[0].Rows) != 252 {
			t.Fatalf("BaseBlocks on deleted file returned %d blocks", len(bbs))
		}
		if homeID, ok := snap.BaseHome("gone.txt", commentTargetOff); !ok || homeID != items[0].ID {
			t.Fatalf("BaseHome on deleted file = (%d, %v), want (%d, true)", homeID, ok, items[0].ID)
		}
	})
}

// Attack #6: A ghost of a copy (both past-cap copy and deleted file) paints no
// red rows, per the 12-04 ruling.
func TestR117BGhostOfCopyHasNoRed(t *testing.T) {
	t.Run("past_cap_copy_ghost", func(t *testing.T) {
		doc1 := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.txt": "1\n", "b_keep.txt": "k1\n", "z_copy.txt": "old\n"},
			map[string]string{"a_cap.txt": "2\n", "b_keep.txt": "k2\n", "z_copy.txt": "new\n"},
		)
		doc2 := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.txt": "1\n", "b_keep.txt": "k1\n", "z_copy.txt": "old\n"},
			map[string]string{"a_cap.txt": "2\n", "b_keep.txt": "k2\n", "z_copy.txt": "old\n"}, // z_copy.txt reverted
		)
		dCap := view.NewDocument("2\n", buffer.Options{})
		t.Cleanup(dCap.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.txt": dCap}})
		t.Cleanup(src.Close)
		opts := tintOpts(tintTheme())
		opts.MaxFiles = 1
		src.Update(doc1, opts)

		items := findFileTextItems(src.Current(), "z_copy.txt")
		if len(items) != 1 || items[0].Text.Path != "" {
			t.Fatalf("premise: expected past-cap copy for z_copy.txt, got %+v", items)
		}
		opts.Reader = items[0].ID
		src.Update(doc2, opts)

		if len(src.ghosts) != 1 {
			t.Fatalf("expected 1 ghost for reverted copy, got %d", len(src.ghosts))
		}
		snap := src.Current()
		sawGhostHead := false
		for i := range snap.Len() {
			it := snap.Item(i)
			if snap.ItemOf(it.ID) != nil {
				continue // not a ghost row
			}
			if it.Head != nil && it.Head.Kind == view.HeadItem {
				for _, c := range it.Head.Cells {
					if strings.Contains(c.Text, "reverted, removed from review") {
						sawGhostHead = true
					}
				}
			}
			if it.Kind == view.TextWindow && it.Text != nil && it.Text.Window != nil && it.Text.Doc != nil {
				if w, ok := it.Text.Window(it.Text.Doc.Buf.Snapshot()); ok {
					for _, b := range w.Blocks {
						if !b.Note {
							t.Fatalf("ghost of copy painted red block: %+v", b)
						}
					}
				}
			}
		}
		if !sawGhostHead {
			t.Fatal("expected ghost heading for reverted copy")
		}
	})

	t.Run("deleted_file_ghost", func(t *testing.T) {
		doc1 := buildReviewDocWithDeletes(t,
			map[string]string{"a_keep.txt": "1\n", "gone.txt": "bye1\nbye2\n"},
			map[string]string{"a_keep.txt": "2\n", "gone.txt": "\x00gone"},
		)
		doc2 := buildReviewDocWithDeletes(t,
			map[string]string{"a_keep.txt": "1\n", "gone.txt": "bye1\nbye2\n"},
			map[string]string{"a_keep.txt": "2\n", "gone.txt": "bye1\nbye2\n"}, // gone.txt restored
		)
		dKeep := view.NewDocument("2\n", buffer.Options{})
		t.Cleanup(dKeep.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_keep.txt": dKeep}})
		t.Cleanup(src.Close)
		opts := tintOpts(tintTheme())
		src.Update(doc1, opts)

		items := findFileTextItems(src.Current(), "gone.txt")
		if len(items) != 1 {
			t.Fatalf("premise: expected deleted item for gone.txt, got %d", len(items))
		}
		opts.Reader = items[0].ID
		src.Update(doc2, opts)

		if len(src.ghosts) != 1 || src.ghosts[0].path != "gone.txt" {
			t.Fatalf("expected 1 ghost with path gone.txt, got %+v", src.ghosts)
		}
		snap := src.Current()
		for i := range snap.Len() {
			it := snap.Item(i)
			if snap.ItemOf(it.ID) == nil && it.Kind == view.TextWindow && it.Text != nil && it.Text.Window != nil && it.Text.Doc != nil {
				if w, ok := it.Text.Window(it.Text.Doc.Buf.Snapshot()); ok {
					for _, b := range w.Blocks {
						if !b.Note {
							t.Fatalf("ghost of deleted file painted red block: %+v", b)
						}
					}
				}
			}
		}
	})
}

// Loading state on a read-only copy when the base blob is read asynchronously
// through Options.Base, and fallback to old parts when the base read fails.
func TestR117BCopyLoadingAndUnreadableBaseFallback(t *testing.T) {
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"a_cap.txt": "1\n", "z_async.txt": "old1\nold2\n"},
		map[string]string{"a_cap.txt": "2\n", "z_async.txt": "old1\nnew2\n"},
	)
	for _, fc := range doc.Ledger.ChangeSet.Files {
		if fc.NewPath == "z_async.txt" {
			fc.Old.Data = nil
			fc.Old.Size = int64(len("old1\nold2\n"))
		}
	}

	t.Run("loading_then_settles", func(t *testing.T) {
		gate := make(chan struct{})
		done := make(chan struct{}, 4)
		dCap := view.NewDocument("2\n", buffer.Options{})
		t.Cleanup(dCap.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.txt": dCap}})
		t.Cleanup(src.Close)
		src.Wake = func() {
			select {
			case done <- struct{}{}:
			default:
			}
		}
		opts := tintOpts(tintTheme())
		opts.MaxFiles = 1
		opts.Base = &BaseText{
			Key: "sha-async",
			Read: func(ctx context.Context, path string, max int64) ([]byte, error) {
				select {
				case <-gate:
					return []byte("old1\nold2\n"), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			},
		}
		src.Update(doc, opts)
		items := findFileTextItems(src.Current(), "z_async.txt")
		if len(items) != 1 || items[0].Text.EnsureDoc == nil {
			t.Fatalf("expected deferred past-cap copy, got %+v", items)
		}
		items[0].Text.EnsureDoc()
		ti := items[0].Text
		if ti.Doc == nil || ti.Window == nil || ti.Loading == nil {
			t.Fatal("EnsureDoc did not install windowed copy")
		}
		bs := ti.Doc.Buf.Snapshot()
		if !ti.Loading(bs, 0, bs.Text().Len()) {
			t.Fatal("expected Loading=true while async base read is gated")
		}

		close(gate)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if names := src.SettleTints(); len(names) > 0 {
				src.Patch(doc, opts, Change{Tail: -1, Names: names})
			}
			if !src.TintsBusy() {
				break
			}
			select {
			case <-done:
			case <-time.After(5 * time.Millisecond):
			}
		}
		items = findFileTextItems(src.Current(), "z_async.txt")
		ti = items[0].Text
		bs = ti.Doc.Buf.Snapshot()
		if ti.Loading(bs, 0, bs.Text().Len()) {
			t.Fatal("copy stuck in Loading=true after base read landed")
		}
		win, ok := ti.Window(bs)
		if !ok || len(win.Blocks) != 1 || win.Blocks[0].Lines[0] != "old2" {
			t.Fatalf("settled copy removed rows wrong: ok=%v blocks=%+v", ok, win.Blocks)
		}
	})

	t.Run("unreadable_base_falls_back_to_old_parts", func(t *testing.T) {
		done := make(chan struct{}, 4)
		dCap := view.NewDocument("2\n", buffer.Options{})
		t.Cleanup(dCap.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.txt": dCap}})
		t.Cleanup(src.Close)
		src.Wake = func() {
			select {
			case done <- struct{}{}:
			default:
			}
		}
		opts := tintOpts(tintTheme())
		opts.MaxFiles = 1
		opts.Base = &BaseText{
			Key: "sha-fail",
			Read: func(ctx context.Context, path string, max int64) ([]byte, error) {
				return nil, errors.New("blob gone")
			},
		}
		src.Update(doc, opts)
		items := findFileTextItems(src.Current(), "z_async.txt")
		items[0].Text.EnsureDoc()
		settled := false
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if names := src.SettleTints(); len(names) > 0 {
				if !src.Patch(doc, opts, Change{Tail: -1, Names: names}) {
					t.Fatalf("Patch refused: %q (names=%q)", src.Refusal(), names)
				}
				settled = true
			}
			if !src.TintsBusy() && settled {
				break
			}
			select {
			case <-done:
			case <-time.After(5 * time.Millisecond):
			}
		}
		items = findFileTextItems(src.Current(), "z_async.txt")
		if len(items) != 1 || items[0].Text.Window != nil {
			t.Fatalf("expected fallback to old-parts copy (Window==nil) on unreadable base, got settled=%v Window=%v", settled, items[0].Text.Window != nil)
		}
	})
}

// Measure memory and frame cost of 1 copy past the cap vs 1 live file's tint
// (for the brief's FALLBACK check).
func TestR117BCopyVsLiveTintCost(t *testing.T) {
	var oldB, newB strings.Builder
	for i := range 200 {
		fmt.Fprintf(&oldB, "line %03d = value\n", i)
		if i == 100 {
			fmt.Fprintf(&newB, "line %03d = CHANGED\n", i)
		} else {
			fmt.Fprintf(&newB, "line %03d = value\n", i)
		}
	}
	oldStr, newStr := oldB.String(), newB.String()

	measure := func(pastCap bool) (allocBytes uint64, frameNs int64) {
		oldF := map[string]string{"a.txt": "1\n", "b.txt": oldStr}
		newF := map[string]string{"a.txt": "2\n", "b.txt": newStr}
		doc := buildReviewDocWithDeletes(t, oldF, newF)
		dA := view.NewDocument("2\n", buffer.Options{})
		t.Cleanup(dA.Close)
		dB := view.NewDocument(newStr, buffer.Options{})
		t.Cleanup(dB.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"a.txt": dA, "b.txt": dB}})
		t.Cleanup(src.Close)
		opts := tintOpts(tintTheme())
		if pastCap {
			opts.MaxFiles = 1
		} else {
			opts.MaxFiles = 2
		}

		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		src.Update(doc, opts)
		items := findFileTextItems(src.Current(), "b.txt")
		if items[0].Text.Doc == nil && items[0].Text.EnsureDoc != nil {
			items[0].Text.EnsureDoc()
		}
		ti := items[0].Text
		bs := ti.Doc.Buf.Snapshot()
		// Warm once, then measure 100 frame evaluations.
		ti.Window(bs)
		ti.Decor(bs, 0, bs.Text().Len())
		runtime.ReadMemStats(&m1)
		allocBytes = m1.TotalAlloc - m0.TotalAlloc

		const iters = 100
		t0 := time.Now()
		for range iters {
			ti.Window(bs)
			ti.Decor(bs, 0, bs.Text().Len())
			ti.Loading(bs, 0, bs.Text().Len())
		}
		frameNs = time.Since(t0).Nanoseconds() / iters
		return allocBytes, frameNs
	}

	liveAlloc, liveFrame := measure(false)
	copyAlloc, copyFrame := measure(true)
	t.Logf("200-line file: live totalAlloc=%d B, frame=%d ns; copy-past-cap totalAlloc=%d B, frame=%d ns",
		liveAlloc, liveFrame, copyAlloc, copyFrame)
}

// Reviewer open note: a live file (under MaxFiles, with fc.New.Data held) whose
// only change is line endings must still show "line endings changed" on its
// file header via badgeTint.
func TestR117BLiveFileEOLOnlyShowsHeaderBadge(t *testing.T) {
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"crlf.txt": "alpha\nbeta\ngamma\n"},
		map[string]string{"crlf.txt": "alpha\r\nbeta\r\ngamma\r\n"},
	)
	vd, err := view.NewDocumentBytes([]byte("alpha\r\nbeta\r\ngamma\r\n"), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(vd.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"crlf.txt": vd}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Update(doc, opts)
	if names := src.SettleTints(); len(names) > 0 {
		src.Patch(doc, opts, Change{Tail: -1, Names: names})
	}
	cells := fileHeadCells(src.Current(), "crlf.txt")
	if !slices.Contains(cells, "line endings changed") {
		t.Fatalf("live EOL-only file header missing badge: cells=%q", cells)
	}
}

// Fold plan (a): Grow and Zoom work on a read-only copy just as on a live
// excerpt, while the copy's Document refuses edits via ReadOnlyReason (no Locked).
func TestR117BGrowAndZoomWorkOnReadOnlyCopy(t *testing.T) {
	var oldB, newB strings.Builder
	for i := range 30 {
		fmt.Fprintf(&oldB, "line %02d\n", i)
		if i == 15 {
			fmt.Fprintf(&newB, "line %02d EDITED\n", i)
		} else {
			fmt.Fprintf(&newB, "line %02d\n", i)
		}
	}
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"a_cap.txt": "1\n", "z_copy.txt": oldB.String()},
		map[string]string{"a_cap.txt": "2\n", "z_copy.txt": newB.String()},
	)
	dCap := view.NewDocument("2\n", buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.txt": dCap}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	src.Update(doc, opts)

	items := findFileTextItems(src.Current(), "z_copy.txt")
	if len(items) != 1 {
		t.Fatalf("expected 1 item for z_copy.txt, got %d", len(items))
	}
	ti := items[0].Text
	if ti.Doc == nil && ti.EnsureDoc != nil {
		ti.EnsureDoc()
	}
	if ti.Locked != "" {
		t.Fatalf("copy TextItem should not set Locked, got %q", ti.Locked)
	}
	if ti.Doc == nil || ti.Doc.ReadOnlyReason() == "" {
		t.Fatal("copy Document must refuse edits via ReadOnlyReason")
	}
	if ti.More == nil {
		t.Fatal("copy TextItem should expose More for expand controls")
	}
	bs := ti.Doc.Buf.Snapshot()
	w0, ok := ti.Window(bs)
	if !ok {
		t.Fatal("Window returned !ok")
	}
	if !src.Grow(items[0].ID, 4, 4) {
		t.Fatal("Grow returned false on read-only copy")
	}
	w1, _ := ti.Window(bs)
	if w1.First >= w0.First || w1.Last <= w0.Last {
		t.Fatalf("Grow did not widen copy window: before=%d..%d after=%d..%d", w0.First, w0.Last, w1.First, w1.Last)
	}
	if !src.Zoom(items[0].ID) {
		t.Fatal("Zoom returned false on read-only copy")
	}
	w2, _ := ti.Window(bs)
	if w2.First != 0 || w2.Last != bs.Text().LineCount()-1 {
		t.Fatalf("Zoom did not show whole copy: %d..%d (lines=%d)", w2.First, w2.Last, bs.Text().LineCount())
	}
}

// Mid-sliced-build materialization: if a reused deferred copy is materialized
// via EnsureDoc after its row was visited in a sliced build but before commit,
// commit must preserve its Document and fileTint rather than closing it.
func TestR117BSlicedBuildMaterializedCopyKeptAtCommit(t *testing.T) {
	doc := buildReviewDocWithDeletes(t,
		map[string]string{
			"a_live.txt": "a old\n",
			"b_copy.txt": "b old\n",
			"z_copy.txt": "z old\n",
		},
		map[string]string{
			"a_live.txt": "a new\n",
			"b_copy.txt": "b new\n",
			"z_copy.txt": "z new\n",
		},
	)
	dLive := view.NewDocument("a new\n", buffer.Options{})
	t.Cleanup(dLive.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_live.txt": dLive}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	src.Update(doc, opts)

	items0 := findFileTextItems(src.Current(), "b_copy.txt")
	if len(items0) != 1 || items0[0].Text.Doc != nil || items0[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: b_copy.txt should start deferred (len=%d)", len(items0))
	}

	src.Begin(doc, opts)
	materialized := false
	var matDoc *view.Document
	for !src.Step(1, 0) {
		if !materialized && src.bd != nil && len(findFileTextItems(src.Current(), "b_copy.txt")) == 1 {
			// Wait until the sliced build has already reused b_copy.txt's excerpt.
			for k := range src.bd.b.used {
				if strings.HasPrefix(k, "copy|") {
					matDoc = items0[0].Text.EnsureDoc()
					materialized = matDoc != nil
					break
				}
			}
		}
	}
	if !materialized {
		t.Fatal("premise: never materialized b_copy.txt mid-build")
	}
	if src.tints[matDoc] == nil {
		t.Fatal("commit dropped tint (and closed Document) for mid-build materialized copy")
	}
	items1 := findFileTextItems(src.Current(), "b_copy.txt")
	if len(items1) != 1 || items1[0].Text.Doc != matDoc {
		t.Fatalf("after commit: b_copy.txt Doc=%p, want %p", items1[0].Text.Doc, matDoc)
	}
	bs := matDoc.Buf.Snapshot()
	if dec := items1[0].Text.Decor(bs, 0, bs.Text().Len()); len(dec) == 0 {
		t.Fatal("after commit: b_copy.txt lost green tint")
	}
}

// Deleted file cut run opened by the reader stays open across a reload of the
// same base, and Source.Close releases owned copy documents cleanly.
func TestR117BDeletedFileReloadKeepsOpenCutRunAndCloseReleasesCopyDocs(t *testing.T) {
	var body strings.Builder
	for i := range 250 {
		fmt.Fprintf(&body, "gone %03d\n", i)
	}
	doc1 := buildReviewDocWithDeletes(t,
		map[string]string{"gone.txt": body.String()},
		map[string]string{"gone.txt": "\x00gone"},
	)
	doc2 := buildReviewDocWithDeletes(t,
		map[string]string{"gone.txt": body.String()},
		map[string]string{"gone.txt": "\x00gone"},
	)
	src := New(&memBuffers{docs: map[string]*view.Document{}})
	opts := tintOpts(tintTheme())
	src.Update(doc1, opts)

	items1 := findFileTextItems(src.Current(), "gone.txt")
	if len(items1) != 1 || items1[0].Text.Doc != nil || items1[0].Text.EnsureDoc == nil {
		t.Fatalf("expected 1 deferred paint-only deleted item, got %d", len(items1))
	}
	docPtr := items1[0].Text.EnsureDoc()
	if docPtr == nil {
		t.Fatal("EnsureDoc returned nil for deleted item")
	}
	w1, ok := items1[0].Text.Window(docPtr.Buf.Snapshot())
	if !ok || len(w1.Blocks) != 2 || !w1.Blocks[1].Note {
		t.Fatalf("expected cut run initially, got ok=%v blocks=%d", ok, len(w1.Blocks))
	}
	if !src.OpenRemoved(items1[0].ID, w1.Blocks[1].Key) {
		t.Fatal("OpenRemoved returned false")
	}
	// Reload with a fresh doc2 having the same deleted base bytes.
	src.Update(doc2, opts)
	items2 := findFileTextItems(src.Current(), "gone.txt")
	if len(items2) != 1 || items2[0].Text.Doc == nil {
		t.Fatalf("after reload: expected 1 deleted item, got %d", len(items2))
	}
	w2, ok := items2[0].Text.Window(items2[0].Text.Doc.Buf.Snapshot())
	if !ok || len(w2.Blocks) != 1 || len(w2.Blocks[0].Lines) != 250 {
		t.Fatalf("after reload: opened cut run did not stay open: ok=%v blocks=%d", ok, len(w2.Blocks))
	}
	src.Close()
	if src.tints[items2[0].Text.Doc] != nil {
		t.Fatal("Source.Close left owned copy tint in s.tints")
	}
}

// Review follow-up (a): finishPatch must not close an owned copy Document in
// s.tints while a sliced build (s.bd) is in progress and holds that Document.
func TestR117BFinishPatchWhileBuildingDoesNotCloseBuildDoc(t *testing.T) {
	doc := buildReviewDocWithDeletes(t,
		map[string]string{
			"a_cap.txt":  "cap\nline\n",
			"z_last.txt": "last\nline\n",
		},
		map[string]string{
			"a_cap.txt":  "cap\r\nline\r\n",
			"z_last.txt": "last\nline edited\n",
		},
	)
	for _, fc := range doc.Ledger.ChangeSet.Files {
		if fc.NewPath == "z_last.txt" {
			fc.Old.Data = nil
			fc.Old.Size = int64(len("last\nline\n"))
		}
	}
	dCap, err := view.NewDocumentBytes([]byte("cap\r\nline\r\n"), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dCap.Close)

	gate := make(chan struct{})
	done := make(chan struct{}, 4)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.txt": dCap}})
	t.Cleanup(src.Close)
	src.Wake = func() {
		select {
		case done <- struct{}{}:
		default:
		}
	}
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	opts.Base = &BaseText{
		Key: "sha-fail-midbuild",
		Read: func(ctx context.Context, path string, max int64) ([]byte, error) {
			select {
			case <-gate:
				return nil, errors.New("blob gone")
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	src.Update(doc, opts)

	// Paint z_last.txt via EnsureDoc while its async base read is gated, so
	// ownedDoc sits in s.tints with t.noBase == false.
	itemsLast := findFileTextItems(src.Current(), "z_last.txt")
	if len(itemsLast) != 1 || itemsLast[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: expected deferred past-cap copy for z_last.txt, got %+v", itemsLast)
	}
	ownedDoc := itemsLast[0].Text.EnsureDoc()
	if ownedDoc == nil || src.tints[ownedDoc] == nil || !src.tints[ownedDoc].owned {
		t.Fatal("premise: expected an owned painted copy Document for z_last.txt")
	}

	// Start a sliced build that reuses ownedDoc in s.bd.b.tints.
	src.Begin(doc, opts)
	for !src.Step(1, 0) {
		if src.bd != nil && src.bd.b.tints[ownedDoc] != nil {
			break
		}
	}
	if src.bd == nil || src.bd.b.tints[ownedDoc] == nil {
		t.Fatal("premise: sliced build did not pick up ownedDoc before finishing")
	}

	// Let the base read fail (t.noBase = true) and run a mid-build Patch for
	// z_last.txt: bindCopy falls back to fallbackCopy (len(b.live)==0, so Patch
	// succeeds while s.bd != nil, and z_last.txt's excerpt is in drop).
	// finishPatch's `if !building` guard must NOT drop/close ownedDoc while s.bd
	// still holds it.
	close(gate)
	var names []string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ns := src.SettleTints(); len(ns) > 0 {
			names = ns
			break
		}
		select {
		case <-done:
		case <-time.After(5 * time.Millisecond):
		}
	}
	if len(names) == 0 {
		t.Fatal("premise: SettleTints never reported failed base read for z_last.txt")
	}
	if !src.Patch(doc, opts, Change{Tail: -1, Names: names}) {
		t.Fatalf("premise: mid-build Patch refused (%q)", src.Refusal())
	}
	if src.tints[ownedDoc] == nil {
		t.Fatal("finishPatch deleted and closed ownedDoc while sliced build still held it")
	}
	for !src.Step(10, 0) {
	}
	if src.tints[ownedDoc] == nil {
		t.Fatal("after sliced build committed: ownedDoc tint missing")
	}
}
