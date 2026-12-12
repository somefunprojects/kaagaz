package gounits

// Second review of the fix round 4f920eec: cut, Unit and errChange held to
// f2bd853e's code (copied below) on hunks whose keys repeat out of order,
// keys equal but for the receiver's pointer or generic arguments, "_" and
// init (keys with "#n"), methods and funcs of one name, non-ASCII; and the
// growth of Analyze, Split and Unit on one type group of n types.

import (
	"bytes"
	"fmt"
	"go/token"
	"math/rand/v2"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// rev2OracleCut is Analysis.cut at f2bd853e.
func rev2OracleCut(a *Analysis, h diffcore.Hunk) ([]diffcore.Hunk, [][]string) {
	var os, ns []seg
	if a.Old != nil {
		os = a.Old.segs(h.Base)
	}
	if a.New != nil {
		ns = a.New.segs(h.Target)
	}
	whole := func() ([]diffcore.Hunk, [][]string) {
		var ks []string
		for _, s := range append(slices.Clone(os), ns...) {
			if !slices.Contains(ks, s.key) {
				ks = append(ks, s.key)
			}
		}
		if len(ks) == 0 {
			ks = []string{"package"}
		}
		return []diffcore.Hunk{h}, [][]string{ks}
	}
	if len(os)+len(ns) <= 1 || (len(os) <= 1 && len(ns) <= 1 && (len(os) == 0 || len(ns) == 0 || os[0].key == ns[0].key)) {
		return whole()
	}
	has := func(ss []seg, k string) bool {
		return slices.ContainsFunc(ss, func(s seg) bool { return s.key == k })
	}
	bpos, tpos := h.Base.Start, h.Target.Start
	var pieces []diffcore.Hunk
	var keys [][]string
	emit := func(ob, oe, nb, ne int, k string) {
		p := diffcore.Hunk{
			Base: bytetext.LineRange{Start: ob, End: oe}, Target: bytetext.LineRange{Start: nb, End: ne},
		}
		p.BaseOff, p.Old = span(a.Old, h, ob, oe, true)
		p.TargetOff, p.New = span(a.New, h, nb, ne, false)
		pieces = append(pieces, p)
		keys = append(keys, []string{k})
	}
	i, j := 0, 0
	for i < len(os) || j < len(ns) {
		switch {
		case i < len(os) && j < len(ns) && os[i].key == ns[j].key:
			emit(os[i].start, os[i].end, ns[j].start, ns[j].end, os[i].key)
			bpos, tpos = os[i].end, ns[j].end
			i++
			j++
		case i < len(os) && !has(ns[j:], os[i].key):
			emit(os[i].start, os[i].end, tpos, tpos, os[i].key)
			bpos = os[i].end
			i++
		case j < len(ns) && !has(os[i:], ns[j].key):
			emit(bpos, bpos, ns[j].start, ns[j].end, ns[j].key)
			tpos = ns[j].end
			j++
		default:
			return whole()
		}
	}
	// The pieces must give back h exactly.
	var ob, nb []byte
	for _, p := range pieces {
		ob = append(ob, p.Old...)
		nb = append(nb, p.New...)
	}
	if !bytes.Equal(ob, h.Old) || !bytes.Equal(nb, h.New) || len(pieces) == 0 ||
		pieces[0].BaseOff != h.BaseOff || pieces[0].TargetOff != h.TargetOff {
		return whole()
	}
	return pieces, keys
}

// rev2OracleErrChange is errChange at f2bd853e.
func rev2OracleErrChange(old, new []byte) (signal string, suspect bool, evidence string) {
	ots, nts := errScan(old), errScan(new)
	// The renaming: the k-th plain name that vanished is the k-th that
	// appeared, when as many did.
	on, nn := plainNames(ots), plainNames(nts)
	var gone, came []string
	for _, n := range on {
		if !slices.Contains(nn, n) {
			gone = append(gone, n)
		}
	}
	for _, n := range nn {
		if !slices.Contains(on, n) {
			came = append(came, n)
		}
	}
	rename, back := map[string]string{}, map[string]string{}
	if len(gone) == len(came) {
		for k := range gone {
			rename[gone[k]], back[came[k]] = came[k], gone[k]
		}
	}
	// A name is an error on both sides or on neither: a renamed name is an
	// error when either of its spellings is named like one.
	os := errPath(ots, rename, func(n string) bool { return ErrLike(n) || ErrLike(rename[n]) })
	ns := errPath(nts, nil, func(n string) bool { return ErrLike(n) || ErrLike(back[n]) })
	// The base's statements, in order, among the new side's.
	j := 0
	var gained []errStmt
	lost := ""
	for _, o := range os {
		k := j
		for k < len(ns) && ns[k].text != o.text {
			k++
		}
		if k == len(ns) {
			lost = o.text
			break
		}
		gained = append(gained, ns[j:k]...)
		j = k + 1
	}
	switch {
	case lost != "":
		return SigErrHandling, true, "a statement of its error paths (checks, their branches, wraps, discards) changed or is gone: " + lost
	case j < len(ns):
		gained = append(gained, ns[j:]...)
	}
	for _, g := range gained {
		if g.discard {
			return SigErrHandling, true, "a call's result is now assigned to blank: " + g.text
		}
	}
	if len(gained) > 0 {
		return SigErrAdded, false, fmt.Sprintf("%d statements gained in its error paths, none lost, e.g. %s", len(gained), gained[0].text)
	}
	return "", false, ""
}

func rev2Check(t *testing.T, name, osrc, nsrc string, strict bool) {
	t.Helper()
	f := fileChange(t, "p/x.go", osrc, nsrc)
	a := Analyze(f)
	if a == nil || a.Problem != "" {
		t.Fatalf("%s: no analysis: %v", name, a)
	}
	var all []diffcore.Hunk
	for _, c := range f.Changes {
		for _, h := range c.Hunks {
			all = append(all, h)
			gp, gk := a.cut(h)
			wp, wk := rev2OracleCut(a, h)
			if !reflect.DeepEqual(gp, wp) || !reflect.DeepEqual(gk, wk) {
				t.Fatalf("%s: cut differs from f2bd853e\n got %q\nwant %q", name, gk, wk)
			}
		}
	}
	for _, hs := range [][]diffcore.Hunk{all, append(slices.Clone(all), all...), reversedHunks(all)} {
		for _, test := range []bool{false, true} {
			if g, w := a.Unit(hs, test), revOracleUnit(a, hs, test); !reflect.DeepEqual(g, w) {
				t.Fatalf("%s: Unit differs from the old code\n got %+v\nwant %+v", name, g, w)
			}
		}
	}
	if strict {
		checkSplit(t, f)
		return
	}
	// A shuffle may be kept whole (cut's fallback, as at f2bd853e): only
	// that the split still gives the new side back.
	nf := splitFile(f)
	var ps []diffcore.Hunk
	for _, c := range nf.Changes {
		ps = append(ps, c.Hunks...)
	}
	if got, err := diffcore.Apply(f.Old.Data, ps); err != nil || !bytes.Equal(got, f.New.Data) {
		t.Fatalf("%s: the split does not give the new side: %v", name, err)
	}
}

func reversedHunks(hs []diffcore.Hunk) []diffcore.Hunk {
	out := slices.Clone(hs)
	slices.Reverse(out)
	return out
}

// TestRev2CutRepeatedKeysOutOfOrder: one hunk whose keys repeat on both
// sides in different orders (A B A C against C A B A, and the like), so
// the look-ahead's "is k still ahead" is asked of keys whose last index is
// behind, at, and past the cursor.
func TestRev2CutRepeatedKeysOutOfOrder(t *testing.T) {
	d := map[string]string{
		"A":  "func A() int { return %d }",
		"B":  "func B() int { return %d }",
		"C":  "func C() int { return %d }",
		"M":  "func (T) A() int { return %d }",
		"P":  "func (*T) A() int { return %d }",
		"G":  "func (T[K]) A() int { return %d }",
		"I":  "func init() { _ = %d }",
		"_":  "var _ = %d",
		"U":  "func Ünï() int { return %d }",
		"V":  "var a, b = %d, 0",
		"V2": "var b, a = %d, 0",
	}
	src := func(seq string, salt int) string {
		var ds []string
		for i, k := range strings.Fields(seq) {
			ds = append(ds, fmt.Sprintf(d[k], salt*100+i))
		}
		return "package p\n\ntype T struct{}\n\n" + strings.Join(ds, "\n\n") + "\n"
	}
	cases := [][2]string{
		{"A B A C", "C A B A"},
		{"A B A C", "A C B A"},
		{"A A B", "B A A"},
		{"A B C A", "A B C A"},
		{"A B C", "C B A"},
		{"M P G A", "A G P M"},
		{"M P M P", "P M P M"},
		{"I _ I _", "_ I _ I"},
		{"I I I", "I I"},
		{"U A U", "A U A"},
		{"V V2 V", "V2 V V2"},
		{"A B A B A", "B A B A B"},
		{"A", "B A B"},
		{"C B A C", "A"},
	}
	for _, c := range cases {
		for _, salt := range [][2]int{{1, 2}, {1, 1}} {
			o, n := src(c[0], salt[0]), src(c[1], salt[1])
			if o == n {
				continue
			}
			rev2Check(t, c[0]+" -> "+c[1], o, n, true)
			rev2Check(t, c[1]+" -> "+c[0], n, o, true)
		}
	}
}

// TestRev2CutRandomKeySequences: random sequences over a small alphabet
// of colliding keys, old and new each a shuffle with repeats.
func TestRev2CutRandomKeySequences(t *testing.T) {
	r := rand.New(rand.NewPCG(26, 11))
	forms := []string{
		"func A() int { return %d }", "func (T) A() int { return %d }", "func (*T) A() int { return %d }",
		"func (T[K]) A() int { return %d }", "func init() { _ = %d }", "var _ = %d", "func Ä() int { return %d }",
		"const X = %d", "var a, b = %d, 0", "type S%d struct{}",
	}
	gen := func(n int) []int {
		var out []int
		for range n {
			out = append(out, r.IntN(len(forms)))
		}
		return out
	}
	src := func(seq []int, salt int) string {
		var ds []string
		for i, k := range seq {
			v := salt*1000 + i
			if strings.HasPrefix(forms[k], "type") {
				v = 1 // a type keeps its name
			}
			ds = append(ds, fmt.Sprintf(forms[k], v))
		}
		return "package p\n\ntype T struct{}\n\n" + strings.Join(ds, "\n\n") + "\n"
	}
	for trial := range 300 {
		o := gen(1 + r.IntN(12))
		n := slices.Clone(o)
		r.Shuffle(len(n), func(i, j int) { n[i], n[j] = n[j], n[i] })
		if r.IntN(2) == 0 {
			n = append(n, gen(1+r.IntN(3))...)
		}
		os, ns := src(o, 1), src(n, 1+r.IntN(2))
		if os == ns {
			continue
		}
		rev2Check(t, fmt.Sprintf("trial %d %v -> %v", trial, o, n), os, ns, false)
	}
}

// TestRev2ErrChangeMatchesOld: errChange on random bodies with names that
// repeat, vanish, appear, and are renamed one to one or not.
func TestRev2ErrChangeMatchesOld(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	stmts := []string{
		"if err != nil { return err }", "if e != nil { return e }", "_ = f()", "x := g()",
		"if err := h(); err != nil { return fmt.Errorf(\"w: %w\", err) }", "return nil", "err = k(x)",
		"if ërr != nil { return ërr }", "y, err := g2()", "_, _ = a, b",
	}
	body := func() string {
		var ss []string
		for range r.IntN(8) {
			ss = append(ss, stmts[r.IntN(len(stmts))])
		}
		return "func F() error {\n" + strings.Join(ss, "\n") + "\n}"
	}
	for trial := range 3000 {
		o, n := []byte(body()), []byte(body())
		if r.IntN(3) == 0 {
			n = bytes.ReplaceAll(o, []byte("err"), []byte("e2"))
		}
		gs, gsu, ge := errChange(o, n)
		ws, wsu, we := rev2OracleErrChange(o, n)
		if gs != ws || gsu != wsu || ge != we {
			t.Fatalf("trial %d:\n%s\n->\n%s\ngot %q %v %q, f2bd853e %q %v %q", trial, o, n, gs, gsu, ge, ws, wsu, we)
		}
	}
}

// TestRev2TypeGroupLinear: a file whose one type group of n types has
// every other line changed. Analyze, Split and Unit of all its hunks, min
// of 7; four times n must not take sixteen times as long.
func TestRev2TypeGroupLinear(t *testing.T) {
	// Manager (2026-11-26): no garbage collection while timing; a collection scanning the
	// whole live parse once per call swung the ratio by ±1 at these sizes.
	if testing.Short() {
		t.Skip("wall-clock growth ratio: flakes under a loaded machine at these sizes; scripts/check full tier (manager, 2026-11-26)")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	gen := func(n, salt int) string {
		var b strings.Builder
		b.WriteString("package p\n\ntype (\n")
		for i := range n {
			v := 0
			if i%2 == 0 {
				v = salt
			}
			fmt.Fprintf(&b, "\tT%d [%d]int\n", i, v)
		}
		b.WriteString(")\n")
		return b.String()
	}
	run := func(n int) time.Duration {
		f := fileChange(t, "p/x.go", gen(n, 1), gen(n, 2))
		best := time.Duration(1 << 62)
		for range 7 {
			st := time.Now()
			a := Analyze(f)
			Split(&changeset.ChangeSet{Files: []*changeset.FileChange{f}})
			var hs []diffcore.Hunk
			for _, c := range f.Changes {
				hs = append(hs, c.Hunks...)
			}
			a.Unit(hs, false)
			if d := time.Since(st); d < best {
				best = d
			}
		}
		return best
	}
	run(200)
	small, big := run(1000), run(4000)
	if ratio := float64(big) / float64(small); ratio > 8 {
		t.Errorf("type group of 1000: %v, of 4000: %v (x%.1f, linear is x4)", small, big, ratio)
	}
	_, _ = token.IDENT, bytetext.LineRange{}
}
