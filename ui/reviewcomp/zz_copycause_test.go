package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/readback"
	"github.com/somefunprojects/kaagaz/view"
)

// copyCauseRig builds the review of base → target (files by name, both
// as on disk) and says, per item, whether it is live and its head's words.
type copyCauseRig struct {
	doc  *reviewdoc.Doc
	snap *Snapshot
}

func newCopyCauseRig(t *testing.T, base, target map[string]string, now ...map[string]string) *copyCauseRig {
	t.Helper()
	root := t.TempDir()
	write := func(files map[string]string) {
		for rel, body := range files {
			p := filepath.Join(root, rel)
			if body == "\x00gone" {
				os.Remove(p)
				continue
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(base)
	baseID := gitCommitBase(t, root)
	write(target)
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
	texts := map[string]string{}
	for k, v := range base {
		texts[k] = v
	}
	for k, v := range target {
		if v == "\x00gone" {
			delete(texts, k)
		} else {
			texts[k] = v
		}
	}
	for _, m := range now { // the editor's text, where it is not the review's target
		for k, v := range m {
			texts[k] = v
		}
	}
	bufs := &lazyMemBuffers{t: t, texts: texts, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range bufs.docs {
			vd.Close()
		}
	})
	src := New(bufs)
	t.Cleanup(src.Close)
	doc := sess.Doc()
	src.Update(doc, Options{ReloadKey: "ctrl-alt-L"})
	return &copyCauseRig{doc: doc, snap: src.Current()}
}

// item finds the item of path whose Decls hold decl ("" for any).
func (r *copyCauseRig) item(t *testing.T, path, decl string) *reviewdoc.Item {
	t.Helper()
	for _, it := range r.doc.Items {
		if (it.NewPath == path || it.OldPath == path) && (decl == "" || slices.Contains(it.Decls, decl)) {
			return it
		}
	}
	t.Fatalf("no item %s %s", path, decl)
	return nil
}

func (r *copyCauseRig) live(it *reviewdoc.Item) bool {
	return slices.Contains(r.snap.LiveItems(), it.Content)
}

func (r *copyCauseRig) head(t *testing.T, it *reviewdoc.Item) string {
	t.Helper()
	id, ok := r.snap.Head(it.Content)
	if !ok {
		t.Fatalf("no head for %v", it.Decls)
	}
	i, ok := r.snap.Index(id)
	if !ok {
		t.Fatal("head not in the snapshot")
	}
	var words []string
	for _, c := range r.snap.Item(i).Head.Cells {
		words = append(words, c.Text)
	}
	return strings.Join(words, "|")
}

// TestCopyCauseBackslashIsLive: the owner's review drew "func OrderKeys"
// of a new file (review/reviewdoc/callorder.go at a768e403a) as a read-only
// copy. The file is plain ASCII with a final newline and no CR; its only
// oddity is a backslash in a Go string ("\x00"). The document escapes a
// backslash as `\\`, so the line was not Exact and the whole part a copy.
// A backslash is the file's own visible byte: such items are live,
// whatever else is on the line that the file shows as itself (at a line's
// end, Windows paths, raw strings); with a hidden character too, the item
// is a copy and its head says why.
func TestCopyCauseBackslashIsLive(t *testing.T) {
	text := "package p\n\nimport \"strings\"\n\n" +
		"// Plain is a plain function.\nfunc Plain() int {\n\treturn 1\n}\n\n" +
		"// Keys joins with a NUL.\nfunc Keys(s []string) string {\n\treturn \"k\\x00\" + strings.Join(s, \"\\x00\")\n}\n\n" +
		"// EndSlash ends a line with a backslash.\nfunc EndSlash() string {\n\treturn `a\\` // \\\n}\n\n" +
		"// Win is a Windows path.\nfunc Win() string {\n\treturn \"C:\\\\Users\\\\x\\\\y.txt\"\n}\n\n" +
		"// Raw is a raw string.\nfunc Raw() string {\n\treturn `C:\\Users\\x\\d+\\.go$`\n}\n\n" +
		"// Hidden has a backslash and a zero-width space.\nfunc Hidden() string {\n\treturn \"\\n\u200b\"\n}\n\n" +
		"// Mixed has a look-alike letter.\nfunc Mixed() string {\n\treturn \"\\t\" + \"p\u0430ss\"\n}\n"
	r := newCopyCauseRig(t, map[string]string{"a.go": "package p\n"}, map[string]string{"b.go": text})
	for _, decl := range []string{"func Plain", "func Keys", "func EndSlash", "func Win", "func Raw"} {
		it := r.item(t, "b.go", decl)
		if !r.live(it) {
			t.Errorf("%s is a read-only copy: %s", decl, r.head(t, it))
		}
		if h := r.head(t, it); strings.Contains(h, "read-only") {
			t.Errorf("%s is live but its head says %q", decl, h)
		}
	}
	// the text form is unchanged: every backslash reads back as the byte
	for _, it := range r.doc.Items {
		for _, l := range it.Lines() {
			if l.Kind != reviewdoc.LineNew || l.Hex {
				continue
			}
			pt := it.Excerpts[l.Excerpt].Parts[l.Part]
			want := strings.TrimSuffix(string(pt.New[l.Off:l.Off+l.Len]), "\n")
			if got, ok := readback.Decode(l.Text[l.Prefix:], false); !ok || string(got) != want {
				t.Errorf("%q reads back as %q, want %q", l.Text, got, want)
			}
		}
	}
	for decl, why := range map[string]string{"func Hidden": "read-only copy: hidden characters", "func Mixed": "read-only copy: look-alike letters"} {
		it := r.item(t, "b.go", decl)
		if r.live(it) {
			t.Errorf("%s is live", decl)
		}
		if h := r.head(t, it); !strings.Contains(h, why) {
			t.Errorf("%s: head %q does not say %q", decl, h, why)
		}
	}
}

// TestCopyCauseWords: every other copy says why in its head; CRLF
// throughout is live.
func TestCopyCauseWords(t *testing.T) {
	r := newCopyCauseRig(t,
		map[string]string{
			"crlf.txt":  "one\r\ntwo\r\nthree\r\n",
			"mix.txt":   "one\ntwo\nthree\n",
			"final.txt": "one\ntwo\nthree\n",
			"cr.txt":    "one\ntwo\nthree\n",
			"bin.dat":   "a\x00b",
			"gone.txt":  "x\n",
			"ins.txt":   "one\r\ntwo\r\n",
			"disk.txt":  "one\ntwo\nthree\n",
			"hid.txt":   "a\nb\n",
		},
		map[string]string{
			"crlf.txt":  "one\r\nTWO\r\nthree\r\n",
			"mix.txt":   "one\ntwo\r\nthree\n",
			"final.txt": "one\ntwo\nthree",
			"cr.txt":    "one\ntw\ro\nthree\n",
			"bin.dat":   "a\x00c",
			"gone.txt":  "\x00gone",
			"ins.txt":   "one\r\nnew\ntwo\r\n",
			"disk.txt":  "one\nTWO\nthree\n",
			"hid.txt":   "a\nb\u200b",
		},
		map[string]string{"disk.txt": "one\nthree\n"})
	if h := r.head(t, r.item(t, "gone.txt", "")); !strings.Contains(h, "file deleted") {
		t.Errorf("a deleted file's head %q does not say so", h)
	}
	// a binary file is its row of facts (R81a), no copy: no copy's cause
	if h := r.head(t, r.item(t, "bin.dat", "")); strings.Contains(h, "read-only copy") || !strings.Contains(h, "binary") {
		t.Errorf("a binary file's head %q", h)
	}
	if it := r.item(t, "crlf.txt", ""); !r.live(it) {
		t.Errorf("a CRLF file's change is a copy: %s", r.head(t, it))
	}
	for path, why := range map[string]string{
		"mix.txt":   "line endings changed",
		"final.txt": "final newline changed",
		"cr.txt":    "lone CR",
		"ins.txt":   "mixed line endings",
		"hid.txt":   "final newline changed",
		"disk.txt":  "changed on disk · ctrl-alt-L reloads",
	} {
		it := r.item(t, path, "")
		if r.live(it) {
			t.Errorf("%s is live", path)
		}
		if h := r.head(t, it); !strings.Contains(h, "read-only copy: "+why) {
			t.Errorf("%s: head %q does not say %q", path, h, why)
		}
	}
	// the build reads Warm's causes in place of EndsKept: a line hunk's
	// cause is an ending's exactly when its endings are not kept
	for _, it := range r.doc.Items {
		for ref, c := range causesOf(it, it.Lines()) {
			if pt, err := partOf(it, ref); err == nil && pt.Lines && endsCause(c) == pt.EndsKept() {
				t.Errorf("%s part %v: cause %q, EndsKept %v", it.NewPath, ref, c, pt.EndsKept())
			}
		}
	}
}
