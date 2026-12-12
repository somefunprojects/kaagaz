package diffcore

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// These tests prove that each rarely taken path runs, by watching the
// events the package reports through testHookEvent, and that its result is
// still exact.

// diffEvents runs Diff and returns its result and the events it reported.
func diffEvents(t *testing.T, a, b []byte, o Options) (Result, []string) {
	t.Helper()
	var got []string
	testHookEvent = func(name string) { got = append(got, name) }
	defer func() { testHookEvent = nil }()
	ta, tb := bytetext.New(a), bytetext.New(b)
	r, err := Diff(context.Background(), ta, tb, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(ta, tb, r); err != nil {
		t.Fatalf("result does not verify: %v", err)
	}
	return r, got
}

// frequentOnly returns texts whose only shared line, "}", occurs n times:
// with n well above maxChain, histogram finds no anchor and hands over to
// Myers.
func frequentOnly(n int) (a, b []byte) {
	var x, y bytes.Buffer
	for i := range n {
		fmt.Fprintf(&x, "}\nA%d\n", i)
		fmt.Fprintf(&y, "}\nB%d\n", i)
	}
	return x.Bytes(), y.Bytes()
}

func TestHistogramFallsBackToMyers(t *testing.T) {
	for _, n := range []int{10, 100} {
		a, b := frequentOnly(n)
		checkDiff(t, a, b, Options{})
		_, ev := diffEvents(t, a, b, Options{})
		if got, want := slices.Contains(ev, "align.myers"), n > maxChain; got != want {
			t.Errorf("n=%d: Myers fallback ran = %v, want %v (events %v)", n, got, want, ev)
		}
	}
}

func TestMyersCutoff(t *testing.T) {
	// Every line frequent and the edit distance far above the cutoff.
	var a, b bytes.Buffer
	for i := range 20000 {
		a.WriteString([]string{"}\n", "{\n", "\n"}[(i*7)%3])
		b.WriteString([]string{"}\n", "{\n", "\n"}[(i*i)%3])
	}
	r := checkDiff(t, a.Bytes(), b.Bytes(), Options{})
	_, ev := diffEvents(t, a.Bytes(), b.Bytes(), Options{})
	if !slices.Contains(ev, "myers.cutoff") {
		t.Fatalf("cutoff never fired: %v", ev)
	}
	if r.Precision != Exact || len(r.Hunks) < 100 {
		t.Errorf("got %v with %d hunks; want an exact result that kept many anchors", r.Precision, len(r.Hunks))
	}
}

func TestOutOfBudgetEvent(t *testing.T) {
	a, b := frequentOnly(100)
	r, ev := diffEvents(t, a, b, Options{MaxCost: 10})
	if !slices.Contains(ev, "align.out-of-budget") || r.Precision != Coarse {
		t.Errorf("events %v, precision %v; want out-of-budget and Coarse", ev, r.Precision)
	}
}

// TestFallbackPaths damages results before verification. Damaging the
// refined result must yield the plain fallback; damaging that too, the
// whole replacement; damaging all three, an error.
func TestFallbackPaths(t *testing.T) {
	damages := []func(*Result){
		func(r *Result) { r.Hunks[0].BaseOff++ },
		func(r *Result) { r.Hunks = r.Hunks[1:] },
		func(r *Result) { r.Hunks[0].New = []byte("garbage\n") },
		func(r *Result) { r.Hunks[0].Inner = []InnerEdit{{Base: bytetext.ByteRange{Start: 0, End: 1}}} },
		func(r *Result) { r.Hunks = append(r.Hunks, r.Hunks[0]) },
	}
	a := []byte("a\nb\nc\nd\ne\n")
	b := []byte("a\nB\nc\nd\nE\n")
	for i, damage := range damages {
		for _, tc := range []struct {
			stages []string
			want   string // the event of the fallback that succeeds, or "" for an error
		}{
			{[]string{"refined"}, "fallback.plain"},
			{[]string{"refined", "plain"}, "fallback.replace"},
			{[]string{"refined", "plain", "replace"}, ""},
		} {
			t.Run(fmt.Sprint(i, tc.stages), func(t *testing.T) {
				testHookCorrupt = func(stage string, r *Result) {
					if slices.Contains(tc.stages, stage) && len(r.Hunks) > 0 {
						damage(r)
					}
				}
				defer func() { testHookCorrupt = nil }()
				var ev []string
				testHookEvent = func(name string) { ev = append(ev, name) }
				defer func() { testHookEvent = nil }()
				ta, tb := bytetext.New(a), bytetext.New(b)
				r, err := Diff(context.Background(), ta, tb, Options{})
				if tc.want == "" {
					if err == nil {
						t.Fatalf("all fallbacks damaged, but Diff returned no error")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if r.Fallback == nil || r.Precision != Coarse || ev[len(ev)-1] != tc.want {
					t.Fatalf("Fallback = %v, Precision = %v, events %v; want an error, Coarse and %s", r.Fallback, r.Precision, ev, tc.want)
				}
				if err := Verify(ta, tb, r); err != nil {
					t.Fatalf("fallback result does not verify: %v", err)
				}
			})
		}
	}
}

// TestVerifyCanonical checks each canonical-form rule of Verify on a
// hand-built result that satisfies I1-I4 but breaks that one rule.
func TestVerifyCanonical(t *testing.T) {
	text := func(s string) *bytetext.Text { return bytetext.New([]byte(s)) }
	inner := func(ob, oe, nb, ne int) InnerEdit {
		return InnerEdit{Base: bytetext.ByteRange{Start: ob, End: oe}, Target: bytetext.ByteRange{Start: nb, End: ne}}
	}
	tests := []struct {
		name         string
		base, target string
		edits        []edit
		inner        [][]InnerEdit
		want         string
	}{
		{"no-op", "a\nb\n", "a\nb\n", []edit{{0, 2, 0, 2}}, nil, "changes nothing"},
		{"equal first line", "a\nb\n", "a\nc\n", []edit{{0, 2, 0, 2}}, nil, "unchanged line"},
		{"equal last line", "b\na\n", "c\na\n", []edit{{0, 2, 0, 2}}, nil, "unchanged line"},
		{"touching hunks", "a\nb\n", "x\ny\n", []edit{{0, 1, 0, 1}, {1, 2, 1, 2}}, nil, "should be one hunk"},
		{"touching inner edits", "ab\n", "cd\n", []edit{{0, 1, 0, 1}}, [][]InnerEdit{{inner(0, 1, 0, 1), inner(1, 2, 1, 2)}}, "should be one edit"},
		{"split rune", "é\n", "è\n", []edit{{0, 1, 0, 1}}, [][]InnerEdit{{inner(1, 2, 1, 2)}}, "splits a UTF-8"},
	}
	for _, tt := range tests {
		ta, tb := text(tt.base), text(tt.target)
		r := Result{Hunks: makeHunks(ta, tb, tt.edits)}
		for i, in := range tt.inner {
			r.Hunks[i].Inner = in
		}
		err := Verify(ta, tb, r)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: Verify = %v, want an error containing %q", tt.name, err, tt.want)
		}
	}
}
