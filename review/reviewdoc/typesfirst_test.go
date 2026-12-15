package reviewdoc

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// tfVer is files (path: its declarations, one string each) at version v:
// each declaration's first line ends in a comment naming v, so that every
// declaration changes between two versions and no name is added.
func tfVer(v int, files map[string][]string) tree {
	out := tree{}
	for f, decls := range files {
		pkg := f[:strings.Index(f, "/")]
		var body []string
		for _, d := range decls {
			if !strings.HasPrefix(d, "import") {
				first, rest, multi := strings.Cut(d, "\n")
				d = fmt.Sprintf("%s // %d", first, v)
				if multi {
					d += "\n" + rest
				}
			}
			body = append(body, d)
		}
		out[f] = goFile(pkg, body...)
	}
	return out
}

// tfRows is d's items in row order, each "path:decls" (decls joined by +).
func tfRows(d *Doc) []string {
	var out []string
	for _, r := range d.Rows {
		if r, ok := r.(*ItemRow); ok {
			out = append(out, itemPath(r.Item.OldPath, r.Item.NewPath)+":"+strings.Join(r.Item.Decls, "+"))
		}
	}
	return out
}

// tfOpen lays base→target out by calls, checks what holds for every
// review (tfHolds) and returns its rows.
func tfOpen(t *testing.T, base, target tree) []string {
	t.Helper()
	d := openLayout(t, NewMemStore(), base, target, true).Doc()
	tfHolds(t, d)
	for range 2 {
		if again := openLayout(t, NewMemStore(), base, target, true).Doc(); !slices.Equal(tfRows(again), tfRows(d)) {
			t.Fatalf("not stable: %q then %q", tfRows(d), tfRows(again))
		}
	}
	return tfRows(d)
}

// tfHolds: the layout holds byFiles' items, sections in order, and in
// each section the section's types first, then the other items in
// byFiles' order; a section with no types is byFiles' row for row.
func tfHolds(t *testing.T, d *Doc) {
	t.Helper()
	want := byFiles(d.Ranked())
	if len(want) != len(d.Items) {
		t.Fatalf("%d items, byFiles %d", len(d.Items), len(want))
	}
	for i, it := range d.Items {
		if !slices.Contains(want, it) {
			t.Fatalf("item %d not in byFiles", i)
		}
		if i > 0 && it.Section() < d.Items[i-1].Section() {
			t.Fatalf("section %v after %v", it.Section(), d.Items[i-1].Section())
		}
	}
	for _, s := range Sections {
		in := func(items []*Item) []*Item {
			return slices.DeleteFunc(slices.Clone(items), func(it *Item) bool { return it.Section() != s })
		}
		got, by := in(d.Items), in(want)
		isType := func(it *Item) bool { return isType(it) && it.OldPath != "" } // an added file's types stay in the file (front, 2026-12-14)
		n := slices.IndexFunc(got, func(it *Item) bool { return !isType(it) })
		if n < 0 {
			n = len(got)
		}
		if slices.ContainsFunc(got[n:], isType) {
			t.Fatalf("%v: a type after an item that is not one", s)
		}
		if !slices.Equal(got[n:], slices.DeleteFunc(slices.Clone(by), isType)) {
			t.Fatalf("%v: the items that are not types moved among themselves", s)
		}
		if n == 0 && !slices.Equal(got, by) {
			t.Fatalf("%v: no types, not byFiles' layout", s)
		}
	}
}

// tfBefore fails unless a and b are rows and a is before b.
func tfBefore(t *testing.T, rows []string, a, b string) {
	t.Helper()
	i, j := slices.Index(rows, a), slices.Index(rows, b)
	if i < 0 || j < 0 {
		t.Fatalf("%q or %q not a row: %q", a, b, rows)
	}
	if i > j {
		t.Fatalf("%q after %q: %q", a, b, rows)
	}
}

// tfByFiles is the rows of base→target laid out by byFiles alone.
func tfByFiles(t *testing.T, base, target tree) []string {
	t.Helper()
	o := Options{Lens: byFiles, LensReadsNoMarks: true}
	s, err := Open(NewMemStore(), build(t, gounits.Split(synth(t, "base1", base, target))), o)
	if err != nil {
		t.Fatal(err)
	}
	return tfRows(s.Doc())
}

// tfCase: in p/, a.go's Main calls Use (both changed: Main first in call
// order, so a.go's run comes before z.go's), z.go's declarations; use is
// Use's body.
func tfCase(use string, z ...string) (tree, tree) {
	files := map[string][]string{
		"p/a.go": {"func Main() { Use() }", "func Use() { " + use + " }"},
		"p/z.go": z,
	}
	return tfVer(1, files), tfVer(2, files)
}

