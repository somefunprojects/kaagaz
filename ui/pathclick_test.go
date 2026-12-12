package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// pathCenter returns the window-coordinate center of the first (or idx-th)
// painted path rect of header item id in list l at pane body rect body.
func pathCenter(t *testing.T, l *view.List, body port.Rect, id view.ItemID, idx int) port.Point {
	t.Helper()
	rs := l.PathRects(id)
	if len(rs) <= idx {
		t.Fatalf("header %d has %d path rects, want > %d", id, len(rs), idx)
	}
	r := rs[idx]
	return port.Point{X: body.Min.X + (r.Min.X+r.Max.X)/2, Y: body.Min.Y + (r.Min.Y+r.Max.Y)/2}
}

// offPathPoint returns a window-coordinate point on header row id in the empty
// space to the right of its path/status cells (not on any control).
func offPathPoint(t *testing.T, l *view.List, body port.Rect, id view.ItemID) port.Point {
	t.Helper()
	rc, ok := l.ItemRect(id)
	if !ok {
		t.Fatalf("header %d not painted", id)
	}
	return port.Point{X: body.Min.X + rc.Max.X - 30, Y: body.Min.Y + rc.Max.Y - 8}
}

// openReviewFixture creates a scratch workspace with base files, applies edits
// (nil entry = delete), opens the review pane against the base commit, and
// waits until settled.
func openReviewFixture(t *testing.T, base map[string]string, after map[string]*string, showBinary bool) (*Loop, *surface, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, ok := base["keep.go"]; !ok {
		base["keep.go"] = "package keep\n"
	}
	commit, err := NewScratchWorkspace(root, base)
	if err != nil {
		t.Fatal(err)
	}
	for rel, content := range after {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if content == nil {
			if err := os.Remove(full); err != nil {
				t.Fatal(err)
			}
		} else {
			fcWrite(t, root, rel, *content)
		}
	}
	o := LoopOptions{
		Root:        root,
		StateDir:    filepath.Join(dir, "state"),
		Base:        commit,
		Open:        "keep.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	l.W.Run(s.h, CmdReviewPane)
	if showBinary {
		l.W.Run(s.h, CmdShowBinary)
	}
	l.W.Run(s.h, CmdReviewReload)
	s.until("review loaded", func() bool {
		return !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil && len(l.W.ReviewItems()) > 0
	})
	l.W.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}
	return l, s, root
}

func strPtr(s string) *string { return &s }

func waitFileTab(t *testing.T, s *surface, w *Workspace, wantPath string) *tab {
	t.Helper()
	s.until("tab "+wantPath, func() bool {
		return !w.Busy() && w.cur != nil && w.cur.path == wantPath && w.Focus() == "file"
	})
	return w.cur
}

func curLine1(t *tab) int {
	sn := t.doc.Buf.Snapshot()
	return sn.Text().OffsetToPoint(t.ed.Selections().Main().Head).Line + 1
}

