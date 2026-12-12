package gounits

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// oracleErrChange is errChange at f2bd853e.
func oracleErrChange(old, new []byte) (signal string, suspect bool, evidence string) {
	ots, nts := errScan(old), errScan(new)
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
	os := errPath(ots, rename, func(n string) bool { return ErrLike(n) || ErrLike(rename[n]) })
	ns := errPath(nts, nil, func(n string) bool { return ErrLike(n) || ErrLike(back[n]) })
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

func TestHyd2SetsFocusedCases(t *testing.T) {
	cases := []struct {
		name     string
		path     string
		old, new string
	}{
		{
			name: "methods vs funcs, pointer/value/generic receivers",
			path: "p/x.go",
			old: sets2File([]string{
				"type T[K any] struct{}",
				"func Run() {}",
				"func (T[K]) Run() {}",
				"func (*T[K]) Run() {}",
				"func Run() {}", // duplicate
			}),
			new: sets2File([]string{
				"type T[K comparable] struct{}",
				"func Run() int { return 1 }",
				"func (T[K]) Run() {}",
				"func (*T[K]) Run() int { return 2 }",
				"func (T[K]) Run() {}", // duplicate in different position
			}),
		},
		{
			name: "empty, blank, init, and non-ASCII names",
			path: "p/x_test.go",
			old: sets2File([]string{
				"var _ = 1",
				"func _() {}",
				"func init() { a() }",
				"func init() { b() }",
				"func Ünï() {}",
				"var Ä, _ = 1, 2",
			}),
			new: sets2File([]string{
				"var _ = 2",
				"func _() { x() }",
				"func init() { b() }",
				"func init() { a() }",
				"func Ünï() int { return 1 }",
				"var _, Ä = 2, 1",
			}),
		},
		{
			name: "duplicate keys interleaved in cut",
			path: "p/dup.go",
			old:  sets2File([]string{"func A() { x() }", "func B() {}", "func A() { y() }", "func C() {}"}),
			new:  sets2File([]string{"func A() { x() }", "func C() { z() }", "func A() { y() }", "func B() {}"}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := fileChange(t, tc.path, tc.old, tc.new)
			a := Analyze(f)
			if a == nil || a.Problem != "" {
				t.Fatalf("unexpected analyze problem: %+v", a)
			}
			var all []diffcore.Hunk
			for _, c := range f.Changes {
				for _, h := range c.Hunks {
					all = append(all, h)
					gp, gk := a.cut(h)
					wp, wk := oracleCut(a, h)
					if !reflect.DeepEqual(gp, wp) || !reflect.DeepEqual(gk, wk) {
						t.Fatalf("cut mismatch: got %v, want %v", gk, wk)
					}
				}
			}
			for _, test := range []bool{false, true} {
				g := a.Unit(all, test)
				w := revOracleUnit(a, all, test)
				if !reflect.DeepEqual(g, w) {
					t.Fatalf("Unit(test=%v) mismatch:\n got %+v\nwant %+v", test, g, w)
				}
			}
		})
	}
}

func TestHyd2ErrChangeMatchesOracle(t *testing.T) {
	pairs := [][2]string{
		{
			`if err := f(); err != nil { return err }`,
			`if e := f(); e != nil { return e }`,
		},
		{
			`if err := f(); err != nil { _ = err }`,
			`if err := f(); err != nil { return err }`,
		},
		{
			`x := f(); _ = x`,
			`_ = f()`,
		},
		{
			`if ü := f(); ü != nil { return ü }`,
			`if err := f(); err != nil { return err }`,
		},
		{
			`a := 1; b := 2; if err := g(a, b); err != nil { return err }`,
			`c := 1; a := 2; if err := g(c, a); err != nil { return err }`,
		},
	}
	for i, p := range pairs {
		gs, gsus, gev := errChange([]byte(p[0]), []byte(p[1]))
		ws, wsus, wev := oracleErrChange([]byte(p[0]), []byte(p[1]))
		if gs != ws || gsus != wsus || gev != wev {
			t.Fatalf("pair %d: got (%q, %v, %q), want (%q, %v, %q)", i, gs, gsus, gev, ws, wsus, wev)
		}
	}
}
