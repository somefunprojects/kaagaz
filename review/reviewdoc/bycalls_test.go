package reviewdoc

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// byCallsTrees is a review whose call order splits a file: main calls
// Handle and Late (both in srv/handler.go), Handle calls helper (in
// srv/helper.go), so CallOrder is main, Handle, helper, Late; a test file
// and a README besides.
func byCallsTrees() (tree, tree) {
	base := tree{
		"a/aaa.go":            goFile("a", "func Zed() int { return 1 }"),
		"cmd/main.go":         goFile("main", `import "x/srv"`, "func main() { srv.Handle(); srv.Late() }"),
		"srv/handler.go":      goFile("srv", "func Handle() { helper(0) }", "func Late() int { return 1 }"),
		"srv/helper.go":       goFile("srv", "func helper(n int) int { return n }"),
		"srv/handler_test.go": goFile("srv", `import "testing"`, "func TestHandle(t *testing.T) { Handle() }"),
		"README.md":           []byte("old\n"),
	}
	target := base.clone()
	target["a/aaa.go"] = goFile("a", "func Zed() int { return 2 }")
	target["cmd/main.go"] = goFile("main", `import "x/srv"`, "func main() { srv.Handle(); srv.Late(); println() }")
	target["srv/handler.go"] = goFile("srv", "func Handle() { helper(1) }", "func Late() int { return 2 }")
	target["srv/helper.go"] = goFile("srv", "func helper(n int) int { return n + 1 }")
	target["srv/handler_test.go"] = goFile("srv", `import "testing"`, "func TestHandle(t *testing.T) { Handle(); Handle() }")
	target["README.md"] = []byte("new\n")
	return base, target
}