// TestPathClickRealFoldedDeletedBinaryRenamedPureDel covers the review pane
// states: real header row, folded file row, deleted file (text & binary),
// binary file, renamed file, and a file whose first change is a pure deletion.
func TestPathClickRealFoldedDeletedBinaryRenamedPureDel(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff, 0xfe, 7}, 40)...)
	pngMod := append(append([]byte(nil), png...), 9, 9)
	pngDel := append(append([]byte(nil), png...), 42, 43)

	modBase := "package mod\n\n// line 3\n// line 4\nfunc Alpha() int {\n\treturn 1\n}\n\nfunc Beta() int {\n\treturn 2\n}\n"
	modAfter := "package mod\n\n// line 3\n// line 4\nfunc Alpha() int {\n\treturn 100\n}\n\nfunc Beta() int {\n\treturn 200\n}\n"

	// Pure deletion in the middle of the file (lines 5-6 deleted -> first change at line 5).
	pdelMidBase := "package pdel\n\nline3\nline4\ndeleteMe1\ndeleteMe2\nline7\nline8\n"
	pdelMidAfter := "package pdel\n\nline3\nline4\nline7\nline8\n"

	// Pure deletion at EOF (last 2 lines deleted).
	pdelEOFBase := "package eof\n\nkeep1\nkeep2\ndropEOF1\ndropEOF2\n"
	pdelEOFAfter := "package eof\n\nkeep1\nkeep2\n"

	// Renamed file with a later edit so we verify it opens NewPath at its first change.
	renBase := "package ren\n\nconst A = 1\nconst B = 2\nconst C = 3\nconst D = 4\nconst E = 5\nconst F = 6\nconst G = 7\nconst H = 8\nconst I = 9\nconst J = 10\n"
	renAfter := "package ren\n\nconst A = 1\nconst B = 2\nconst C = 3\nconst D = 4\nconst E = 5\nconst F = 6\nconst G = 7\nconst H = 8\nconst I = 9\nconst J = 999\n"

	// Pure rename (no edits): opens pure_new.go at line 1.
	pureRen := "package pure\n\nfunc PureRename() int {\n\treturn 42\n}\n"

	base := map[string]string{
		"keep.go":        "package keep\n",
		"pkg/mod.go":     modBase,
		"gone/del.go":    "package del\n\nfunc Gone() {}\n",
		"pdel_mid.go":    pdelMidBase,
		"pdel_eof.go":    pdelEOFBase,
		"old_name.go":    renBase,
		"pure_old.go":    pureRen,
		"img/asset.bin":  string(png),
		"img/delbin.bin": string(pngDel),
	}
	after := map[string]*string{
		"pkg/mod.go":     strPtr(modAfter),
		"gone/del.go":    nil,
		"pdel_mid.go":    strPtr(pdelMidAfter),
		"pdel_eof.go":    strPtr(pdelEOFAfter),
		"old_name.go":    nil,
		"new_name.go":    strPtr(renAfter),
		"pure_old.go":    nil,
		"pure_new.go":    strPtr(pureRen),
		"img/asset.bin":  strPtr(string(pngMod)),
		"img/delbin.bin": nil,
	}

	l, s, _ := openReviewFixture(t, base, after, true)
	w := l.W
	list := w.ReviewList()

	scrollHead := func(title string) view.ItemID {
		t.Helper()
		id := fileHeadID(t, w, title)
		list.ScrollToItem(id)
		s.frame()
		s.frame()
		return id
	}

	// 1. Real header row: pointer shape is hand over path/caret/box only, arrow over rest of row.
	t.Run("real_header_row", func(t *testing.T) {
		id := scrollHead("pkg/mod.go")
		body := w.reviewRect()
		dirPt := pathCenter(t, list, body, id, 0)
		basePt := pathCenter(t, list, body, id, 1)
		restPt := offPathPoint(t, list, body, id)

		if got := w.shapeAt(dirPt); got != port.CursorPointer {
			t.Errorf("shape over CellDir = %v, want CursorPointer", got)
		}
		if got := w.shapeAt(basePt); got != port.CursorPointer {
			t.Errorf("shape over CellPath = %v, want CursorPointer", got)
		}
		if got := w.shapeAt(restPt); got != port.CursorDefault {
			t.Errorf("shape over rest of file header = %v, want CursorDefault", got)
		}

		// Rest of row does nothing.
		s.click(restPt, 1)
		s.settle()
		if w.cur.path == "pkg/mod.go" {
			t.Fatal("click on rest of real header opened file")
		}

		// Path click opens pkg/mod.go at its first change (line 6: "return 100").
		s.click(basePt, 1)
		tab := waitFileTab(t, s, w, "pkg/mod.go")
		if got := curLine1(tab); got != 6 {
			t.Errorf("real header path click landed on line %d, want 6", got)
		}

		// CellDir click works too.
		s.open("keep.go")
		s.settle()
		w.setFocus(s.h, paneRight)
		s.frame()
		id = scrollHead("pkg/mod.go")
		dirPt = pathCenter(t, list, w.reviewRect(), id, 0)
		s.click(dirPt, 1)
		tab = waitFileTab(t, s, w, "pkg/mod.go")
		if got := curLine1(tab); got != 6 {
			t.Errorf("CellDir path click landed on line %d, want 6", got)
		}
	})

	// 2. Folded file's row: path opens file without unfolding; caret unfolds; rest does nothing.
	t.Run("folded_file_row", func(t *testing.T) {
		s.open("keep.go")
		s.settle()
		w.setFocus(s.h, paneRight)
		id := scrollHead("pkg/mod.go")
		fp, ok := list.ActionPoint(id, reviewcomp.ActFoldFile)
		if !ok {
			t.Fatal("no fold caret on pkg/mod.go")
		}
		s.click(screenOf(w, fp), 1)
		s.frame()
		s.frame()
		if !w.fileFoldedNow("pkg/mod.go") {
			t.Fatal("caret did not fold pkg/mod.go")
		}

		// Rest of folded file row is arrow and does nothing (does not unfold or open).
		id = scrollHead("pkg/mod.go")
		restPt := offPathPoint(t, list, w.reviewRect(), id)
		if got := w.shapeAt(restPt); got != port.CursorDefault {
			t.Errorf("shape over rest of folded file header = %v, want CursorDefault", got)
		}
		s.click(restPt, 1)
		s.settle()
		if !w.fileFoldedNow("pkg/mod.go") {
			t.Fatal("rest click unfolded file")
		}
		if w.cur.path == "pkg/mod.go" {
			t.Fatal("rest click on folded header opened file")
		}

		// Path click opens pkg/mod.go at first change and leaves it folded.
		basePt := pathCenter(t, list, w.reviewRect(), id, 1)
		if got := w.shapeAt(basePt); got != port.CursorPointer {
			t.Errorf("shape over folded path = %v, want CursorPointer", got)
		}
		s.click(basePt, 1)
		tab := waitFileTab(t, s, w, "pkg/mod.go")
		if got := curLine1(tab); got != 6 {
			t.Errorf("folded header path click landed on line %d, want 6", got)
		}
		if !w.fileFoldedNow("pkg/mod.go") {
			t.Error("path click unfolded the folded file")
		}
		// Caret still unfolds.
		w.setFocus(s.h, paneRight)
		id = scrollHead("pkg/mod.go")
		fp, _ = list.ActionPoint(id, reviewcomp.ActFoldFile)
		s.click(screenOf(w, fp), 1)
		s.frame()
		if w.fileFoldedNow("pkg/mod.go") {
			t.Error("caret did not unfold pkg/mod.go")
		}
	})

	// 3. Deleted files (text and binary): status line says deleted, nothing opens.
	t.Run("deleted_files", func(t *testing.T) {
		for _, title := range []string{"gone/del.go", "img/delbin.bin"} {
			s.open("keep.go")
			s.settle()
			w.setFocus(s.h, paneRight)
			id := scrollHead(title)
			pt := pathCenter(t, list, w.reviewRect(), id, 0)
			if got := w.shapeAt(pt); got != port.CursorPointer {
				t.Errorf("%s: shape over deleted path = %v, want CursorPointer", title, got)
			}
			s.click(pt, 1)
			s.settle()
			if w.cur.path != "keep.go" {
				t.Errorf("%s: deleted path click switched tab to %q", title, w.cur.path)
			}
			if _, opened := w.tabs[title]; opened {
				t.Errorf("%s: deleted file opened as a tab", title)
			}
			if msg := w.Message(); !strings.Contains(strings.ToLower(msg), "deleted") {
				t.Errorf("%s: status message = %q, want it to say deleted", title, msg)
			}
		}
		// Keyboard parity: cmd-alt-G on deleted file's excerpt says deleted and opens nothing.
		w.setFocus(s.h, paneRight)
		for _, it := range w.rv.shown.Items {
			if it.OldPath == "gone/del.go" {
				texts := w.ReviewComposite().Texts(it.Content)
				if len(texts) > 0 {
					list.ScrollToItem(texts[0])
					s.frame()
					list.FocusItem(paneHost{s.h}, texts[0])
					s.frame()
					w.Run(s.h, CmdItemToFile)
					s.frame()
					if w.cur.path != "keep.go" {
						t.Errorf("cmd-alt-G on deleted file opened %q", w.cur.path)
					}
					if msg := w.Message(); !strings.Contains(strings.ToLower(msg), "deleted") {
						t.Errorf("cmd-alt-G on deleted file status = %q, want deleted", msg)
					}
				}
				break
			}
		}
	})

	// 4. Binary file: path click opens binary file as a tab.
	t.Run("binary_file", func(t *testing.T) {
		s.open("keep.go")
		s.settle()
		w.setFocus(s.h, paneRight)
		id := scrollHead("img/asset.bin")
		pt := pathCenter(t, list, w.reviewRect(), id, 1)
		s.click(pt, 1)
		tab := waitFileTab(t, s, w, "img/asset.bin")
		if tab == nil || tab.path != "img/asset.bin" {
			t.Fatalf("binary file did not open as tab")
		}
	})

	// 5. Renamed file: opens NewPath ("new_name.go"), NOT OldPath ("old_name.go"), at its first change (line 12).
	t.Run("renamed_file", func(t *testing.T) {
		s.open("keep.go")
		s.settle()
		w.setFocus(s.h, paneRight)
		// Find the renamed file's header title (e.g. "old_name.go → new_name.go").
		var renTitle string
		for _, it := range w.rv.shown.Items {
			if it.NewPath == "new_name.go" {
				renTitle = it.Header.Title
				break
			}
		}
		if renTitle == "" {
			t.Fatal("premise: no review item for renamed file new_name.go")
		}
		id := scrollHead(renTitle)
		pt := pathCenter(t, list, w.reviewRect(), id, 0)
		s.click(pt, 1)
		tab := waitFileTab(t, s, w, "new_name.go")
		if _, hasOld := w.tabs["old_name.go"]; hasOld {
			t.Errorf("renamed file opened old_name.go instead of new_name.go")
		}
		if got := curLine1(tab); got != 12 {
			t.Errorf("renamed file landed on line %d, want 12", got)
		}
		// Pure rename (no content edits) opens pure_new.go at line 1.
		s.open("keep.go")
		s.settle()
		w.setFocus(s.h, paneRight)
		var pureTitle string
		for _, it := range w.rv.shown.Items {
			if it.NewPath == "pure_new.go" {
				pureTitle = it.Header.Title
				break
			}
		}
		if pureTitle == "" {
			t.Fatal("premise: no review item for pure_new.go")
		}
		pid := scrollHead(pureTitle)
		s.click(pathCenter(t, list, w.reviewRect(), pid, 0), 1)
		ptab := waitFileTab(t, s, w, "pure_new.go")
		if _, hasOld := w.tabs["pure_old.go"]; hasOld {
			t.Errorf("pure rename opened pure_old.go instead of pure_new.go")
		}
		if got := curLine1(ptab); got != 1 {
			t.Errorf("pure rename landed on line %d, want 1", got)
		}
	})

	// 6. Pure deletions (mid-file and EOF): opens file at the deletion line.
	t.Run("pure_deletion_first_change", func(t *testing.T) {
		for _, tc := range []struct {
			title    string
			wantLine int
		}{
			{"pdel_mid.go", 5},
			{"pdel_eof.go", 5}, // EOF boundary where trailing lines were deleted (matches changediff.go)
		} {
			s.open("keep.go")
			s.settle()
			w.setFocus(s.h, paneRight)
			id := scrollHead(tc.title)
			pt := pathCenter(t, list, w.reviewRect(), id, 0)
			s.click(pt, 1)
			tab := waitFileTab(t, s, w, tc.title)
			if got := curLine1(tab); got != tc.wantLine {
				t.Errorf("%s: pure deletion landed on line %d, want %d", tc.title, got, tc.wantLine)
			}
		}
	})
}