// The owner's case: a type in another file of the package, which byFiles
// puts after its user (with its file), comes first in its section.
func TestTypesFirstBeforeFirstUser(t *testing.T) {
	base, target := tfCase("var x T; _ = x", "func Other() {}", "type T struct{ n int }")
	if by := tfByFiles(t, base, target); slices.Index(by, "p/z.go:type T") < slices.Index(by, "p/a.go:func Use") {
		t.Fatalf("premise: byFiles has T before Use: %q", by)
	}
	rows := tfOpen(t, base, target)
	want := []string{"p/z.go:type T", "p/a.go:func Main", "p/a.go:func Use", "p/z.go:func Other"}
	if !slices.Equal(rows, want) {
		t.Fatalf("%q, want %q", rows, want)
	}
}

// A type another changed type uses comes before that one: a field's type,
// an embedded type, an alias's type; otherwise source order.
func TestTypesFirstTypeBeforeTypeUser(t *testing.T) {
	for name, c := range map[string][2]string{
		"field":    {"type A struct{ b B }", "type B struct{ n int }"},
		"embedded": {"type A struct{ B }", "type B struct{ n int }"},
		"alias":    {"type A = B", "type B struct{ n int }"},
		"pointer":  {"type A struct{ b *B; n int }", "type B int"},
	} {
		t.Run(name, func(t *testing.T) {
			// A first in z.go, and B first: the order to fix is A's use of B
			for _, z := range [][]string{{c[0], c[1]}, {c[1], c[0]}} {
				base, target := tfCase("var x A; _ = x", append([]string{"type Z struct{ n int }"}, z...)...)
				rows := tfOpen(t, base, target)
				tfBefore(t, rows, "p/z.go:type B", "p/z.go:type A")
				tfBefore(t, rows, "p/z.go:type A", "p/a.go:func Use")
				tfBefore(t, rows, "p/z.go:type Z", "p/z.go:type B") // source order where no use says otherwise
			}
		})
	}
}

// A cycle of uses (A's field is a B, B's an A) ends, broken in source
// order, the same each time.
func TestTypesFirstCycleEnds(t *testing.T) {
	for _, z := range [][]string{
		{"type A struct{ b *B }", "type B struct{ a *A }", "type C struct{ c *C; a A }"},
		{"type B struct{ a *A }", "type A struct{ b *B }", "type C struct{ c *C; a A }"},
	} {
		base, target := tfCase("var x A; _ = x", z...)
		rows := tfOpen(t, base, target)
		tfBefore(t, rows, "p/z.go:"+z[0][:6], "p/z.go:"+z[1][:6]) // the cycle in source order
		tfBefore(t, rows, "p/z.go:type A", "p/z.go:type C")
		tfBefore(t, rows, "p/z.go:type C", "p/a.go:func Main")
	}
}

// A type that uses a cycle comes after the whole cycle, though it is
// first in source order (the cycle is placed as one, not broken at the
// first type waiting).
func TestTypesFirstUserOfCycleAfterIt(t *testing.T) {
	files := map[string][]string{
		"p/a.go": {"type O struct{ c C }"},
		"p/b.go": {"type C struct{ d *D }"},
		"p/c.go": {"type D struct{ c *C }"},
	}
	rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
	want := []string{"p/b.go:type C", "p/c.go:type D", "p/a.go:type O"}
	if !slices.Equal(rows, want) {
		t.Fatalf("%q, want %q", rows, want)
	}
}

// A type whose only user is in another section (a test) moves to the top
// of its own section, not into the user's: the tests section is byFiles'.
func TestTypesFirstNotAcrossSections(t *testing.T) {
	files := map[string][]string{
		"p/a.go":      {"func Main() { Use() }", "func Use() {}"},
		"p/z.go":      {"type T struct{ n int }"},
		"p/a_test.go": {`import "testing"`, "func TestT(t *testing.T) { var x T; _ = x }"},
	}
	base, target := tfVer(1, files), tfVer(2, files)
	rows := tfOpen(t, base, target) // tfHolds: each section its own
	tests := func(rows []string) []string {
		return slices.DeleteFunc(slices.Clone(rows), func(r string) bool { return !strings.Contains(r, "_test.go") })
	}
	if got, want := tests(rows), tests(tfByFiles(t, base, target)); !slices.Equal(got, want) {
		t.Fatalf("tests section %q, byFiles %q", got, want)
	}
	tfBefore(t, rows, "p/z.go:type T", "p/a.go:func Main")
}