func openLayout(t testing.TB, store Store, base, target tree, byCalls bool) *Session {
	t.Helper()
	o := Options{}
	if byCalls {
		o.Lens, o.LensReadsNoMarks = ByCalls, true
	}
	s, err := Open(store, build(t, gounits.Split(synth(t, "base1", base, target))), o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// declsOf names d's items in row order: Decls joined, or the path.
func declsOf(d *Doc) []string {
	var out []string
	for _, r := range d.Rows {
		if r, ok := r.(*ItemRow); ok {
			s := strings.Join(r.Item.Decls, "+")
			if s == "" || s == "package" || s == "import" || s == "package+import" {
				s = itemPath(r.Item.OldPath, r.Item.NewPath) + ":" + s
			}
			out = append(out, s)
		}
	}
	return out
}

// filesContiguous fails unless each file's items are together in d's rows
// and its sections are in order.
func filesContiguous(t *testing.T, d *Doc) {
	t.Helper()
	done := map[string]bool{}
	last, lastSec := "", Section(0)
	for _, it := range d.Items {
		if it.Section() < lastSec {
			t.Fatalf("section %v after %v", it.Section(), lastSec)
		}
		lastSec = it.Section()
		if f := it.Header.Title; f != last {
			if done[f] {
				t.Fatalf("file %s comes back after %s: %q", f, last, declsOf(d))
			}
			done[last], last = true, f
		}
	}
}

// The layout: each section in call order, a file's items together, files
// by their first item's place; the README (nothing to place) after.
func TestByCallsFilesTogetherInCallOrder(t *testing.T) {
	base, target := byCallsTrees()
	d := openLayout(t, NewMemStore(), base, target, true).Doc()
	var code []string
	for _, s := range declsOf(d) {
		if !strings.Contains(s, ":") && s != "func TestHandle" {
			code = append(code, s)
		}
	}
	want := []string{"func main", "func Handle", "func Late", "func helper", "func Zed"}
	if !slices.Equal(code, want) {
		t.Fatalf("code items %q, want %q (all rows %q)", code, want, declsOf(d))
	}
	filesContiguous(t, d)
	if err := d.Covered(); err != nil {
		t.Fatal(err)
	}
	// the README is after the Go files of its section, the test file in tests
	rows := declsOf(d)
	if i, j := slices.Index(rows, "func Zed"), slices.IndexFunc(rows, func(s string) bool { return strings.HasPrefix(s, "README.md") }); j < i {
		t.Fatalf("README before the placed Go items: %q", rows)
	}
	for _, it := range d.Items {
		if strings.HasSuffix(it.NewPath, "_test.go") && it.Section() != SectionTests {
			t.Fatalf("test file in %v", it.Section())
		}
	}
}

// Ranked is the rank order whatever the layout; the default order is
// unchanged; both layouts hold the same items, rows of each kind and
// section counts.
func TestByCallsSameDocumentOtherOrder(t *testing.T) {
	base, target := byCallsTrees()
	rk := openLayout(t, NewMemStore(), base, target, false).Doc()
	bc := openLayout(t, NewMemStore(), base, target, true).Doc()
	ids := func(items []*Item) []ContentID {
		var out []ContentID
		for _, it := range items {
			out = append(out, it.Content)
		}
		return out
	}
	if !slices.Equal(ids(bc.Ranked()), ids(rk.Items)) || !slices.Equal(ids(rk.Ranked()), ids(rk.Items)) {
		t.Fatal("Ranked is not the default order")
	}
	if slices.Equal(ids(bc.Items), ids(rk.Items)) {
		t.Fatal("the call layout is the rank order: the fixture shows nothing")
	}
	sorted := func(c []ContentID) []ContentID {
		return slices.SortedFunc(slices.Values(c), func(a, b ContentID) int { return strings.Compare(string(a[:]), string(b[:])) })
	}
	if !slices.Equal(sorted(ids(bc.Items)), sorted(ids(rk.Items))) {
		t.Fatal("the layouts hold different items")
	}
	if fmt.Sprint(headers(rk)) != fmt.Sprint(headers(bc)) || rk.Progress() != bc.Progress() {
		t.Fatalf("counts differ: %v %+v / %v %+v", headers(rk), rk.Progress(), headers(bc), bc.Progress())
	}
}

func headers(d *Doc) []SectionHeader {
	var out []SectionHeader
	for _, r := range d.Rows {
		if h, ok := r.(*SectionHeader); ok {
			out = append(out, *h)
		}
	}
	return out
}

// A tick under the call layout settles item by item (the frame is kept:
// no rebuild), and a mark made in one layout is the same item's in the
// other, with the same counts.
func TestByCallsTickIsLocalAndShared(t *testing.T) {
	base, target := byCallsTrees()
	store := NewMemStore()
	s := openLayout(t, store, base, target, true)
	d0 := s.Doc()
	if !d0.fr.local {
		t.Fatal("a lens that reads no marks turned the one-item path off")
	}
	var late *Item
	for _, it := range d0.Items {
		if strings.Join(it.Decls, "+") == "func Late" {
			late = it
		}
	}
	if err := s.Mark(late.Content); err != nil {
		t.Fatal(err)
	}
	d1 := s.Doc()
	if d1.fr != d0.fr {
		t.Fatal("a tick rebuilt the call layout")
	}
	if !slices.EqualFunc(d1.Items, d0.Items, func(a, b *Item) bool { return a.Content == b.Content }) {
		t.Fatal("a tick moved items")
	}
	// the other layout, from the same store, has it ticked
	rk := openLayout(t, store, base, target, false).Doc()
	if it, _ := rk.Item(late.Content); it == nil || it.State != Reviewed {
		t.Fatal("the mark is not on the same item in the default order")
	}
	if fmt.Sprint(headers(rk)) != fmt.Sprint(headers(d1)) || rk.Progress() != d1.Progress() {
		t.Fatalf("counts differ after a tick: %v / %v", headers(rk), headers(d1))
	}
	// a whole-file tick (MarkAll of the file's items) ticks exactly them
	if _, err := s.MarkAll(d1.FileContents(late.Header.Title)); err != nil {
		t.Fatal(err)
	}
	for _, it := range s.Doc().Items {
		if (it.Header.Title == late.Header.Title) != (it.State == Reviewed) && counted(it) {
			t.Fatalf("%s %v after the file tick of %s", it.Header.Title, it.State, late.Header.Title)
		}
	}
}

// Relayout lays the document out in its lens with no store read (it
// cannot fail), the marks and the one-item path kept, and the session
// keeps the lens for later Reloads.
func TestByCallsRelayoutHoldsOverReload(t *testing.T) {
	base, target := byCallsTrees()
	mem := NewMemStore()
	store := &readCount{Store: mem}
	s := openLayout(t, store, base, target, false)
	rank := declsOf(s.Doc())
	ticked := s.Doc().Items[len(s.Doc().Items)-1]
	if err := s.Mark(ticked.Content); err != nil {
		t.Fatal(err)
	}
	reads := store.n
	s.Relayout(ByCalls, true)
	d := s.Doc()
	if store.n != reads {
		t.Fatalf("Relayout read the store %d times", store.n-reads)
	}
	if got, want := declsOf(d), layoutOf(t, mem, base, target); !slices.Equal(got, want) || slices.Equal(got, rank) {
		t.Fatalf("relaid %q, fresh call layout %q (rank %q)", got, want, rank)
	}
	if it, _ := d.Item(ticked.Content); it == nil || it.State != Reviewed || !d.fr.local {
		t.Fatal("Relayout lost a tick or the one-item path")
	}
	target["srv/helper.go"] = goFile("srv", "func helper(n int) int { return n + 2 }")
	l := build(t, gounits.Split(synth(t, "base1", base, target)))
	if err := s.Reload(l); err != nil {
		t.Fatal(err)
	}
	if got, want := declsOf(s.Doc()), layoutOf(t, mem, base, target); !slices.Equal(got, want) {
		t.Fatalf("reloaded %q, fresh call layout %q", got, want)
	}
	s.Relayout(nil, false)
	if !slices.Equal(declsOf(s.Doc()), declsOf(openLayout(t, mem, base, target, false).Doc())) {
		t.Fatal("back to the default order is not the rank")
	}
}

// A tick made while Relayout lays the document out (here, from its lens)
// is in the document it leaves.
func TestByCallsRelayoutKeepsTicksMadeMeanwhile(t *testing.T) {
	base, target := byCallsTrees()
	s := openLayout(t, NewMemStore(), base, target, false)
	c := s.Doc().Items[0].Content
	var once sync.Once
	s.Relayout(func(ranked []*Item) []*Item {
		once.Do(func() {
			if err := s.Mark(c); err != nil {
				t.Error(err)
			}
		})
		return ByCalls(ranked)
	}, true)
	if it, _ := s.Doc().Item(c); it == nil || it.State != Reviewed {
		t.Fatal("a tick made during a relayout was lost")
	}
}

// readCount counts the reads of a store's marks.
type readCount struct {
	Store
	n int
}

func (r *readCount) Marks(scope string) ([]Mark, error) {
	r.n++
	return r.Store.Marks(scope)
}

func layoutOf(t *testing.T, store Store, base, target tree) []string {
	return declsOf(openLayout(t, store, base, target, true).Doc())
}

// Cycles, several callers, a name two methods share (CallOrder follows
// neither), a review with no Go files and one of a single file: the layout
// is the same build after build, every item once, files together.
func TestByCallsStableOnOddShapes(t *testing.T) {
	cyc := func(v int) tree {
		return tree{
			"p/p.go": goFile("p",
				fmt.Sprintf("func Entry() { a(%d); var x T; x.Close(); var y U; y.Close() }", v),
				fmt.Sprintf("func a(n int) { if n > 0 { b(%d) } }", v),
				fmt.Sprintf("func b(n int) { a(n + %d) }", v),
				fmt.Sprintf("func c() { d(%d) }", v),
				fmt.Sprintf("func d(int) { c(); a(%d) }", v)),
			"p/t.go": goFile("p", "type T struct{}", "type U struct{}",
				fmt.Sprintf("func (T) Close() int { return %d }", v),
				fmt.Sprintf("func (U) Close() int { return %d }", v)),
			"q/q.go": goFile("q", fmt.Sprintf("func Q() int { return %d }", v)),
		}
	}
	cases := map[string][2]tree{
		"cycles":  {cyc(1), cyc(2)},
		"no go":   {tree{"a.md": []byte("a\n"), "b/c.txt": []byte("x\ny\n"), "d.txt": []byte("1\n")}, tree{"a.md": []byte("b\n"), "b/c.txt": []byte("x\nz\n"), "e.txt": []byte("2\n")}},
		"one go":  {tree{"p/p.go": goFile("p", "func A() { B() }", "func B() {}")}, tree{"p/p.go": goFile("p", "func A() { B(); B() }", "func B() { println() }")}},
		"one txt": {tree{"x.txt": []byte("1\n2\n3\n4\n5\n6\n7\n8\n9\n")}, tree{"x.txt": []byte("0\n2\n3\n4\n5\n6\n7\n8\n0\n")}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d := openLayout(t, NewMemStore(), c[0], c[1], true).Doc()
			for range 3 {
				if again := openLayout(t, NewMemStore(), c[0], c[1], true).Doc(); !slices.Equal(declsOf(again), declsOf(d)) {
					t.Fatalf("not stable: %q then %q", declsOf(d), declsOf(again))
				}
			}
			filesContiguous(t, d)
			if len(d.Items) != len(openLayout(t, NewMemStore(), c[0], c[1], false).Doc().Items) {
				t.Fatal("items lost or added")
			}
			if err := d.Covered(); err != nil {
				t.Fatal(err)
			}
			if name == "no go" || name == "one txt" { // nothing to place: the rank, files together
				if got, want := declsOf(d), declsOf(openLayout(t, NewMemStore(), c[0], c[1], false).Doc()); !sameFileGroups(got, want) {
					t.Fatalf("no Go: %q, rank %q", got, want)
				}
			}
		})
	}
}

// sameFileGroups: got is want with each file's items moved up to its
// first (the rank's order, files together).
func sameFileGroups(got, want []string) bool {
	file := func(s string) string { return s[:strings.LastIndex(s, ":")+1] }
	var grouped []string
	done := map[string]bool{}
	for _, w := range want {
		if f := file(w); !done[f] {
			done[f] = true
			for _, x := range want {
				if file(x) == f {
					grouped = append(grouped, x)
				}
			}
		}
	}
	return slices.Equal(got, grouped)
}

// splitTrees is a review whose file a/a.txt is split across lanes by the
// rank (a password in one hunk), b/b.txt between its two items.
func splitTrees() (tree, tree) {
	lines := func(n int, s string) string { return strings.Repeat(s+"\n", n) }
	base := tree{
		"a/a.txt": []byte(lines(1, "one") + lines(30, "same") + lines(1, "two")),
		"b/b.txt": []byte(lines(5, "x")),
	}
	target := tree{
		"a/a.txt": []byte(lines(1, `password := "hunter2"`) + lines(30, "same") + lines(1, "three")),
		"b/b.txt": []byte(lines(5, "y")),
	}
	return base, target
}

// The call-order walk starts from Ranked: under the call layout Items is
// in another order, from which CallOrder would make another walk.
func TestByCallsRankedKeepsTheWalk(t *testing.T) {
	base, target := splitTrees()
	rk := openLayout(t, NewMemStore(), base, target, false).Doc()
	bc := openLayout(t, NewMemStore(), base, target, true).Doc()
	walk := func(items []*Item) string { return strings.Join(OrderKeys(CallOrder(items)), "|") }
	if walk(bc.Items) == walk(rk.Items) {
		t.Fatal("premise: the call layout's items make the same walk")
	}
	if walk(bc.Ranked()) != walk(rk.Items) {
		t.Fatal("the walk from Ranked is not the default order's")
	}
	filesContiguous(t, bc)
}
