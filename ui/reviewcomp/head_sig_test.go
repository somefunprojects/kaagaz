package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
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

// Item headings show Go declaration signatures as code (including generic
// methods, multi-line signatures cut with "…", and deleted declarations from
// the base text), while non-Go files keep today's heading and narrow panes
// keep counts and badges on the row.
func TestItemHeadingShowsSignature(t *testing.T) {
	t.Run("generic_method_and_multiline_and_deleted", func(t *testing.T) {
		oldSrc := strings.Join([]string{
			"package p",
			"",
			"type Box[K comparable, V any] struct {",
			"\tm map[K]V",
			"}",
			"",
			"func (r *Box[K, V]) Get(k K) (V, bool) {",
			"\treturn r.m[k]",
			"}",
			"",
			"func (r *Box[K, V]) Drop(k K) error {",
			"\tdelete(r.m, k)",
			"\treturn nil",
			"}",
			"",
			"func Multi(",
			"\ta int,",
			"\tb string,",
			") error {",
			"\treturn nil",
			"}",
			"",
		}, "\n")
		newSrc := strings.Join([]string{
			"package p",
			"",
			"type Box[K comparable, V any] struct {",
			"\tm map[K]V",
			"}",
			"",
			"func (r *Box[K, V]) Get(k K) (V, bool) {",
			"\tv, ok := r.m[k]",
			"\treturn v, ok",
			"}",
			"",
			"func Multi(",
			"\ta int,",
			"\tb string,",
			"\tc bool,",
			") error {",
			"\treturn nil",
			"}",
			"",
		}, "\n")
		doc, _, bufs := buildReviewDocSplit(t, "box.go", oldSrc, newSrc, true)
		src := New(bufs)
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{ClaimMore: claim.More})

		got := map[string]bool{}
		for i := range snap.Len() {
			it := snap.Item(i)
			if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadItem {
				continue
			}
			for _, c := range it.Head.Cells {
				if c.Role == view.CellPlace {
					got[c.Text] = c.Code
				}
			}
		}
		for _, want := range []string{
			"func (r *Box[K, V]) Get(k K) (V, bool)",
			"func (r *Box[K, V]) Drop(k K) error",
			"func Multi(…",
		} {
			code, ok := got[want]
			if !ok || !code {
				t.Errorf("heading %q: present=%v code=%v (got=%v)", want, ok, code, got)
			}
		}

		// Render in textsurface at widths corresponding to 1100px and 800px panes
		// (and split panes ~68 and ~48 cols): headings paint with Go syntax colours,
		// counts keep their place on the same row.
		th := tintTheme()
		for _, cols := range []int{136, 100, 68, 48} {
			l := view.NewList(src, th.Code)
			l.SetTheme(th)
			l.Wrap = true
			sf := textsurface.New(l, textsurface.Options{Cols: cols, Rows: 40})
			sf.Frame(time.Unix(1_000_000, 0))
			g := sf.Grid()
			foundDrop, foundGet := false, false
			for r := range g.Rows {
				row := g.RowText(r)
				if !strings.Contains(row, "func (r *Box") {
					continue
				}
				// Keyword colour on "func"
				col := strings.Index(row, "func")
				if col >= 0 && g.At(r, col).FG != th.Syntax.Keyword {
					t.Errorf("at %d cols: 'func' in heading painted FG=%v, want Keyword=%v (row=%q)", cols, g.At(r, col).FG, th.Syntax.Keyword, row)
				}
				if strings.Contains(row, "+2") {
					foundGet = true
				} else if strings.Contains(row, "−3") {
					foundDrop = true
					if !strings.Contains(row, "public API changed") {
						t.Errorf("at %d cols: Drop badge pushed off signature row: %q", cols, row)
					}
				}
			}
			l.Close()
			if !foundDrop || !foundGet {
				t.Errorf("at %d cols: headings missing (drop=%v get=%v)", cols, foundDrop, foundGet)
			}
		}
	})

	t.Run("non_go_keeps_existing_heading", func(t *testing.T) {
		oldPy := "def greet(name):\n    return 'hi ' + name\n"
		newPy := "def greet(name):\n    return 'hello ' + name\n"
		doc, _, bufs := buildReviewDocSplit(t, "greet.py", oldPy, newPy, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{ClaimMore: claim.More})
		found := false
		for i := range snap.Len() {
			it := snap.Item(i)
			if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadItem {
				continue
			}
			for _, c := range it.Head.Cells {
				if c.Role == view.CellPlace {
					found = true
					if c.Code {
						t.Errorf("non-Go heading %q has Code=true, want false", c.Text)
					}
					if c.Text != "line 2" {
						t.Errorf("non-Go heading = %q, want %q", c.Text, "line 2")
					}
				}
			}
		}
		if !found {
			t.Fatal("premise: no item heading found for greet.py")
		}
	})

	t.Run("folded_heading_with_comment_note_keeps_note_and_counts", func(t *testing.T) {
		oldSrc := "package p\n\nfunc (s *Service) HandleLongRequest(ctx context.Context, id string) (int, error) {\n\treturn 1, nil\n}\n"
		newSrc := "package p\n\nfunc (s *Service) HandleLongRequest(ctx context.Context, id string) (int, error) {\n\treturn 2, nil\n}\n"
		doc, _, bufs := buildReviewDocSplit(t, "svc.go", oldSrc, newSrc, true)
		cid := doc.Items[0].Content
		src := New(bufs)
		t.Cleanup(src.Close)
		src.Update(doc, Options{
			ClaimMore: claim.More,
			Fold:      map[reviewdoc.ContentID]bool{cid: true},
			FoldNotes: map[reviewdoc.ContentID]string{cid: "1 draft"},
		})
		th := tintTheme()
		l := view.NewList(src, th.Code)
		l.SetTheme(th)
		l.Wrap = true
		sf := textsurface.New(l, textsurface.Options{Cols: 68, Rows: 20})
		sf.Frame(time.Unix(1_000_000, 0))
		g := sf.Grid()
		l.Close()
		var headRow string
		for r := range g.Rows {
			if row := g.RowText(r); strings.Contains(row, "func (s *Service)") {
				headRow = row
				break
			}
		}
		if headRow == "" {
			t.Fatal("folded signature heading not rendered")
		}
		for _, want := range []string{"+1", "−1", "lines", "1 draft"} {
			if !strings.Contains(headRow, want) {
				t.Errorf("folded heading row %q missing %q", headRow, want)
			}
		}
	})

	t.Run("deleted_go_file_keeps_single_deleted_heading", func(t *testing.T) {
		oldSrc := "package p\n\nfunc Gone(x int) string {\n\treturn \"\"\n}\n"
		root := t.TempDir()
		p := filepath.Join(root, "gone.go")
		if err := os.WriteFile(p, []byte(oldSrc), 0o644); err != nil {
			t.Fatal(err)
		}
		baseID := gitCommitBase(t, root)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if len(doc.Items) != 1 {
			t.Fatalf("deleted Go file produced %d items, want 1", len(doc.Items))
		}
		if doc.Items[0].Head != "" {
			t.Errorf("deleted Go file Item.Head = %q, want empty", doc.Items[0].Head)
		}
		src := New(&memBuffers{docs: map[string]*view.Document{}})
		t.Cleanup(src.Close)
		snap := src.Update(doc, Options{ClaimMore: claim.More})
		foundDeleted := false
		for i := range snap.Len() {
			it := snap.Item(i)
			if it.Kind != view.Header || it.Head == nil {
				continue
			}
			for _, c := range it.Head.Cells {
				if c.Code {
					t.Errorf("deleted Go file heading cell %q has Code=true, want false", c.Text)
				}
				if strings.Contains(c.Text, "deleted") {
					foundDeleted = true
				}
			}
		}
		if !foundDeleted {
			t.Errorf("deleted Go file did not render a \"deleted\" heading")
		}
	})
}
