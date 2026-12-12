package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// When a file has a ghost in the composite (reader was viewing an item of a.go
// when a reload changed/moved it) AND the real file a.go is folded, reviewParts
// sees the ghost's TextWindow (ms.ItemOf == nil -> title = it.Text.Path =
// "a/a.go"), sets searched["a/a.go"] = true, and then skips adding a/a.go's
// folded real items to missed — causing a silent miss for text in the folded
// real file that is not in the ghost's old excerpt.
func TestZZXfamFind3GhostSuppressesFoldedFileSilentMiss(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	var baseA strings.Builder
	baseA.WriteString("package a\n\nfunc First() int {\n\treturn 1\n}\n\n")
	for i := range 25 {
		baseA.WriteString("func pad" + string(rune('A'+i)) + "() int { return 0 }\n")
	}
	baseA.WriteString("\nfunc Second() int {\n\treturn 2\n}\n")
	files["a/a.go"] = baseA.String()
	files["b/b.go"] = rfB0

	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
		l.Close()
	})
	s := newSurface(t, l.W)
	s.settle()

	// First load: modify First() in a/a.go and b/b.go.
	v1 := strings.Replace(baseA.String(), "return 1", "return 11", 1)
	fcWrite(t, root, "a/a.go", v1)
	fcWrite(t, root, "b/b.go", rfB1)
	l.W.Run(s.h, CmdReviewReload)
	s.until("initial review built", func() bool {
		return !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil &&
			len(ffItemsOf(l.W, "a/a.go")) == 1 && len(ffItemsOf(l.W, "b/b.go")) == 1
	})
	l.W.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}

	// Put ReaderRow on a/a.go's First() excerpt.
	snap := l.W.ReviewComposite()
	var aTextID view.ItemID
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Path == "a/a.go" {
			aTextID = it.ID
			break
		}
	}
	if aTextID == 0 {
		t.Fatal("premise: missing a/a.go TextWindow")
	}
	l.W.ReviewList().ScrollToItem(aTextID)
	s.frame()
	s.frame()

	// Now revert First() and modify Second() instead (with a unique needle), then
	// reload: First() becomes a ghost at the reader's position, while a/a.go's
	// new real item is Second().
	v2 := strings.Replace(baseA.String(), "return 2", "return 22 // folded_second_only_needle", 1)
	if err := os.WriteFile(filepath.Join(root, "a/a.go"), []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	loads := l.W.rv.loads
	l.W.CheckDisk("a/a.go")
	s.until("reload with ghost", func() bool {
		s.frame()
		return l.W.rv.loads > loads && !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding()
	})
	s.frame()

	// Fold the real file a/a.go.
	fid := fileHeadID(t, l.W, "a/a.go")
	l.W.codeAction(s.h, fid, reviewcomp.ActFoldFile)
	s.until("a/a.go folded", func() bool {
		return !l.W.codeBuilding() && l.W.fileFoldedNow("a/a.go") && l.W.ReviewComposite().FoldsFiles(l.W.rv.code.foldFiles)
	})
	s.frame()

	// Verify premise: a ghost TextWindow with Path=="a/a.go" and ItemOf==nil exists.
	snap = l.W.ReviewComposite()
	hasGhost := false
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Path == "a/a.go" && snap.ItemOf(it.ID) == nil {
			hasGhost = true
		}
	}
	if !hasGhost {
		t.Fatal("premise: expected ghost TextWindow for a/a.go with ItemOf==nil")
	}

	rfFind(l.W, s, "folded_second_only_needle")
	got := l.W.FindCount()
	if !strings.Contains(got, "not searched") {
		t.Fatalf("ghost for a/a.go suppressed folded real file a/a.go: FindCount() = %q (silent miss)", got)
	}
}