// TestPathClickPinnedCopyNearestItem covers clicking a pinned file header copy:
// opens at the item nearest to the pin (including while a scroll is pending),
// while clicking the rest of the pin does nothing (replaces piece 8's toTop).
func TestPathClickPinnedCopyNearestItem(t *testing.T) {
	l, s := fcSurface(t, 30)
	defer l.Close()
	w := l.W
	list := w.ReviewList()
	gh := fileHeadID(t, w, "gen/g.go")
	items := ffItemsOf(w, "gen/g.go")

	// Scroll to items[12] so gen/g.go is pinned and items[12] is nearest to the pin.
	list.ScrollToItem(items[12])
	s.frame()
	s.frame()
	pid, pr, ok := pinOf(w)
	if !ok || pid != gh {
		t.Fatalf("premise: gen/g.go not pinned: id=%v ok=%v", pid, ok)
	}

	// Clicking rest of pinned copy does nothing (no scroll to top, no tab switch).
	offPt := screenOf(w, port.Point{X: pr.Max.X - 30, Y: (pr.Min.Y + pr.Max.Y) / 2})
	if got := w.shapeAt(offPt); got != port.CursorDefault {
		t.Errorf("shape over rest of pinned header = %v, want CursorDefault", got)
	}
	s.click(offPt, 1)
	s.frame()
	s.frame()
	if id2, _, ok2 := pinOf(w); !ok2 || id2 != gh {
		t.Fatal("click on rest of pinned header scrolled pin away (piece 8 behavior not replaced)")
	}
	if w.cur.path == "gen/g.go" {
		t.Fatal("click on rest of pinned header opened gen/g.go")
	}

	// Expected line of items[12]: G12 is function #12 (each func is 4 lines after 4 header lines -> line 54: "return 2").
	wantItem := w.ReviewComposite().ItemOf(items[12])
	wantLine0, ok := itemFirstLine(wantItem)
	if !ok {
		t.Fatal("premise: items[12] has no line")
	}

	// Click pinned path while a ScrollEvent is pending (click while scrolling).
	pathPt := pathCenter(t, list, w.reviewRect(), gh, 1)
	if got := w.shapeAt(pathPt); got != port.CursorPointer {
		t.Errorf("shape over pinned path = %v, want CursorPointer", got)
	}
	list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: 8}})
	s.click(pathPt, 1)
	tab := waitFileTab(t, s, w, "gen/g.go")
	if got := curLine1(tab); got != wantLine0+1 {
		t.Errorf("pinned path click opened gen/g.go at line %d, want %d (items[12], not items[0])", got, wantLine0+1)
	}
}

