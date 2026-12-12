package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// No row of the pane shows the change set's raw form ("delete path=…
// mode=…"), whatever the change's kind: one function words them all
// (rowWords). The text form keeps the raw form (reviewtext tests).
func TestZZRowWordsEveryKind(t *testing.T) {
	root := t.TempDir()
	write := func(rel, s string, m os.FileMode) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), m); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, rel string) {
		if err := os.Symlink(target, filepath.Join(root, rel)); err != nil {
			t.Fatal(err)
		}
	}
	rm := func(rels ...string) {
		for _, rel := range rels {
			if err := os.Remove(filepath.Join(root, rel)); err != nil {
				t.Fatal(err)
			}
		}
	}
	long := strings.Repeat("a line of text that stays the same\n", 30)
	huge := strings.Repeat("h\n", 1500) // over HugeBytes below
	write("d0.txt", "", 0o644)
	write("d1.txt", "x\n", 0o644)
	write("d3.txt", "a\nb\nc\n", 0o644)
	write("d5.sh", "#!/bin/sh\necho\n", 0o755)
	write("db.bin", "a\x00b", 0o644)
	write("dh.txt", huge, 0o644)
	link("d1.txt", "dl")
	write("r1.txt", long, 0o644)
	write("r2.txt", long+"x\n", 0o644)
	write("r3.txt", long+"y\n", 0o644)
	write("m.txt", "m\n", 0o644)
	write("mb.bin", "a\x00b", 0o644)
	write("t.txt", "t\n", 0o644)
	write("eol.txt", "a\nb\n", 0o644)
	write("bom.txt", "a\n", 0o644)
	base := gitCommitBase(t, root)

	rm("d0.txt", "d1.txt", "d3.txt", "d5.sh", "db.bin", "dh.txt", "dl", "r1.txt", "r2.txt", "r3.txt", "t.txt")
	write("r1b.txt", long, 0o644)                   // renamed
	write("r2b.txt", long+"X\n", 0o644)             // renamed and edited
	write("r3b.txt", long+"y\n", 0o755)             // renamed, mode changed
	for _, p := range []string{"m.txt", "mb.bin"} { // mode only
		if err := os.Chmod(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link("m.txt", "t.txt") // a file become a link
	write("ah.txt", strings.Repeat("g\n", 1600), 0o644)
	write("a0.txt", "", 0o644)
	write("eol.txt", "a\r\nb\r\n", 0o644)
	write("bom.txt", "\xef\xbb\xbfa\n", 0o644)
	for _, p := range []string{"big/1", "big/2", "big/3", "big/4"} { // too large to examine
		write(p, "b\n", 0o644)
	}
	cs, err := changeset.Load(context.Background(), root, base, "", changeset.Options{Git: diskGit, HugeBytes: 2000, ExamineFiles: 2})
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
	var kinds []changeset.Kind
	for _, it := range doc.Items {
		for _, e := range it.Excerpts {
			if !slices.Contains(kinds, e.Kind) {
				kinds = append(kinds, e.Kind)
			}
		}
	}
	// the kinds a change set makes (the others are no longer produced)
	for _, k := range []changeset.Kind{changeset.KindAdd, changeset.KindDelete, changeset.KindRename, changeset.KindMode,
		changeset.KindHunk, changeset.KindEOL, changeset.KindBOM, changeset.KindReplace, changeset.KindUnexamined} {
		if !slices.Contains(kinds, k) {
			t.Errorf("premise: no change of kind %v (kinds %v)", k, kinds)
		}
	}
	src := New(&dirBuffers{t: t, root: root, docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	for _, more := range []string{claim.More, ""} {
		notes := notesOf(src.Update(doc, Options{ClaimMore: more}))
		for p, ws := range notes {
			for _, w := range ws {
				for _, raw := range []string{"path=", "mode=", "content=", "from=", "blob="} {
					if strings.Contains(w, raw) {
						t.Errorf("more %q: %s: a row has the raw form: %q", more, p, w)
					}
				}
			}
		}
		for p, w := range map[string]string{
			"d0.txt":   "deleted, empty",
			"d1.txt":   "deleted, 1 line",
			"d3.txt":   "deleted, 3 lines",
			"d5.sh":    "deleted, 2 lines, mode 100755",
			"dh.txt":   "deleted, too large to show",
			"dl":       "deleted link → d1.txt",
			"a0.txt":   "new file, empty",
			"ah.txt":   "new file, too large to show",
			"r1b.txt":  "renamed from r1.txt",
			"r2b.txt":  "renamed from r2.txt",
			"r3b.txt":  "renamed from r3.txt",
			"r3b.txt ": "mode 100644 → 100755",
			"m.txt":    "mode 100644 → 100755",
			"t.txt":    "mode 100644 → 120000",
			"eol.txt":  "line endings",
			"bom.txt":  "byte order mark",
		} {
			if !slices.ContainsFunc(notes[strings.TrimSpace(p)], func(s string) bool { return strings.HasPrefix(s, w) }) {
				t.Errorf("more %q: %s: no row says %q: %q", more, p, w, notes[p])
			}
		}
	}
}

// Every kind and content, as rowWords words it: never the raw form.
func TestZZRowWordsTable(t *testing.T) {
	b := &builder{}
	for k := changeset.KindAdd; k <= changeset.KindUnexamined; k++ {
		for c := changeset.Content(0); c <= changeset.Submodule; c++ {
			for _, parts := range [][]reviewdoc.Part{nil, {{Old: []byte("o"), New: []byte("n")}}} {
				it := &reviewdoc.Item{NewPath: "p", Excerpts: []reviewdoc.Excerpt{{Kind: k, Path: "q", From: "f", OldMode: 0o100644, NewMode: 0o100755, Content: c, Detail: "d", Parts: parts}}}
				w := b.rowWords(it, 0)
				for _, raw := range []string{"path=", "mode=", "content=", "from=", "blob="} {
					if w == "" || strings.Contains(w, raw) {
						t.Errorf("%v %v: %q", k, c, w)
					}
				}
			}
		}
	}
}
