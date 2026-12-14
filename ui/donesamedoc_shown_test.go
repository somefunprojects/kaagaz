package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// A shown live item ticked mid-build, its patch
// refused; its tab edited ELSEWHERE in the file must not count lapsed, at
// its own lines must.
func TestDoneSameDocShownItemEditElsewhereVsOwnLines(t *testing.T) {
	filler := func(tag string) string {
		var b strings.Builder
		for i := range 40 {
			fmt.Fprintf(&b, "// %s filler %d\n", tag, i)
		}
		return b.String()
	}
	body := func(v string) string {
		return "package a\n\nfunc a0() int {\n\treturn " + v + "\n}\n\n" + filler("p") + "\nfunc a1() int {\n\treturn " + v + "\n}\n\n" + filler("q") + "\nfunc a2() int {\n\treturn " + v + "\n}\n"
	}
	for _, tc := range []struct {
		name, old, new string
		want           int
	}{
		{"elsewhere", "// p filler 20\n", "// p filler 20 EDITED\n", 0},
		{"own_lines", "func a2() int {\n\treturn 2", "func a2() int {\n\treturn 999", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "ws")
			if _, err := NewScratchWorkspace(root, map[string]string{"open.txt": "open\n", "a/a.go": body("1"), "gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n"}); err != nil {
				t.Fatal(err)
			}
			fcWrite(t, root, "a/a.go", body("2"))
			fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n")
			l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a/a.go",
				Font: testFont(), ManualAgent: true, Strict: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { l.Close() })
			w := l.W
			s := newSurface(t, w)
			s.until("loaded", func() bool {
				return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["a/a.go"] != nil
			})
			hstPress(t, w, s, false)
			a := hstItems(w, "a/a.go")
			if len(a) != 3 {
				t.Fatalf("premise: %d items in a/a.go", len(a))
			}
			w.markItem(a[0])
			w.markItem(a[1])
			hstSettle(w, s)
			prev := codeStep
			codeStep = 50
			defer func() { codeStep = prev }()
			w.hideSection(reviewdoc.SectionGenerated, false)
			if !w.codeBuilding() {
				t.Fatal("premise: show build finished in one slice")
			}
			w.hideSection(reviewdoc.SectionGenerated, true)
			w.markItem(a[2])
			dsd1MidBuild(t, w)
			if !w.rv.shown.Progress().Done() {
				t.Fatalf("premise: not all reviewed (open %v)", hstOpen(w))
			}
			nhCountLooks(t)
			computes := 0
			was := changedFoldedDecided
			changedFoldedDecided = func() { computes++ }
			defer func() { changedFoldedDecided = was }()
			tb := w.tabs["a/a.go"]
			hashedAt := tb.sum.rev
			dsd1EditTab(t, w, "a/a.go", tc.old, tc.new)
			dsd1MidBuild(t, w)
			looks0 := changedFoldedLooks
			p := w.progressNow()
			hashed := tb.sum.ok && tb.sum.rev != hashedAt
			t.Logf("%s: painted Drifted(a2)=%v; LapsedItems=%d Reviewed=%d/%d Done=%v; one call: %d computations, %d lookups, hashed=%v",
				tc.name, w.ReviewComposite().Drifted(a[2].Content), p.LapsedItems, p.Reviewed, p.Total, p.Done(), computes, changedFoldedLooks-looks0, hashed)
			if p.LapsedItems != tc.want {
				t.Errorf("%s: LapsedItems = %d, want %d", tc.name, p.LapsedItems, tc.want)
			}
		})
	}
}