// TestPathClickHeaderInsideHiddenSection verifies a file header shown inside a
// hidden section (Kept/unsaved file in hidden Generated section) opens on path
// click, while the section's own toggle and tick box keep working.
func TestPathClickHeaderInsideHiddenSection(t *testing.T) {
	const gen = "// Code generated by gen. DO NOT EDIT.\n\npackage gen\n\nfunc G() int {\n\treturn 1\n}\n"
	const genAfter = "// Code generated by gen. DO NOT EDIT.\n\npackage gen\n\nfunc G() int {\n\treturn 2\n}\n"
	base := map[string]string{
		"keep.go":  "package keep\n",
		"gen/g.go": gen,
		"app/a.go": "package app\n\nfunc A() int {\n\treturn 1\n}\n",
	}
	after := map[string]*string{
		"gen/g.go": strPtr(genAfter),
		"app/a.go": strPtr("package app\n\nfunc A() int {\n\treturn 2\n}\n"),
	}
	l, s, _ := openReviewFixture(t, base, after, false)
	w := l.W

	// Make an unsaved edit in gen/g.go so it is Kept (shown inside the hidden Generated section).
	s.open("gen/g.go")
	s.settle()
	tGen := w.tabs["gen/g.go"]
	if tGen == nil {
		t.Fatal("premise: gen/g.go tab not open")
	}
	off := strings.Index(tGen.doc.Buf.Snapshot().Text().String(), "return 2")
	tGen.ed.Jump(paneHost{s.h}, off, off)
	s.driver().Type("// dirty\n\t")
	s.frame()
	s.open("keep.go")
	s.settle()
	w.Run(s.h, CmdReviewReload)
	s.until("gen/g.go shown inside hidden Generated section", func() bool {
		if w.Busy() || w.rv.loading || w.codeBuilding() {
			return false
		}
		snap := w.ReviewComposite()
		hasHiddenGen := false
		hasGenFile := false
		for i := range snap.Len() {
			it := snap.Item(i)
			if it.Head != nil && it.Head.Kind == view.HeadLane && it.Head.Folded && strings.Contains(it.Head.Cells[0].Text, "Generated") {
				hasHiddenGen = true
			}
			if it.Head != nil && it.Head.Kind == view.HeadFile {
				if rit := snap.ItemOf(it.ID); rit != nil && rit.Header.Title == "gen/g.go" {
					hasGenFile = true
				}
			}
		}
		return hasHiddenGen && hasGenFile
	})

	w.setFocus(s.h, paneRight)
	list := w.ReviewList()
	gh := fileHeadID(t, w, "gen/g.go")
	list.ScrollToItem(gh)
	s.frame()
	s.frame()

	restPt := offPathPoint(t, list, w.reviewRect(), gh)
	if got := w.shapeAt(restPt); got != port.CursorDefault {
		t.Errorf("shape over rest of row inside hidden section = %v, want CursorDefault", got)
	}
	s.click(restPt, 1)
	s.frame()
	if w.Focus() == "file" {
		t.Fatalf("rest-of-row click inside hidden section opened file")
	}

	pt := pathCenter(t, list, w.reviewRect(), gh, 1)
	if got := w.shapeAt(pt); got != port.CursorPointer {
		t.Errorf("shape over path inside hidden section = %v, want CursorPointer", got)
	}
	s.click(pt, 1)
	tab := waitFileTab(t, s, w, "gen/g.go")
	if tab.path != "gen/g.go" {
		t.Fatalf("path click inside hidden section did not open gen/g.go")
	}
}

