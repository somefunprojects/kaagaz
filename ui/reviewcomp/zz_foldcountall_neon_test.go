package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG: In ui/reviewcomp/project.go:1010-1025, Snapshot.foldWords only checks
// `w == "" && hunk` after iterating it.Excerpts and does not track whether a
// whole-file excerpt (Kind != KindHunk) was seen with rowWords count n == -1.
// When an item holds both a whole-file excerpt with no count (e.g. KindRename
// or KindMode, via FileChange.Grouped or FileChange.Units from a host loader)
// and a KindHunk excerpt, foldWords falls through to linesWord(FoldedLines(rows)),
// stating a line count (counting the meta row plus hunk lines) that the open
// whole-file row does not state.
func TestZZFoldCountAllNeonWholeFileWithHunkDoesNotFallThroughToFoldedLines(t *testing.T) {
	baseText := []byte("alpha\nbeta\ngamma\n")
	newText := []byte("alpha\nBETA\ngamma\n")
	hunks, err := changeset.DiffText(context.Background(), baseText, newText)
	if err != nil {
		t.Fatal(err)
	}
	if len(hunks) != 1 {
		t.Fatalf("premise: got %d hunks, want 1", len(hunks))
	}

	cases := []struct {
		name string
		fc   *changeset.FileChange
	}{
		{
			name: "rename_with_edits_grouped",
			fc: &changeset.FileChange{
				Status:     changeset.Renamed,
				OldPath:    "old.txt",
				NewPath:    "new.txt",
				Old:        changeset.Entry{Mode: changeset.ModeFile, Data: baseText},
				New:        changeset.Entry{Mode: changeset.ModeFile, Data: newText},
				Content:    changeset.Text,
				Similarity: 80,
				Grouped:    true,
				Changes: []changeset.Change{
					{Kind: changeset.KindRename, Path: "new.txt", From: "old.txt", Similarity: 80},
					{Kind: changeset.KindHunk, Path: "new.txt", Hunks: hunks},
				},
			},
		},
		{
			name: "mode_with_edits_grouped",
			fc: &changeset.FileChange{
				Status:  changeset.Modified,
				OldPath: "run.sh",
				NewPath: "run.sh",
				Old:     changeset.Entry{Mode: changeset.ModeFile, Data: baseText},
				New:     changeset.Entry{Mode: changeset.ModeExec, Data: newText},
				Content: changeset.Text,
				Grouped: true,
				Changes: []changeset.Change{
					{Kind: changeset.KindMode, Path: "run.sh", OldMode: changeset.ModeFile, NewMode: changeset.ModeExec},
					{Kind: changeset.KindHunk, Path: "run.sh", Hunks: hunks},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, tc.fc.NewPath), newText, 0o644); err != nil {
				t.Fatal(err)
			}
			cs := &changeset.ChangeSet{
				Dir:   root,
				Base:  changeset.Rev{Spec: "HEAD", Tree: "0000000000000000000000000000000000000000"},
				Files: []*changeset.FileChange{tc.fc},
			}
			l, err := ledger.Build(cs)
			if err != nil {
				t.Fatal(err)
			}
			sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
			if err != nil {
				t.Fatal(err)
			}
			doc := sess.Doc()
			if len(doc.Items) != 1 || !slices.ContainsFunc(doc.Items[0].Excerpts, func(e reviewdoc.Excerpt) bool { return e.Kind != changeset.KindHunk }) {
				t.Fatalf("premise: got %d items, want 1 grouped whole-file+hunk item", len(doc.Items))
			}
			it := doc.Items[0]

			src := New(&dirBuffers{t: t, root: root, docs: map[string]*view.Document{}})
			defer src.Close()

			openSnap := src.Update(doc, Options{ClaimMore: claim.More})
			var openTexts []string
			for i := range openSnap.Len() {
				x := openSnap.Item(i)
				if x.Head == nil || openSnap.ItemOf(x.ID) != it {
					continue
				}
				if x.Head.Kind == view.HeadItem || x.Head.Kind == view.HeadNotice {
					for _, c := range x.Head.Cells {
						openTexts = append(openTexts, c.Text)
					}
				}
			}

			foldSnap := src.Update(doc, Options{
				ClaimMore: claim.More,
				Fold:      map[reviewdoc.ContentID]bool{it.Content: true},
				FoldSig:   map[reviewdoc.ContentID][32]byte{},
				FoldNotes: map[reviewdoc.ContentID]string{},
			})
			hd, ok := foldSnap.Head(it.Content)
			if !ok {
				t.Fatal("premise: missing head")
			}
			var got string
			var folded bool
			for i := range foldSnap.Len() {
				if x := foldSnap.Item(i); x.ID == hd {
					folded = x.Head.Folded
					for k, c := range x.Head.Cells {
						if c.Role == view.CellSpring && k+1 < len(x.Head.Cells) {
							got = x.Head.Cells[k+1].Text
							break
						}
					}
					break
				}
			}
			if !folded {
				t.Fatal("premise: item did not fold")
			}
			if got != "" {
				t.Errorf("%s: folded head states %q, which open rows %q do not state", tc.name, got, openTexts)
			}
		})
	}
}

