package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL: Promise: "A hidden section is one row saying what is hidden and
// nothing more. Hidden files are not rows at all." When a ghost was left
// beside an item of a section that is later hidden, builder.hiddenItem still
// emits the ghost's rows inside the hidden section.
func TestZZNeonHideHiddenSectionStillEmitsGhostRows(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{}
	write := func(rel, s string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		files[rel] = s
	}
	load := func(baseID string) *ledger.Ledger {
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

	write("a/a.go", "package a\n\nfunc One() int { return 1 }\n")
	write("a/a_test.go", "package a\n\nfunc TestA() int { return 1 }\n")
	write("a/b_test.go", "package a\n\nfunc TestB() int { return 1 }\n")
	base := gitCommitBase(t, root)
	write("a/a.go", "package a\n\nfunc One() int { return 2 }\n")
	write("a/a_test.go", "package a\n\nfunc TestA() int { return 2 }\n")
	write("a/b_test.go", "package a\n\nfunc TestB() int { return 2 }\n")

	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), load(base), reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	bufs := &lazyMemBuffers{t: t, texts: files, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range bufs.docs {
			vd.Close()
		}
	})
	src := New(bufs)
	defer src.Close()

	// Show Tests and place Reader on b_test.go.
	src.Update(sess.Doc(), hideOpts(0))
	snap := src.Current()
	var readerID view.ItemID
	for _, it := range sess.Doc().Items {
		if it.NewPath == "a/b_test.go" {
			readerID, _ = snap.Head(it.Content)
		}
	}
	if readerID == 0 {
		t.Fatal("premise: missing head for a/b_test.go")
	}

	// Revert a/b_test.go so a reload leaves a ghost anchored beside a/a_test.go.
	write("a/b_test.go", "package a\n\nfunc TestB() int { return 1 }\n")
	if err := sess.ReloadWith(load(base), nil); err != nil {
		t.Fatal(err)
	}
	o := hideOpts(0)
	o.Reader = readerID
	src.Update(sess.Doc(), o)
	if !strings.Contains(dumpShown(src.Current()), "removed from review since last viewed") {
		t.Fatalf("premise: expected ghost for a/b_test.go, got:\n%s", dumpShown(src.Current()))
	}

	// Now hide the Tests section. It must be one row ("Tests ... hidden") and nothing more.
	oHide := hideOpts(Hidden(0).With(reviewdoc.SectionTests, true))
	src.Update(sess.Doc(), oHide)
	got := src.Current()
	dumped := dumpShown(got)
	if strings.Contains(dumped, "removed from review since last viewed") || strings.Contains(dumped, "TestB") {
		t.Fatalf("hidden Tests section still emitted ghost rows:\n%s", dumped)
	}
}

// SMALL: builder.row and spansOf only hide *reviewdoc.ItemRow, not
// *reviewdoc.Placeholder. If a hidden section has a collapsed Placeholder row
// (reviewdoc.Options.Collapse), the Placeholder leaks underneath the hidden
// section's row, and any subsequent ItemRow in that section causes hiddenItem
// to set b.refused = true because b.seg is no longer the section head.
func TestZZNeonHideCollapsedPlaceholderLeaksInHiddenSection(t *testing.T) {
	f := newHideFixture(t, 3)
	// Rebuild with Collapse collapsing the first generated item into a Placeholder.
	doc0 := f.sess.Doc()
	var firstGen reviewdoc.ContentID
	for _, it := range doc0.Items {
		if it.Section() == reviewdoc.SectionGenerated {
			firstGen = it.Content
			break
		}
	}
	if err := f.sess.SetOptions(reviewdoc.Options{
		Collapse: func(it *reviewdoc.Item) bool { return it.Content == firstGen },
	}); err != nil {
		t.Fatal(err)
	}
	doc := f.sess.Doc()

	gen := Hidden(0).With(reviewdoc.SectionGenerated, true)
	src := New(f.bufs)
	defer src.Close()
	src.Update(doc, hideOpts(gen))
	snap := src.Current()
	dumped := dumpShown(snap)
	if strings.Contains(dumped, "collapsed") {
		t.Fatalf("hidden Generated section leaked a collapsed Placeholder row:\n%s", dumped)
	}
	if src.Refusal() != "" {
		t.Fatalf("building with hidden Generated section and Placeholder refused: %q", src.Refusal())
	}
}