// TestPathClickSearchResultsHeads covers search results heads: single-hit,
// multi-hit, folded file head, ellipsized long path, deleted-on-disk file,
// rest-of-row no-op, fold caret, pointer shape, and keyboard parity.
func TestPathClickSearchResultsHeads(t *testing.T) {
	longDir := "very_long_directory_segment_one/very_long_directory_segment_two"
	longPath := longDir + "/very_long_results_filename_target.go"
	files := map[string]string{
		"a.go":   "package a\n\nfunc One() {}\nfunc Two() {}\nfunc Three() {}\nfunc Four() {}\nfunc Five() {}\n",
		"b.go":   "package b\n\nfunc One() {}\n",
		"del.go": "package del\n\nfunc One() {}\n",
		longPath: "package long\n\nfunc One() {}\n",
	}
	r := newDefRigOf(t, files)
	r.showHits(
		refLine("a.go", 3),
		refLine("a.go", 7),
		refLine("b.go", 3),
		refLine("del.go", 3),
		refLine(longPath, 3),
	)
	w := r.w
	res := w.listResults()
	list := res.list

	// 1. Multi-hit results file head (a.go): path click opens at first hit (line 3); rest does nothing; hand only on path/caret.
	aid := mbID(t, r, "file|a.go")
	list.ScrollToItem(aid)
	r.frame()
	r.frame()
	restPt := offPathPoint(t, list, w.reviewRect(), aid)
	if got := w.shapeAt(restPt); got != port.CursorDefault {
		t.Errorf("results open HeadFile rest shape = %v, want CursorDefault", got)
	}
	r.press(restPt, 0)
	r.frame()
	if w.Focus() == "file" && w.cur.path == "a.go" {
		t.Fatal("click on rest of results file head opened a.go")
	}
	pathPt := pathCenter(t, list, w.reviewRect(), aid, 0)
	if got := w.shapeAt(pathPt); got != port.CursorPointer {
		t.Errorf("results HeadFile path shape = %v, want CursorPointer", got)
	}
	r.press(pathPt, 0)
	r.settle()
	r.frame()
	if w.Focus() != "file" || w.cur.path != "a.go" {
		t.Fatalf("results multi-hit path click: focus=%q file=%q, want file a.go", w.Focus(), w.cur.path)
	}
	if got := curLine1(w.cur); got != 3 {
		t.Errorf("results multi-hit path click landed on line %d, want 3", got)
	}

	// 2. Folded results file head: caret folds; rest of row is arrow and does nothing; path click opens without unfolding.
	w.setFocus(r.h, paneRight)
	r.frame()
	r.press(foldPoint(t, r, aid), 0)
	r.frame()
	if !res.m.Folded("file|a.go") {
		t.Fatal("fold caret did not fold file|a.go")
	}
	restPt = offPathPoint(t, list, w.reviewRect(), aid)
	if got := w.shapeAt(restPt); got != port.CursorDefault {
		t.Errorf("results folded HeadFile rest shape = %v, want CursorDefault", got)
	}
	r.press(restPt, 0)
	r.frame()
	if !res.m.Folded("file|a.go") {
		t.Fatal("click on rest of folded results HeadFile unfolded it")
	}
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: restPt, Button: port.ButtonPrimary, Clicks: 2})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: restPt, Button: port.ButtonPrimary, Clicks: 2})
	r.frame()
	if w.Focus() == "file" || !res.m.Folded("file|a.go") {
		t.Fatalf("double-click on rest of results HeadFile acted: focus=%q folded=%v", w.Focus(), res.m.Folded("file|a.go"))
	}
	// Keyboard parity: CmdMbEnter on aimed folded multi-hit head opens a.go.
	res.setAim(aid)
	if !w.Run(r.h, CmdMbEnter) {
		t.Fatal("CmdMbEnter on aimed folded multi-hit results head returned false")
	}
	r.frame()
	if w.Focus() != "file" || w.cur.path != "a.go" {
		t.Fatalf("CmdMbEnter on folded results head: focus=%q file=%q", w.Focus(), w.cur.path)
	}

	// Path click on folded b.go opens b.go at line 3 without unfolding b.go.
	w.setFocus(r.h, paneRight)
	bid := mbID(t, r, "file|b.go")
	list.ScrollToItem(bid)
	r.frame()
	r.press(foldPoint(t, r, bid), 0)
	r.frame()
	if !res.m.Folded("file|b.go") {
		t.Fatal("fold caret did not fold file|b.go")
	}
	r.press(pathCenter(t, list, w.reviewRect(), bid, 0), 0)
	r.settle()
	r.frame()
	if w.Focus() != "file" || w.cur.path != "b.go" || curLine1(w.cur) != 3 {
		t.Fatalf("folded results path click: focus=%q file=%q line=%d", w.Focus(), w.cur.path, curLine1(w.cur))
	}
	if !res.m.Folded("file|b.go") {
		t.Error("path click on folded results file head unfolded it")
	}

	// 3. File deleted from disk after search: path click says deleted and opens nothing.
	w.setFocus(r.h, paneRight)
	delete(w.tabs, "del.go")
	delete(w.names, "del.go")
	delFull := filepath.Join(w.cfg.Root, "del.go")
	if err := os.Remove(delFull); err != nil {
		t.Fatal(err)
	}
	r.g.mu.Lock()
	r.g.fail[delFull] = os.ErrNotExist
	r.g.mu.Unlock()
	did := mbID(t, r, "file|del.go")
	list.ScrollToItem(did)
	r.frame()
	r.frame()
	r.press(pathCenter(t, list, w.reviewRect(), did, 0), 0)
	r.settle()
	r.frame()
	if w.cur.path == "del.go" {
		t.Fatal("deleted results file opened as a tab")
	}
	if msg := w.Message(); !strings.Contains(strings.ToLower(msg), "deleted") {
		t.Errorf("deleted results file status = %q, want deleted", msg)
	}

	// 4. Ellipsized long results path at narrow width.
	w.setFocus(r.h, paneRight)
	r.size.X = 460
	lid := mbID(t, r, "file|"+longPath)
	list.ScrollToItem(lid)
	r.frame()
	r.frame()
	r.press(pathCenter(t, list, w.reviewRect(), lid, 0), 0)
	r.settle()
	r.frame()
	if w.Focus() != "file" || w.cur.path != longPath {
		t.Fatalf("ellipsized results path click: focus=%q file=%q", w.Focus(), w.cur.path)
	}
}

