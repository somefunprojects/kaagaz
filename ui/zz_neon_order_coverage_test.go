package ui

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/wire"
)

func newCustomOrderRig(t *testing.T, base map[string]string, open string, mutate func(root string)) *orderRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, base); err != nil {
		t.Fatal(err)
	}
	r := &orderRig{root: root}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: open, Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	r.foldRig = foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}
	r.ctl = NewControl(l.W, wire.NewHub(nil))
	t.Cleanup(func() { r.l.Close() })
	r.s.settle()
	if mutate != nil {
		mutate(root)
	}
	r.w.Run(r.s.h, CmdReviewPane)
	before := r.w.rv.order
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("a review loaded", func() bool {
		return !r.w.Busy() && r.w.rv.order != nil && r.w.rv.order != before &&
			(r.w.rv.agent == nil || r.w.rv.agentWalk != nil && r.w.rv.agentWalk.co == r.w.rv.order)
	})
	r.w.setFocus(r.s.h, paneRight)
	full := r.s.size
	r.s.size.Y = 9000
	r.frames()
	r.s.size = full
	r.frames()
	return r
}

// A files'-side stop ending just before a pure-deletion hunk (a separate Go
// item, deleted func B) must not mark func B covered via edgeCovered: func B
// is never in the stop's items, never walked, yet "every changed line is
// covered" is reported.
func TestZZNeonOrderEdgeCoveredSwallowsPureDeletion(t *testing.T) {
	base := map[string]string{
		"flow.go": "package p\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n\nfunc C() int {\n\treturn 3\n}\n",
		"keep.go": "package p\n\nvar Keep = 1\n",
	}
	r := newCustomOrderRig(t, base, "keep.go", func(root string) {
		// Modify line 4 inside func A, and completely delete func B (base lines 7-9).
		// Line 5 ("}") and line 6 ("") are unchanged; deleted func B sits above new line 7 ("func C").
		now := "package p\n\nfunc A() int {\n\treturn 99\n}\n\nfunc C() int {\n\treturn 3\n}\n"
		if err := os.WriteFile(filepath.Join(root, "flow.go"), []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	// Stop covers only func A (lines 3-6); deleted func B (base:flow.go:7-8) is not ordered.
	got, err := r.order("flow.go:3-6\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "not covered") || !strings.Contains(got, "base:flow.go:") {
		t.Fatalf("stop flow.go:3-6 swallowed deleted func B (separate item):\n%s", got)
	}
}

// A files'-side stop ending at line h.nf-1 (never overlapping hunk h) must not
// mark hunk h's removed lines covered.
func TestZZNeonOrderEdgeCoveredAdjacentReplace(t *testing.T) {
	base := map[string]string{
		"adj.txt":  "1\n2\n3\n4\n5\n6\n7\n8\n",
		"keep.txt": "ok\n",
	}
	r := newCustomOrderRig(t, base, "keep.txt", func(root string) {
		// Hunk 1: line 3 changed. Line 4 unchanged. Hunk 2: lines 5-6 replaced by 5a, 6a.
		now := "1\n2\n3a\n4\n5a\n6a\n7\n8\n"
		if err := os.WriteFile(filepath.Join(root, "adj.txt"), []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	// Stop 1 ends at unchanged line 4 (just before hunk 2); stop 2 covers only line 6 (tail of hunk 2).
	// Neither stop covers line 5, where hunk 2's removed rows (base:adj.txt:5-6) are drawn.
	got, err := r.order("adj.txt:3-4\nadj.txt:6\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "base:adj.txt:5-6") {
		t.Fatalf("stop adj.txt:3-4 falsely covered removed lines of untouched hunk 2 (base:adj.txt:5-6):\n%s", got)
	}
}

// Property test: for any set of hunks and any valid stops over them, every
// changed item must be reachable in the derived walk (either via a stop's
// items or via a "not ordered" place).
func TestZZNeonOrderCoverageProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for trial := range 200 {
		nLines := 40
		var hunks []orderHunk
		posNew, posBase := 1, 1
		itemIdx := 0
		var items []*reviewdoc.Item
		for posNew <= nLines-4 && posBase <= nLines-4 {
			gap := 1 + rng.Intn(4)
			posNew += gap
			posBase += gap
			var nf, nt, bf, bt int
			switch rng.Intn(3) {
			case 0: // add
				n := 1 + rng.Intn(3)
				nf, nt = posNew, posNew+n-1
				bf, bt = posBase, posBase-1
				posNew += n
			case 1: // pure delete
				b := 1 + rng.Intn(3)
				nf, nt = posNew, posNew-1
				bf, bt = posBase, posBase+b-1
				posBase += b
			case 2: // replace
				n := 1 + rng.Intn(3)
				b := 1 + rng.Intn(3)
				nf, nt = posNew, posNew+n-1
				bf, bt = posBase, posBase+b-1
				posNew += n
				posBase += b
			}
			var cid reviewdoc.ContentID
			cid[0] = byte(itemIdx + 1)
			items = append(items, &reviewdoc.Item{Content: cid, NewPath: "f.go", OldPath: "f.go"})
			hunks = append(hunks, orderHunk{
				item: itemIdx, newName: "f.go", baseName: "f.go",
				nf: nf, nt: nt, bf: bf, bt: bt, at: nf,
			})
			itemIdx++
		}
		if len(hunks) == 0 {
			continue
		}
		doc := &reviewdoc.Doc{Items: items}
		co := &callOrder{doc: doc}
		x := &orderIndex{
			co: co, hunks: hunks,
			byItem: make([][]int, len(items)),
			newOf:  map[string][]int{},
			baseOf: map[string][]int{},
			whole:  make([]string, len(items)),
		}
		for k, h := range hunks {
			co.seq = append(co.seq, items[h.item].Content)
			co.key = append(co.key, fmt.Sprintf("k%d", k))
			x.byItem[h.item] = append(x.byItem[h.item], k)
			if h.nt >= h.nf {
				x.newOf["f.go"] = append(x.newOf["f.go"], k)
			}
			if h.bt >= h.bf {
				x.baseOf["f.go"] = append(x.baseOf["f.go"], k)
			}
		}
		var stops []orderStop
		for range 1 + rng.Intn(3) {
			f := 1 + rng.Intn(nLines)
			to := f + rng.Intn(6)
			s := orderStop{base: rng.Intn(4) == 0, name: "f.go", from: f, to: to}
			if len(x.hits(s)) > 0 {
				stops = append(stops, s)
			}
		}
		wk := deriveWalk(&agentOrder{stops: stops}, x)
		visited := map[reviewdoc.ContentID]bool{}
		for _, p := range wk.places {
			for _, cid := range p.items {
				visited[cid] = true
			}
		}
		for k, h := range hunks {
			if !visited[items[h.item].Content] {
				t.Fatalf("trial %d: hunk %d (new %d..%d, base %d..%d, at %d) is unreachable in walk (stops=%+v)",
					trial, k, h.nf, h.nt, h.bf, h.bt, h.at, stops)
			}
		}
	}
}