// SMALL: In ui/reviewcomp/project.go:1058-1060, when a folded item has no count
// (w == "") AND a fold note (FoldNotes[c] != "", st.foldCells == 3, e.g.
// "1 draft" or "unsaved"), slices.Delete deletes both CellSpring and the empty
// CellDim, dropping the spring that keeps the fold note right-aligned against
// the right edge of the head row. The note jumps to the left side right after
// the item's place/reasons instead of staying right-aligned like every other
// folded item's note.
func TestZZFoldCountAllNeonNoCountFoldNoteKeepsSpringRightAligned(t *testing.T) {
	r := newRev3Repo(t)
	r.write("a.txt", "a\n", 0o644)
	r.write("eol.txt", "a\nb\n", 0o644)
	r.write("m.txt", "m\n", 0o644)
	r.git("init", "-q")
	r.git("add", "-A")
	r.git("commit", "-qm", "base")

	r.write("four.txt", "1\n2\n3\n4\n", 0o644)
	r.write("eol.txt", "a\r\nb\r\n", 0o644)
	if err := os.Chmod(filepath.Join(r.root, "m.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.write("b.bin", "a\x00b\n", 0o644)

	cs, err := changeset.Load(context.Background(), r.root, "HEAD", "", changeset.Options{Git: diskGit})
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
	doc := sess.Doc()

	f := map[reviewdoc.ContentID]bool{}
	notes := map[reviewdoc.ContentID]string{}
	for _, it := range doc.Items {
		f[it.Content] = true
		notes[it.Content] = "1 draft"
	}

	src := New(&dirBuffers{t: t, root: r.root, docs: map[string]*view.Document{}})
	defer src.Close()
	snap := src.Update(doc, Options{
		ClaimMore: claim.More,
		Fold:      f,
		FoldSig:   map[reviewdoc.ContentID][32]byte{},
		FoldNotes: notes,
	})

	th := tintTheme()
	lst := view.NewList(src, th.Code)
	defer lst.Close()
	lst.SetTheme(th)
	sf := textsurface.New(lst, textsurface.Options{Cols: 120, Rows: 200})
	sf.Frame(time.Unix(1_000_000, 0))
	g := sf.Grid()

	noteCol := func(title string) (int, string) {
		for row := range g.Rows {
			if fs := strings.Fields(g.RowText(row)); len(fs) > 0 && fs[0] == title {
				for k := row + 1; k < min(row+5, g.Rows); k++ {
					s := g.RowText(k)
					if strings.Contains(s, "1 draft") {
						return strings.Index(s, "1 draft"), s
					}
				}
			}
		}
		return -1, ""
	}

	refCol, refRow := noteCol("four.txt")
	if refCol < 100 {
		t.Fatalf("premise: four.txt fold note at col %d (want right-aligned >= 100): %q", refCol, refRow)
	}

	for _, title := range []string{"eol.txt", "m.txt", "b.bin"} {
		var head *view.HeadRow
		for _, it := range doc.Items {
			if it.Header.Title == title && slices.ContainsFunc(it.Excerpts, func(e reviewdoc.Excerpt) bool { return e.Kind != changeset.KindHunk }) {
				if hd, ok := snap.Head(it.Content); ok {
					for i := range snap.Len() {
						if x := snap.Item(i); x.ID == hd {
							head = x.Head
							break
						}
					}
				}
			}
		}
		if head == nil || !head.Folded {
			t.Fatalf("premise: %s not folded", title)
		}
		hasSpring := slices.ContainsFunc(head.Cells, func(c view.HeadCell) bool { return c.Role == view.CellSpring })
		col, rowText := noteCol(title)
		if !hasSpring || col < refCol-2 {
			t.Errorf("%s folded with FoldNote=\"1 draft\": CellSpring=%v, note at col %d (ref four.txt at col %d): %q",
				title, hasSpring, col, refCol, rowText)
		}
	}
}