// TestDoubleClickLineNumItemHeadAndPathTiming covers:
// - double-click on item's line number (review and results) opens file at that line (same as cmd-alt-G);
// - double-click on item heading's name (CellPlace, real and pinned) opens file at that item's line;
// - double-click in code still selects the word;
// - double-click on file header path opens ONCE (never twice, in both split and single-pane layouts);
// - modifier and right clicks do nothing;
// - keyboard parity (cmd-alt-G on live excerpt, deleted file copy, and aimed folded item head).
func TestDoubleClickLineNumItemHeadAndPathTiming(t *testing.T) {
	l, s := fcSurface(t, 12)
	defer l.Close()
	w := l.W
	list := w.ReviewList()
	gh := fileHeadID(t, w, "gen/g.go")
	items := ffItemsOf(w, "gen/g.go")
	snap := w.ReviewComposite()

	// 1. Double-click on an item heading's name (CellPlace, real header): opens gen/g.go at that item's line.
	list.ScrollToItem(items[3])
	s.frame()
	s.frame()
	want3, ok := itemFirstLine(snap.ItemOf(items[3]))
	if !ok {
		t.Fatal("premise: items[3] has no line")
	}
	pr, ok := list.PlaceRect(items[3])
	if !ok {
		t.Fatal("premise: no PlaceRect for items[3]")
	}
	placePt := screenOf(w, port.Point{X: pr.Min.X + 4, Y: (pr.Min.Y + pr.Max.Y) / 2})
	// Modifier / right double-click does nothing.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Mods: port.ModShift, Clicks: 2, Pos: placePt})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Clicks: 2, Pos: placePt})
	s.settle()
	if w.cur.path == "gen/g.go" {
		t.Fatal("modified/right double-click on item heading opened file")
	}
	// Plain primary double-click opens gen/g.go at items[3]'s line.
	s.click(placePt, 1)
	s.click(placePt, 2)
	tab := waitFileTab(t, s, w, "gen/g.go")
	if got := curLine1(tab); got != want3+1 {
		t.Errorf("item heading double-click landed on line %d, want %d", got, want3+1)
	}

	// 1b. Double-click on a PINNED item heading's name (CellPlace on card pin): opens gen/g.go at that item's line.
	s.open("a/a.go")
	s.settle()
	w.setFocus(s.h, paneRight)
	list.ScrollToItem(items[6])
	s.frame()
	list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: 5}})
	s.frame()
	s.frame()
	cid, _, ok := list.PinnedCard()
	if !ok || cid != items[6] {
		t.Fatalf("premise: items[6] card not pinned: cid=%v ok=%v", cid, ok)
	}
	want6, _ := itemFirstLine(snap.ItemOf(items[6]))
	cpr, ok := list.PlaceRect(items[6])
	if !ok {
		t.Fatal("premise: no PlaceRect for pinned card items[6]")
	}
	cplacePt := screenOf(w, port.Point{X: cpr.Min.X + 4, Y: (cpr.Min.Y + cpr.Max.Y) / 2})
	s.click(cplacePt, 1)
	s.click(cplacePt, 2)
	tab = waitFileTab(t, s, w, "gen/g.go")
	if got := curLine1(tab); got != want6+1 {
		t.Errorf("pinned item heading double-click landed on line %d, want %d", got, want6+1)
	}

	// 2. Double-click on a live review item's line number opens file at that exact line; double-click in code selects word.
	base2 := map[string]string{
		"keep.go": "package keep\n",
		"live.go": "package live\n\nfunc Alpha() int {\n\tx := 1\n\ty := 2\n\treturn x + y\n}\n",
	}
	after2 := map[string]*string{
		"live.go": strPtr("package live\n\nfunc Alpha() int {\n\tx := 10\n\ty := 20\n\treturn x + y\n}\n"),
	}
	l2, s2, _ := openReviewFixture(t, base2, after2, false)
	w2 := l2.W
	list2 := w2.ReviewList()
	s2.until("live.go live excerpt", func() bool {
		if w2.Busy() || w2.codeBuilding() {
			return false
		}
		sn := w2.ReviewComposite()
		its := ffItemsOf(w2, "live.go")
		if len(its) == 0 {
			return false
		}
		ts := sn.Texts(sn.ItemOf(its[0]).Content)
		return len(ts) > 0 && sn.PathOf(ts[0]) == "live.go"
	})
	w2.setFocus(s2.h, paneRight)
	s2.frame()
	snap2 := w2.ReviewComposite()
	liveItems := ffItemsOf(w2, "live.go")
	if len(liveItems) == 0 {
		t.Fatal("premise: no items for live.go")
	}
	list2.ScrollToItem(liveItems[0])
	s2.frame()
	s2.frame()
	texts := snap2.Texts(snap2.ItemOf(liveItems[0]).Content)
	if len(texts) == 0 {
		t.Fatal("premise: live.go item has no text item")
	}
	if p := snap2.PathOf(texts[0]); p != "live.go" {
		t.Fatalf("premise: expected live excerpt for live.go, got PathOf=%q", p)
	}
	ed := list2.EditorOf(texts[0])
	top, ok := list2.TextOrigin(texts[0])
	if ed == nil || !ok {
		t.Fatal("premise: live.go editor not painted")
	}
	minX, maxX := ed.LineNumX()
	_, rows := ed.PaintedRows()
	if len(rows) < 2 {
		t.Fatalf("premise: too few painted rows: %d", len(rows))
	}
	// Double-click in code selects the word and stays in review.
	codePt := screenOf(w2, port.Point{X: maxX + 36, Y: top + rows[0].Y + 4})
	s2.click(codePt, 1)
	s2.click(codePt, 2)
	s2.frame()
	if w2.cur.path == "live.go" {
		t.Fatal("double-click in code unexpectedly opened live.go")
	}
	if ed.Selections().Main().Empty() {
		t.Fatal("double-click in code did not select a word")
	}
	// Double-click on line number of rows[1] opens live.go at rows[1].Line + 1.
	lnPt := screenOf(w2, port.Point{X: (minX + maxX) / 2, Y: top + rows[1].Y + 4})
	s2.click(lnPt, 1)
	s2.click(lnPt, 2)
	tab2 := waitFileTab(t, s2, w2, "live.go")
	if got := curLine1(tab2); got != rows[1].Line+1 {
		t.Errorf("line-number double-click landed on line %d, want %d", got, rows[1].Line+1)
	}

	// 3. Double-click on file header path in LayoutFile (single-pane): opens ONCE and never selects a word in the revealed file tab.
	w.cfg.Layout = LayoutFile
	w.Run(s.h, CmdReviewPane)
	s.frame()
	list.ScrollToItem(gh)
	s.frame()
	s.frame()
	pathPt := pathCenter(t, list, w.reviewRect(), gh, 1)
	s.click(pathPt, 1)
	s.click(pathPt, 2)
	tab = waitFileTab(t, s, w, "gen/g.go")
	if !tab.ed.Selections().Main().Empty() {
		t.Errorf("click 2 of double-click on path leaked into opened file tab and selected %+v", tab.ed.Selections().Main())
	}

	// 4. Modifier and right clicks on file header path do nothing.
	w.Run(s.h, CmdReviewPane)
	s.frame()
	list.ScrollToItem(gh)
	s.frame()
	s.frame()
	pathPt = pathCenter(t, list, w.reviewRect(), gh, 1)
	for _, mods := range []port.Mods{port.ModShift, port.ModCmd, port.ModAlt, port.ModCtrl} {
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Mods: mods, Clicks: 1, Pos: pathPt})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Mods: mods, Pos: pathPt})
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Clicks: 1, Pos: pathPt})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonSecondary, Pos: pathPt})
	s.frame()
	if w.Focus() == "file" {
		t.Fatal("modifier or right click on file header path opened a tab")
	}

	// 5. Keyboard parity: cmd-alt-G (CmdItemToFile) on an aimed folded item head opens the file at that item's line.
	w.cfg.Layout = LayoutSplit
	s.open("a/a.go")
	s.settle()
	w.setFocus(s.h, paneRight)
	s.frame()
	it5 := snap.ItemOf(items[5])
	want5, _ := itemFirstLine(it5)
	w.setFolds(true, it5.Content)
	w.landHead(s.h, it5.Content)
	s.frame()
	if !w.Run(s.h, CmdItemToFile) {
		t.Fatal("CmdItemToFile on aimed folded item head returned false")
	}
	tab = waitFileTab(t, s, w, "gen/g.go")
	if got := curLine1(tab); got != want5+1 {
		t.Errorf("CmdItemToFile on aimed folded head landed on line %d, want %d", got, want5+1)
	}
}

