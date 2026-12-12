package ui

// Showing a references list resolves each hit's file once per show, not
// once per hit (t3/refs-show-resolve-memo): resolve reads and counts the
// whole file, so 4,000 hits in 569 files cost ~300 ms against ~21 ms.

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZRefsShowResolvesEachFileOnce(t *testing.T) {
	const per = 40
	body := "package a\n\nfunc B() {\n" + strings.Repeat("\tHelper()\n", per) + "}\n"
	r := newRefsRig(t, map[string]string{"a.go": defSrc, "b.go": body, "c.go": body})
	var mu sync.Mutex
	opens := map[string]int{}
	root := r.w.cfg.Root
	stop := diskguard.Observe(func(op, path string) {
		if op == "open" && strings.HasPrefix(path, root) {
			mu.Lock()
			opens[filepath.Base(path)]++
			mu.Unlock()
		}
	})
	defer stop()
	a := r.run(CmdReferences, "Helper")
	var hits []wire.LookupHit
	for _, f := range []string{"b.go", "c.go"} {
		for i := 0; i < per; i++ {
			hits = append(hits, hit(f, 4+i, 2))
		}
	}
	hits = append(hits, hit("gone.go", 3, 1), hit("gone.go", 5, 1)) // not on disk: refused alike, each counted
	a.answer <- goplsHits(hits...)
	r.settle()
	stop()
	mu.Lock()
	b, c := opens["b.go"], opens["c.go"]
	mu.Unlock()
	if b > 8 || c > 8 { // 5 with the memo (resolve, two names, the excerpt's read), 122 without
		t.Errorf("opened b.go %d times and c.go %d times for %d hits each: resolved per hit, not per file", b, c, per)
	}
	// the rows the code shows without the memo (captured before it, 5c56eaef1)
	var want strings.Builder
	fmt.Fprintf(&want, "%d references to Helper, 2 not shown: missing\n", 2*per)
	for _, f := range []string{"b.go", "c.go"} {
		for l := 4; l < 4+per; l++ {
			fmt.Fprintf(&want, "head %s|lines %d-%d|fold||↑|↓|−|zoom\nitem 0 %s:%d true\n", f, l, l, f, l)
		}
	}
	fmt.Fprintf(&want, "states [%s]\n", strings.TrimSpace(strings.Repeat("live ", 2*per)))
	if got := r.w.Message() + "\n" + listRows(r); got != want.String() {
		t.Errorf("rows differ:\n%s\nwant:\n%s", got, want.String())
	}
}

// listRows is every row of the list, not only the painted ones: a head's
// cells, a code item's target, then each code entry's state.
func listRows(r *refsRig) string {
	m := r.w.Multibuffer()
	if m == nil {
		return "no list"
	}
	var b strings.Builder
	snap := m.Snapshot()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		switch {
		case it.Head != nil:
			var cs []string
			for _, c := range it.Head.Cells {
				cs = append(cs, c.Text)
			}
			fmt.Fprintf(&b, "head %s\n", strings.Join(cs, "|"))
		default:
			p, line, ok := m.TargetOf(it.ID)
			fmt.Fprintf(&b, "item %d %s:%d %v\n", it.Kind, p, line, ok)
		}
	}
	fmt.Fprintf(&b, "states %v\n", m.States())
	return b.String()
}
