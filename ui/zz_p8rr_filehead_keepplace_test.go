package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL (UI keep-place when scrolled to a file head on purpose):
// Scrolling to b/b.go's HeadFile via ScrollToItem puts it at y=0, yet
// ReaderRow/holdRow skips HeadFile and HeadItem to hold b/b.go's body row.
// Shrinking the theme font drops b/b.go's HeadFile down from y=0 (pulling
// a/a.go back into view), and reloading after an edit inserts a new hunk at
// the top of b/b.go pushes b/b.go's HeadFile off-screen above y=0.
func TestZZP8RRUIScrollToFileHeadKeepPlace(t *testing.T) {
	findFileHead := func(w *Workspace, title string) view.ItemID {
		snap := w.ReviewComposite()
		for i := range snap.Len() {
			it := snap.Item(i)
			if it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadFile {
				if ci := snap.ItemOf(it.ID); ci != nil && ci.Header.Title == title {
					return it.ID
				}
			}
		}
		return 0
	}

	t.Run("SetTheme-shrink", func(t *testing.T) {
		base := map[string]string{
			"a/a.go": tintFile(1, false),
			"b/b.go": "package b\n\nfunc B() int { return 1 }\n",
		}
		now := map[string]string{
			"a/a.go": tintFile(1, true),
			"b/b.go": "package b\n\nfunc B() int { return 2 }\n",
		}
		r := newTintRigFiles(t, base, now, 2)
		bf := findFileHead(r.w, "b/b.go")
		if bf == 0 {
			t.Fatal("premise: missing b/b.go file head")
		}
		r.w.ReviewList().ScrollToItem(bf)
		r.frame()
		r.frame()
		before, ok := r.w.ReviewList().ItemRect(bf)
		if !ok || before.Min.Y != 0 {
			t.Fatalf("premise: bf rect = %v (%v), want Min.Y=0", before, ok)
		}
		th := view.DefaultTheme(true)
		th.Code = port.FontSpec{Family: testFont().Family, Size: 8}
		th.Interface = port.FontSpec{Family: testFont().Family, Size: 8}
		r.w.ReviewList().SetTheme(th)
		r.frame()
		after, ok := r.w.ReviewList().ItemRect(bf)
		if !ok || after.Min.Y != 0 {
			t.Errorf("UI SetTheme shrink moved top-aligned b/b.go file head from y=0 to %v (ok=%v)", after, ok)
		}
	})

	t.Run("reload-inserts-above-item", func(t *testing.T) {
		oldB := "package b\n\nfunc B1() int { return 1 }\n\n" + strings.Repeat("// pad\n", 30) + "func B2() int { return 2 }\n"
		newB1 := "package b\n\nfunc B1() int { return 1 }\n\n" + strings.Repeat("// pad\n", 30) + "func B2() int { return 20 }\n"
		newB2 := "package b\n\nfunc B1() int { return 10 }\n\n" + strings.Repeat("// pad\n", 30) + "func B2() int { return 20 }\n"
		base := map[string]string{
			"a/a.go": tintFile(1, false),
			"b/b.go": oldB,
		}
		now := map[string]string{
			"a/a.go": tintFile(1, true),
			"b/b.go": newB1,
		}
		r := newTintRigFiles(t, base, now, 2)
		bf := findFileHead(r.w, "b/b.go")
		if bf == 0 {
			t.Fatal("premise: missing b/b.go file head")
		}
		r.w.ReviewList().ScrollToItem(bf)
		r.frame()
		r.frame()
		before, ok := r.w.ReviewList().ItemRect(bf)
		if !ok || before.Min.Y != 0 {
			t.Fatalf("premise: bf rect = %v (%v), want Min.Y=0", before, ok)
		}
		loads := r.w.rv.loads
		if err := os.WriteFile(filepath.Join(r.root, "b", "b.go"), []byte(newB2), 0o644); err != nil {
			t.Fatal(err)
		}
		r.w.CheckDisk("b/b.go")
		deadline := time.Now().Add(10 * time.Second)
		for !(r.w.rv.loads > loads && !r.w.Busy() && !r.w.codeBuilding()) {
			r.frame()
			if time.Now().After(deadline) {
				t.Fatal("reload timed out")
			}
			time.Sleep(time.Millisecond)
		}
		r.frame()
		bf2 := findFileHead(r.w, "b/b.go")
		after, ok := r.w.ReviewList().ItemRect(bf2)
		if !ok || after.Min.Y != 0 {
			t.Errorf("reload adding B1 above B2 pushed top-aligned b/b.go file head from y=0 to %v (ok=%v)", after, ok)
		}
	})
}