// TestPathClickResultsLineNumDoubleClick verifies double-clicking a line number
// in a search results excerpt opens the file at that exact line, while
// double-clicking in code selects the word.
func TestPathClickResultsLineNumDoubleClick(t *testing.T) {
	files := map[string]string{
		"a.go": "package a\n\nfunc Alpha() {}\nfunc Beta() {}\nfunc Gamma() {}\nfunc Delta() {}\n",
	}
	r := newDefRigOf(t, files)
	r.showHits(refLine("a.go", 3), refLine("a.go", 5))
	w := r.w
	res := w.listResults()
	list := res.list
	r.frame()

	var codeID view.ItemID
	for _, pi := range list.PaintedItems() {
		if !pi.Head {
			codeID = pi.ID
			break
		}
	}
	if codeID == 0 {
		t.Fatal("premise: no painted results code item")
	}
	ed := list.EditorOf(codeID)
	top, ok := list.TextOrigin(codeID)
	if ed == nil || !ok {
		t.Fatal("premise: no results editor")
	}
	minX, maxX := ed.LineNumX()
	_, rows := ed.PaintedRows()
	if len(rows) < 1 {
		t.Fatalf("premise: no painted rows")
	}
	body := w.reviewRect()
	// Double-click in code selects word.
	codePt := port.Point{X: body.Min.X + maxX + 30, Y: body.Min.Y + top + rows[0].Y + 4}
	w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: codePt})
	w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: codePt})
	w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 2, Pos: codePt})
	w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: codePt})
	r.frame()
	if w.Focus() == "file" {
		t.Fatal("double-click in results code opened file")
	}
	if ed.Selections().Main().Empty() {
		t.Fatal("double-click in results code did not select a word")
	}

	// Double-click on line number opens a.go at that exact line.
	lnPt := port.Point{X: body.Min.X + (minX+maxX)/2, Y: body.Min.Y + top + rows[0].Y + 4}
	w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: lnPt})
	w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: lnPt})
	w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 2, Pos: lnPt})
	w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: lnPt})
	r.settle()
	r.frame()
	if w.Focus() != "file" || w.cur.path != "a.go" || curLine1(w.cur) != rows[0].Line+1 {
		t.Fatalf("results line-num double-click: focus=%q file=%q line=%d, want a.go:%d",
			w.Focus(), w.cur.path, curLine1(w.cur), rows[0].Line+1)
	}
}