// A name in a comment or a string is not a use (Go tokens: the changed
// lines are scanned, not searched): A, which names B only there, stays
// before B in source order.
func TestTypesFirstCommentOrStringIsNoUse(t *testing.T) {
	for _, a := range []string{"type A struct{ s string `B` }", "type A struct{ n int /* B */ }", `type A struct{ t [len("B")]int }`} {
		files := map[string][]string{
			"p/a.go": {a},
			"p/b.go": {"type B struct{ n int }"},
		}
		rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
		tfBefore(t, rows, "p/a.go:type A", "p/b.go:type B")
	}
	// the control: a real use moves B up
	files := map[string][]string{
		"p/a.go": {"type A struct{ b B }"},
		"p/b.go": {"type B struct{ n int }"},
	}
	tfBefore(t, tfOpen(t, tfVer(1, files), tfVer(2, files)), "p/b.go:type B", "p/a.go:type A")
}

// Methods (the receiver in the signature, only the body changed) and a
// function whose type parameter's constraint is a changed type come after
// those types.
func TestTypesFirstSignatureUses(t *testing.T) {
	ver := func(v int) tree {
		return tree{
			"p/a.go": goFile("p",
				fmt.Sprintf("func Main() { var x X; x.M(); G(%d) }", v),
				fmt.Sprintf("func (T) M() int {\n\treturn %d\n}", v),
				fmt.Sprintf("func G[K C](k K) {\n\tprintln(%d)\n}", v)),
			"p/x.go": goFile("p", "type X interface{ M() int }"),
			"p/z.go": goFile("p", "func Other() {}", fmt.Sprintf("type T struct{ n%d int }", v), fmt.Sprintf("type C interface{ ~int | ~int%d }", 8*v)),
		}
	}
	rows := tfOpen(t, ver(1), ver(2))
	tfBefore(t, rows, "p/z.go:type T", "p/a.go:func (T) M")
	tfBefore(t, rows, "p/z.go:type C", "p/a.go:func G")
}

// A const block is never a type, an enum of a named type included: it
// keeps byFiles' place; its type goes first.
func TestTypesFirstConstNeverMoves(t *testing.T) {
	for _, decl := range []string{"const ( KA Kind = iota; KB )", "const ( KA = Kind(iota); KB )", "const ( KA z.Kind = iota; KB )", "const perm Kind = 0o644"} {
		base, target := tfCase("println(1)", "func Other() {}", decl, "type Kind int")
		rows := tfOpen(t, base, target)
		by := tfByFiles(t, base, target)
		rest := func(rows []string) []string {
			return slices.DeleteFunc(slices.Clone(rows), func(r string) bool { return r == "p/z.go:type Kind" })
		}
		if rows[0] != "p/z.go:type Kind" || !slices.Equal(rest(rows), rest(by)) {
			t.Fatalf("%s: %q, byFiles %q", decl, rows, by)
		}
	}
	base, target := tfCase("println(N)", "func Other() {}", "const N = 1")
	if got, want := tfOpen(t, base, target), tfByFiles(t, base, target); !slices.Equal(got, want) {
		t.Fatalf("an untyped const moved: %q, byFiles %q", got, want)
	}
}

// A section of types only: a used type before its user, else source order.
func TestTypesFirstOnlyTypes(t *testing.T) {
	files := map[string][]string{
		"p/a.go": {"type C struct{ n int }", "type A struct{ b B }"},
		"p/b.go": {"type B struct{ n int }"},
	}
	rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
	want := []string{"p/a.go:type C", "p/b.go:type B", "p/a.go:type A"}
	if !slices.Equal(rows, want) {
		t.Fatalf("%q, want %q", rows, want)
	}
}

// A section with no types is laid out as before, row for row (tfHolds
// checks it for every section of every case; here a review with none).
func TestTypesFirstNoTypesUnchanged(t *testing.T) {
	base, target := byCallsTrees()
	if got, want := tfOpen(t, base, target), tfByFiles(t, base, target); !slices.Equal(got, want) {
		t.Fatalf("no types: %q, byFiles %q", got, want)
	}
}

// An item that mixes a type and a function (a deleted file: one hunk,
// not cut) is not a type: it stays among the others.
func TestTypesFirstMixedStays(t *testing.T) {
	base := tree{
		"p/a.go": goFile("p", "func Main() { println(1) }", "type T struct{ n1 int }"),
		"p/m.go": goFile("p", "type M struct{ n int }", "func F() { var m M; _ = m }"),
	}
	target := tree{
		"p/a.go": goFile("p", "func Main() { println(2) }", "type T struct{ n2 int }"),
	}
	rows := tfOpen(t, base, target)
	mixed := slices.IndexFunc(rows, func(r string) bool { return strings.Contains(r, "type M") })
	if mixed < 0 || !strings.Contains(rows[mixed], "func F") {
		t.Fatalf("premise: no mixed item: %q", rows)
	}
	// T first; the mixed item where byFiles has it among the others
	tfBefore(t, rows, "p/a.go:type T", rows[mixed])
	by := tfByFiles(t, base, target)
	rest := func(rows []string) []string {
		return slices.DeleteFunc(slices.Clone(rows), func(r string) bool { return r == "p/a.go:type T" })
	}
	if !slices.Equal(rest(rows), rest(by)) {
		t.Fatalf("%q, byFiles %q", rows, by)
	}
}

