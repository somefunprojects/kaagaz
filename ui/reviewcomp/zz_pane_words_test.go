package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// dirBuffers opens each file of root as it is on disk, once.
type dirBuffers struct {
	t    *testing.T
	root string
	docs map[string]*view.Document
}

func (m *dirBuffers) Name(p string) (string, error) { return p, nil }
func (m *dirBuffers) Release(string)                {}
func (m *dirBuffers) Open(name string) *view.Document {
	d, _ := m.Acquire(name)
	return d
}

func (m *dirBuffers) Acquire(name string) (*view.Document, error) {
	if d := m.docs[name]; d != nil {
		return d, nil
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, filepath.Join(m.root, name), buffer.Options{})
	if err != nil {
		return nil, err
	}
	m.t.Cleanup(d.Close)
	m.docs[name] = d
	return d, nil
}

// paneWordsFixture is a review of new files: empty, of 1 and 2 lines, an
// executable, a binary, a link, 64 more (past the pane's cap), and a file
// renamed and edited, which is not new.
func paneWordsFixture(t *testing.T) (*reviewdoc.Doc, *dirBuffers) {
	t.Helper()
	root := t.TempDir()
	write := func(rel, s string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "package a\n", 0o644)
	var long strings.Builder
	for i := range 40 {
		fmt.Fprintf(&long, "line %d of the moved file\n", i)
	}
	write("r.txt", long.String(), 0o644)
	base := gitCommitBase(t, root)
	if err := os.Remove(filepath.Join(root, "r.txt")); err != nil {
		t.Fatal(err)
	}
	write("r2.txt", strings.Replace(long.String(), "line 7 ", "LINE 7 ", 1), 0o644)
	write("e.txt", "", 0o644)
	write("one.txt", "x\n", 0o644)
	write("two.txt", "a\nb\n", 0o644)
	write("run.sh", "#!/bin/sh\necho\n", 0o755)
	write("b.bin", "a\x00b", 0o644)
	if err := os.Symlink("a.go", filepath.Join(root, "l")); err != nil {
		t.Fatal(err)
	}
	for i := range 64 {
		write(fmt.Sprintf("z%02d.txt", i), "z\n", 0o644)
	}
	cs, err := changeset.Load(context.Background(), root, base, "", changeset.Options{Git: diskGit})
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
	return sess.Doc(), &dirBuffers{t: t, root: root, docs: map[string]*view.Document{}}
}

// notesOf is the words of the notice rows of each file, by path.
func notesOf(snap *Snapshot) map[string][]string {
	out := map[string][]string{}
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Head == nil || vi.Head.Kind != view.HeadNotice {
			continue
		}
		ri := snap.ItemOf(vi.ID)
		if ri == nil {
			continue
		}
		p := ri.NewPath
		if p == "" {
			p = ri.OldPath
		}
		for _, c := range vi.Head.Cells {
			if c.Text != "" {
				out[p] = append(out[p], c.Text)
			}
		}
	}
	return out
}

// A file an agent creates says so in plain words on its "whole file"
// item's row, never the change set's name=value form (no raw form,
// ui/DECISIONS.md); the text form keeps that form (reviewtext tests).
func TestZZPaneWordsNewFile(t *testing.T) {
	doc, bufs := paneWordsFixture(t)
	src := New(bufs)
	t.Cleanup(src.Close)
	for _, more := range []string{claim.More, ""} {
		notes := notesOf(src.Update(doc, Options{ClaimMore: more}))
		want := map[string]string{
			"e.txt":   "new file, empty",
			"one.txt": "new file, 1 line",
			"two.txt": "new file, 2 lines",
			"run.sh":  "new file, 2 lines, mode 100755",
			"l":       "new link → a.go",
			"z00.txt": "new file, 1 line",
			"z63.txt": "new file, 1 line", // past the cap
		}
		for p, w := range want {
			if n := strings.Count(strings.Join(notes[p], "\n"), w); n != 1 {
				t.Errorf("more %v: %s says %q %d times, want once; its rows: %q", more, p, w, n, notes[p])
			}
		}
		for p, ws := range notes {
			for _, w := range ws {
				if strings.Contains(w, "add path=") || strings.Contains(w, "content=") || strings.Contains(w, "mode=") {
					t.Errorf("more %v: %s has the raw form %q", more, p, w)
				}
				if strings.HasPrefix(w, "new ") && (p == "r2.txt" || p == "b.bin") {
					t.Errorf("more %v: %s is not a new text file or link, says %q", more, p, w)
				}
			}
		}
	}
	renamed := false
	for _, it := range doc.Items {
		renamed = renamed || it.OldPath == "r.txt" && it.NewPath == "r2.txt"
	}
	if !renamed {
		t.Fatal("premise: r.txt → r2.txt is not a rename")
	}
}

var foldCount = regexp.MustCompile(`^[0-9][0-9,]* lines?$`)

// A folded item's count says "1 line", not "1 lines".
func TestZZPaneWordsFoldOneLine(t *testing.T) {
	doc, bufs := paneWordsFixture(t)
	src := New(bufs)
	t.Cleanup(src.Close)
	fold := map[reviewdoc.ContentID]bool{}
	for _, it := range doc.Items {
		fold[it.Content] = true
	}
	snap := src.Update(doc, Options{ClaimMore: claim.More, Fold: fold})
	seen := map[string]int{}
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Head == nil || vi.Head.Kind != view.HeadItem {
			continue
		}
		for _, c := range vi.Head.Cells {
			if foldCount.MatchString(c.Text) {
				seen[c.Text]++
			}
		}
	}
	if seen["1 lines"] > 0 || seen["1 line"] == 0 || seen["2 lines"] == 0 {
		t.Errorf("fold counts %v: want \"1 line\" and \"2 lines\", never \"1 lines\"", seen)
	}
}

// The banner of changed items says "1 item", as the fold's count.
func TestZZPaneWordsBannerOne(t *testing.T) {
	c := noteCount{changed: 1}
	if got := c.words(); !strings.HasPrefix(got, "1 item changed since last viewed") {
		t.Errorf("one changed: %q", got)
	}
}