// TestPathClickNeighbours verifies that existing neighbours — file tick box,
// fold caret, section tick, expand controls, comment button, and cmd-alt-G —
// all continue working alongside path click.
func TestPathClickNeighbours(t *testing.T) {
	l, s := fcSurface(t, 4)
	defer l.Close()
	w := l.W
	// Premise: gen/g.go's open tab holds the bytes the review loaded.
	// fcSurface writes them without telling the workspace; the tab's watch
	// (a poll) could notice after the review rested and bring them in
	// during the tick, which then skips the file's items as unsaved (the
	// FLAKES red). Tell it, as a host does, and wait for rest.
	w.CheckDisk(filepath.Join(w.cfg.Root, "gen/g.go"))
	s.until("gen/g.go's tab holds what the review loaded", func() bool {
		if w.Busy() || w.rv.loading || w.codeBuilding() {
			return false
		}
		if tb := w.tabs["gen/g.go"]; tb != nil {
			st, _ := tb.doc.Status()
			return st != view.SaveDiskChanged
		}
		return true
	})
	list := w.ReviewList()
	gh := fileHeadID(t, w, "gen/g.go")
	list.ScrollToItem(gh)
	s.frame()
	s.frame()

	// File tick box ticks the file without opening a tab.
	mp, ok := list.ActionPoint(gh, reviewcomp.ActMarkFile)
	if !ok {
		t.Fatal("no ActMarkFile on gen/g.go")
	}
	s.click(screenOf(w, mp), 1)
	s.frame()
	s.frame()
	if w.cur.path == "gen/g.go" {
		t.Fatal("file tick box opened gen/g.go")
	}
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "gen/g.go" && it.State != reviewdoc.Reviewed {
			t.Errorf("file tick box did not mark %s reviewed", it.Header.Title)
		}
	}

	// Fold caret folds and unfolds gen/g.go without opening a tab (piece 10: file-level fold).
	fp, ok := list.ActionPoint(gh, reviewcomp.ActFoldFile)
	if !ok {
		t.Fatal("no ActFoldFile on gen/g.go")
	}
	s.click(screenOf(w, fp), 1)
	s.frame()
	if !w.fileFoldedNow("gen/g.go") {
		t.Error("fold caret did not fold gen/g.go")
	}
	fp, _ = list.ActionPoint(gh, reviewcomp.ActFoldFile)
	s.click(screenOf(w, fp), 1)
	s.frame()
	if w.fileFoldedNow("gen/g.go") {
		t.Error("fold caret did not unfold gen/g.go")
	}

	// Section tick still ticks its section without opening a tab.
	snap := w.ReviewComposite()
	var secID view.ItemID
	var secAct string
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Head != nil && it.Head.Kind == view.HeadLane {
			for _, c := range it.Head.Cells {
				if strings.HasPrefix(c.Action, reviewcomp.ActMarkLane) {
					secID, secAct = it.ID, c.Action
					break
				}
			}
		}
		if secID != 0 {
			break
		}
	}
	if secID == 0 {
		t.Fatal("premise: no section tick cell")
	}
	list.ScrollToItem(secID)
	s.frame()
	sp, ok := list.ActionPoint(secID, secAct)
	if !ok {
		t.Fatal("no ActionPoint for section tick")
	}
	s.click(screenOf(w, sp), 1)
	s.frame()
	if w.Focus() == "file" {
		t.Fatal("section tick unexpectedly switched to file pane")
	}

	// Comment button (+) in a live review excerpt still opens composer.
	baseC := map[string]string{
		"keep.go": "package keep\n",
		"c.go":    "package c\n\nfunc C() int {\n\treturn 1\n}\n",
	}
	afterC := map[string]*string{
		"c.go": strPtr("package c\n\nfunc C() int {\n\treturn 2\n}\n"),
	}
	lc, sc, _ := openReviewFixture(t, baseC, afterC, false)
	wc := lc.W
	listC := wc.ReviewList()
	sc.settle()
	wc.setFocus(sc.h, paneRight)
	sc.frame()
	_, _, hoverPt, _ := plusLine(t, wc, 1)
	move(sc, hoverPt)
	_, _, btnAt, ok := plusAt(wc)
	if !ok {
		t.Fatal("premise: comment button did not appear on review excerpt")
	}
	click(sc, btnAt)
	if wc.comp == nil {
		t.Fatal("comment button click did not open composer")
	}
	sc.key("esc")
	sc.frame()
	_ = listC

	// Unused import guard for mbuf (used in TestPathClickSearchResultsHeads via ActFold/results helpers).
	_ = mbuf.ActOpenPath
}