// A deleted type (removed lines only) is a type of its section, before the
// deleted type that used it.
func TestTypesFirstDeletedType(t *testing.T) {
	base := tree{
		"p/a.go": goFile("p", "func Main() { Use(1) }", "func Use(int) { var x T; _ = x }"),
		"p/z.go": goFile("p", "func Other() {}", "type U struct{ t T }", "type T struct{ n int }"),
	}
	target := tree{
		"p/a.go": goFile("p", "func Main() { Use(2) }", "func Use(int) {}"),
		"p/z.go": goFile("p", "func Other() { println() }"),
	}
	rows := tfOpen(t, base, target)
	tfBefore(t, rows, "p/z.go:type T", "p/z.go:type U")
	tfBefore(t, rows, "p/z.go:type U", "p/a.go:func Main")
}

// One name declared in two packages: a bare name is its own package's
// type (directory and package clause); a qualified one (a.T) or a dot
// import makes no use, so a type of another package keeps source order.
func TestTypesFirstSameNameTwoPackages(t *testing.T) {
	t.Run("bare", func(t *testing.T) {
		files := map[string][]string{
			"b/b.go": {"type B struct{ t T }"},
			"b/t.go": {"type T struct{ n int }"},
			"c/t.go": {"type T struct{ m int }"},
		}
		rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
		want := []string{"b/t.go:type T", "b/b.go:type B", "c/t.go:type T"}
		if !slices.Equal(rows, want) {
			t.Fatalf("%q, want %q", rows, want)
		}
	})
	t.Run("qualified and dot", func(t *testing.T) {
		files := map[string][]string{
			"a/b.go": {`import "x/z"`, "type B struct{ t z.T }"},
			"a/c.go": {`import . "x/z"`, "type C struct{ t T }"},
			"z/t.go": {"type T struct{ n int }"},
		}
		rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
		want := []string{"a/b.go:type B", "a/c.go:type C", "z/t.go:type T"}
		if !slices.Equal(rows, want) {
			t.Fatalf("%q, want %q", rows, want)
		}
	})
	t.Run("other package clause", func(t *testing.T) {
		// p/a_test.go is package p_test: its bare T is not p's T
		files := map[string][]string{
			"p/a_test.go": {"type A struct{ t T }"},
			"p/t_test.go": {"type T struct{ n int }"},
		}
		ver := func(v int) tree {
			tr := tfVer(v, files)
			tr["p/a_test.go"] = []byte(strings.Replace(string(tr["p/a_test.go"]), "package p", "package p_test", 1))
			return tr
		}
		rows := tfOpen(t, ver(1), ver(2))
		tfBefore(t, rows, "p/a_test.go:type A", "p/t_test.go:type T")
	})
}

// A type used by a function before it in its own file comes before it.
func TestTypesFirstSameFileUser(t *testing.T) {
	files := map[string][]string{
		"p/a.go": {"func Main() { Use() }", "func Use() { var x T; _ = x }", "type T struct{ n int }"},
	}
	rows := tfOpen(t, tfVer(1, files), tfVer(2, files))
	tfBefore(t, rows, "p/a.go:type T", "p/a.go:func Main")
}

// An added file's types stay in the file (front, 2026-12-14, amending
// types-first for added files): its rows are one run under one head.
func TestTypesFirstLeavesAnAddedFilesTypesInTheFile(t *testing.T) {
	base, target := tfCase("var x T; _ = x", "func Other() {}", "type T struct{ n int }")
	if rows := tfOpen(t, base, target); rows[0] != "p/z.go:type T" {
		t.Fatalf("premise: a changed file's type comes first: %q", rows)
	}
	delete(base, "p/z.go")
	rows := tfOpen(t, base, target)
	first, last, n := -1, -1, 0
	for i, r := range rows {
		if strings.HasPrefix(r, "p/z.go:") {
			if first < 0 {
				first = i
			}
			last, n = i, n+1
		}
	}
	if n == 0 || last-first+1 != n || !slices.Contains(rows, "p/z.go:type T") {
		t.Fatalf("the added file's rows are not one run with its type: %q", rows)
	}
}
