package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (fold during build): Source.Begin stores o.FoldFiles without cloning it
// (ui/reviewcomp/project.go:1139; ui/codeview.go:243 passes cv.foldFiles
// directly). Mutating the caller's FoldFiles map while a sliced build is in
// progress mutates b.o.FoldFiles mid-build:
//   - Opening a folded file after its rows were already built commits a
//     snapshot that still has the file folded while Snapshot.FoldsFiles claims
//     it is open (so the UI never starts a rebuild and the file stays stuck).
//   - Folding a file mid-build splits its rows into open items followed by a
//     duplicate folded head, or commits it open while FoldsFiles claims folded.
func TestZZFFMidBuildFoldMutatesOptionsAlias(t *testing.T) {
	t.Run("open_mid_build_commits_lying_FoldsFiles", func(t *testing.T) {
		f := newFFFixture(t, 30)
		doc := f.sess.Doc()
		s := New(f.bufs)
		defer s.Close()

		files := map[string]bool{"a/a.go": true}
		o := Options{
			Fold:      map[reviewdoc.ContentID]bool{},
			FoldSig:   map[reviewdoc.ContentID][32]byte{},
			FoldNotes: map[reviewdoc.ContentID]string{},
			FoldFiles: files,
		}
		s.Begin(doc, o)
		// Advance until a/a.go's first run is built, while the build is still in progress.
		progressed := false
		for range 50 {
			if s.Step(4*tickRow, 0) {
				t.Fatal("premise: build finished before we could mutate FoldFiles mid-build")
			}
			if s.bd != nil && s.bd.phase == passRows && s.bd.i >= 3 {
				progressed = true
				break
			}
		}
		if !progressed {
			t.Fatal("premise: build never reached passRows")
		}

		// Caller opens a/a.go by deleting from its FoldFiles map (as Workspace.foldFile does).
		delete(files, "a/a.go")

		// Finish the build.
		for !s.Step(4*tickRow, 0) {
		}
		snap := s.Current()

		// Either the snapshot actually opened a/a.go (all item heads present, no folded heads),
		// OR snap.FoldsFiles(files) MUST be false so the caller knows to rebuild.
		gotRows := ffRows(snap, "a/a.go")
		hasFolded := strings.Contains(gotRows, "F+")
		if hasFolded && snap.FoldsFiles(files) {
			t.Fatalf("after opening a/a.go mid-build: snapshot still shows folded heads (%q) yet FoldsFiles(%v) reports true (caller will never rebuild)", gotRows, files)
		}
		if !hasFolded && strings.Count(gotRows, "H") != len(f.items("a/a.go")) {
			t.Fatalf("after opening a/a.go mid-build: torn rows %q (want %d item heads)", gotRows, len(f.items("a/a.go")))
		}
	})

	t.Run("fold_mid_build_splits_one_file_run", func(t *testing.T) {
		f := newFFFixture(t, 40)
		doc := f.sess.Doc()
		s := New(f.bufs)
		defer s.Close()

		// Non-nil empty map (as cv.foldFiles is after any earlier fold+open).
		files := map[string]bool{}
		o := Options{
			Fold:      map[reviewdoc.ContentID]bool{},
			FoldSig:   map[reviewdoc.ContentID][32]byte{},
			FoldNotes: map[reviewdoc.ContentID]string{},
			FoldFiles: files,
		}
		s.Begin(doc, o)
		// Step into the middle of big/big.go's rows.
		for range 200 {
			if s.Step(2*tickRow, 0) {
				t.Fatal("premise: build finished before reaching middle of big/big.go")
			}
			if s.bd != nil && s.bd.phase == passRows && s.bd.i >= 10 {
				break
			}
		}
		// Caller folds big/big.go mid-build (mutating the shared map in place).
		files["big/big.go"] = true

		for !s.Step(8*tickRow, 0) {
		}
		snap := s.Current()
		gotRows := ffRows(snap, "big/big.go")
		if strings.Contains(gotRows, "F+") && strings.Contains(gotRows, "H") {
			t.Fatalf("folding big/big.go mid-build produced a torn snapshot mixing open items and a folded head: %q", gotRows)
		}
		if !strings.Contains(gotRows, "F+") && snap.FoldsFiles(files) {
			t.Fatalf("folding big/big.go mid-build left it open (%q) yet FoldsFiles(%v) reports true", gotRows, files)
		}
	})
}

// NIT (hidden section + Kept): when a file in a hidden section has 1 Kept item
// and 2 hidden items, folding it writes "3 items" (len(doc.FileContents)) on
// its folded head even though the fold holds only the 1 shown item and opening
// it reveals only 1 item.
func TestZZFFHiddenSectionKeptFoldedItemCount(t *testing.T) {
	f := newFFFixture(t, 2)
	f.write("t/t_test.go", "package t\n\nfunc T1() int {\n\treturn 1\n}\n\nfunc T2() int {\n\treturn 2\n}\n\nfunc T3() int {\n\treturn 3\n}\n")
	f.baseID = gitCommitBase(t, f.root)
	// T1 has //nolint (Kept); T2 and T3 are ordinary test changes (hidden when Tests is hidden).
	f.write("t/t_test.go", "package t\n\nfunc T1() int {\n\treturn 11 //nolint\n}\n\nfunc T2() int {\n\treturn 22\n}\n\nfunc T3() int {\n\treturn 33\n}\n")
	var err error
	if f.sess, err = reviewdoc.Open(reviewdoc.NewMemStore(), f.load(), reviewdoc.Options{}); err != nil {
		t.Fatal(err)
	}
	doc := f.sess.Doc()
	if len(doc.FileContents("t/t_test.go")) != 3 {
		t.Fatalf("premise: expected 3 items in t/t_test.go, got %d", len(doc.FileContents("t/t_test.go")))
	}

	s := New(f.bufs)
	defer s.Close()
	o := ffOpts(nil, "t/t_test.go")
	o.Hide = Hidden(0).With(reviewdoc.SectionTests, true)
	snap := s.Update(doc, o)

	for i := 0; i < snap.Len(); i++ {
		x := snap.Item(i)
		if x.Head != nil && x.Head.Kind == view.HeadFile && snap.ItemOf(x.ID) != nil && snap.ItemOf(x.ID).Header.Title == "t/t_test.go" {
			cs := snap.FoldedItems(x.ID)
			if len(cs) != 1 {
				t.Fatalf("premise: expected 1 kept item in folded run, got %d", len(cs))
			}
			var words []string
			for _, c := range x.Head.Cells {
				if c.Text != "" {
					words = append(words, c.Text)
				}
			}
			got := strings.Join(words, " ")
			if strings.Contains(got, "3 items") {
				t.Fatalf("folded head in hidden Tests section says %q although only %d kept item is shown/hidden under the fold", got, len(cs))
			}
			return
		}
	}
	t.Fatal("premise: no folded file head found for t/t_test.go")
}
