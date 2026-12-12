package diffcore

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// optionSets are the configurations every property test runs under. The
// tiny budgets force coarse results, which must be exactly as correct (I11).
var optionSets = []struct {
	name string
	o    Options
}{
	{"histogram", Options{}},
	{"myers", Options{Algorithm: Myers}},
	{"cost1", Options{MaxCost: 1}},
	{"cost50", Options{MaxCost: 50}},
	{"cost500", Options{MaxCost: 500}},
	{"deadline1ns", Options{Deadline: time.Nanosecond}},
	{"noinner", Options{InnerMaxBytes: -1}},
	{"inner16", Options{InnerMaxBytes: 16}},
}

func TestRandomRoundTrip(t *testing.T) {
	n := 3000
	if testing.Short() {
		n = 300
	}
	for _, os := range optionSets {
		t.Run(os.name, func(t *testing.T) {
			g := newGen(uint64(len(os.name)))
			for range n {
				a, b := g.pair(g.r.IntN(40))
				checkDiff(t, a, b, os.o)
			}
		})
	}
}

// TestCoarseUnderEveryBudget sweeps MaxCost from 1 upward on one input, so
// the budget runs out at every possible point of the pipeline.
func TestCoarseUnderEveryBudget(t *testing.T) {
	g := newGen(7)
	a, b := g.pair(60)
	full := checkDiff(t, a, b, Options{})
	sawCoarse := false
	for cost := int64(1); cost < 4000; cost += 7 {
		r := checkDiff(t, a, b, Options{MaxCost: cost})
		sawCoarse = sawCoarse || r.Precision == Coarse
	}
	if !sawCoarse {
		t.Error("no budget produced a coarse result; the sweep tests nothing")
	}
	if full.Precision != Exact {
		t.Errorf("unbounded diff is %v", full.Precision)
	}
}

func TestAdversarial(t *testing.T) {
	rep := func(s string, n int) string { return strings.Repeat(s, n) }
	code := "package p\n\nfunc a() {\n\treturn 1\n}\n\nfunc b() {\n\treturn 2\n}\n"
	tests := []struct{ name, a, b string }{
		{"both empty", "", ""},
		{"empty to text", "", "a\nb\n"},
		{"text to empty", "a\nb\n", ""},
		{"empty to newline", "", "\n"},
		{"no final newline either", "a\nb", "a\nc"},
		{"drop final newline", "a\nb\n", "a\nb"},
		{"add final newline", "a\nb", "a\nb\n"},
		{"lf to crlf", "a\nb\nc\n", "a\r\nb\r\nc\r\n"},
		{"crlf to lf", "a\r\nb\r\n", "a\nb\n"},
		{"mixed", "a\nb\r\nc\rd", "a\r\nb\nc\nd\r"},
		{"lone cr", "a\rb\rc\r", "a\rx\rc\r"},
		{"cr becomes crlf split", "a\r\nb", "a\r\r\nb"},
		{"add bom", "x\ny\n", bytetext.UTF8BOM + "x\ny\n"},
		{"remove bom", bytetext.UTF8BOM + "x\n", "x\n"},
		{"bom only", bytetext.UTF8BOM, ""},
		{"invalid utf8", "a\xff\xfeb\n", "a\xff\xfdb\n"},
		{"nuls", "\x00\x00\n\x00", "\x00\n\x00\x00"},
		{"binary", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR", "\x89PNG\r\n\x1a\n\x00\x01\x00\rIHDR"},
		{"bidi", "if x {\n", "if x‮ {\n"},
		{"all one line", rep("x\n", 1000), rep("x\n", 1003)},
		{"all one line shrink", rep("x\n", 1000), rep("x\n", 3)},
		{"all one line changed in middle", rep("x\n", 500) + "y\n" + rep("x\n", 500), rep("x\n", 1001)},
		{"all blank", rep("\n", 300), rep("\n", 200) + "a\n" + rep("\n", 100)},
		{"pure insert", code, strings.Replace(code, "\nfunc b", "\nfunc c() {\n}\n\nfunc b", 1)},
		{"pure delete", code, strings.Replace(code, "func a() {\n\treturn 1\n}\n\n", "", 1)},
		{"total rewrite", code, rep("something else entirely\n", 7)},
		{"reindent", code, strings.ReplaceAll(code, "\t", "    ")},
		{"whitespace only line", "a\n  \nb\n", "a\n\t\nb\n"},
		{"swap", "a\nb\n", "b\na\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, os := range optionSets {
				checkDiff(t, []byte(tt.a), []byte(tt.b), os.o)
			}
		})
	}
}

func TestLarge(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	t.Run("10MB single line", func(t *testing.T) {
		a := bytes.Repeat([]byte("abcdefghij"), 1<<20)
		b := bytes.Clone(a)
		b[len(b)/2] = 'X'
		r := checkDiff(t, a, b, Options{})
		if len(r.Hunks) != 1 || r.Hunks[0].Inner != nil {
			t.Errorf("got %d hunks, inner %v; want 1 hunk without inner edits (too large)", len(r.Hunks), r.Hunks[0].Inner != nil)
		}
		checkDiff(t, a, append(bytes.Clone(a), '\n'), Options{})
	})
	t.Run("1M short lines", func(t *testing.T) {
		var a, b bytes.Buffer
		for i := range 1 << 20 {
			fmt.Fprintf(&a, "%d\n", i)
			switch {
			case i%1000 == 7:
				fmt.Fprintf(&b, "%d changed\n", i)
			case i%5000 == 9:
			default:
				fmt.Fprintf(&b, "%d\n", i)
			}
		}
		checkDiff(t, a.Bytes(), b.Bytes(), Options{})
		checkDiff(t, a.Bytes(), b.Bytes(), Options{Deadline: 5 * time.Millisecond})
	})
	t.Run("1M identical lines", func(t *testing.T) {
		a := bytes.Repeat([]byte("}\n"), 1<<20)
		b := append(bytes.Repeat([]byte("}\n"), 1<<19), append([]byte("x\n"), bytes.Repeat([]byte("}\n"), 1<<19+5)...)...)
		checkDiff(t, a, b, Options{Deadline: 2 * time.Second})
	})
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Diff(ctx, bytetext.New([]byte("a\n")), bytetext.New([]byte("b\n")), Options{})
	if err != context.Canceled {
		t.Errorf("Diff with cancelled context: err = %v, want context.Canceled", err)
	}
}

// TestVerifyCatches mutates correct results in many small ways: Verify must
// reject every one. A verifier that accepts garbage would make every other
// test meaningless.
func TestVerifyCatches(t *testing.T) {
	g := newGen(11)
	caught := 0
	for range 2000 {
		a, b := g.pair(20)
		ta, tb := bytetext.New(a), bytetext.New(b)
		r := checkDiff(t, a, b, Options{})
		if len(r.Hunks) == 0 {
			continue
		}
		bad := cloneResult(r)
		h := &bad.Hunks[g.r.IntN(len(bad.Hunks))]
		var what string
		switch g.r.IntN(9) {
		case 0:
			h.BaseOff++
			what = "BaseOff+1"
		case 1:
			h.Target.End++
			what = "Target.End+1"
		case 2:
			h.Base.Start--
			what = "Base.Start-1"
		case 3:
			if len(h.New) == 0 {
				continue
			}
			h.New = append(bytes.Clone(h.New[:len(h.New)-1]), h.New[len(h.New)-1]^1)
			what = "flip last New byte"
		case 4:
			if len(bad.Hunks) < 2 {
				continue
			}
			bad.Hunks[0], bad.Hunks[1] = bad.Hunks[1], bad.Hunks[0]
			what = "swap hunks"
		case 5:
			bad.Hunks = bad.Hunks[:len(bad.Hunks)-1]
			what = "drop last hunk"
		case 6:
			if len(h.Inner) == 0 {
				continue
			}
			h.Inner[0].Target.End = len(h.New) + 1
			what = "inner past hunk"
		case 7:
			if len(h.Inner) == 0 || h.Inner[0].Base.Start == 0 {
				continue
			}
			h.Inner[0].Base.Start--
			what = "inner start-1"
		case 8:
			bad.Hunks = append(bad.Hunks, bad.Hunks[len(bad.Hunks)-1])
			what = "duplicate hunk"
		}
		if Verify(ta, tb, bad) == nil {
			t.Fatalf("Verify accepted a damaged result (%s)\nbase:   %q\ntarget: %q", what, a, b)
		}
		caught++
	}
	if caught < 1000 {
		t.Fatalf("only %d damaged results were tried", caught)
	}
}

func cloneResult(r Result) Result {
	c := r
	c.Hunks = append([]Hunk(nil), r.Hunks...)
	for i := range c.Hunks {
		c.Hunks[i].Inner = append([]InnerEdit(nil), r.Hunks[i].Inner...)
	}
	return c
}

func TestApplyRejects(t *testing.T) {
	src := []byte("a\nb\nc\n")
	tests := []struct {
		name string
		hs   []Hunk
	}{
		{"mismatch", []Hunk{{BaseOff: 2, Old: []byte("x\n")}}},
		{"past end", []Hunk{{BaseOff: 5, Old: []byte("c\nd")}}},
		{"overlap", []Hunk{{BaseOff: 0, Old: []byte("a\nb\n")}, {BaseOff: 2, Old: []byte("b\n")}}},
		{"unsorted", []Hunk{{BaseOff: 4, Old: []byte("c\n")}, {BaseOff: 0, Old: []byte("a\n")}}},
	}
	for _, tt := range tests {
		if got, err := Apply(src, tt.hs); err == nil {
			t.Errorf("%s: Apply = %q, want an error", tt.name, got)
		}
	}
}

// TestDeterminism checks I10 for Exact results and for MaxCost budgets.
func TestDeterminism(t *testing.T) {
	g := newGen(13)
	for range 300 {
		a, b := g.pair(50)
		for _, o := range []Options{{}, {MaxCost: 200}} {
			r1 := checkDiff(t, a, b, o)
			r2 := checkDiff(t, a, b, o)
			if fmt.Sprint(r1) != fmt.Sprint(r2) {
				t.Fatalf("two runs differ:\n%v\n%v", r1, r2)
			}
		}
	}
}

// diffLines returns a compact rendering of a diff for readability tests:
// one line per hunk, "-" and "+" lines with their content.
func diffLines(t *testing.T, a, b string) string {
	t.Helper()
	r := checkDiff(t, []byte(a), []byte(b), Options{})
	var sb strings.Builder
	for _, h := range r.Hunks {
		fmt.Fprintf(&sb, "@@ %d,%d %d,%d\n", h.Base.Start, h.Base.Len(), h.Target.Start, h.Target.Len())
		writeLines(&sb, "-", h.Old)
		writeLines(&sb, "+", h.New)
	}
	return sb.String()
}

func writeLines(sb *strings.Builder, prefix string, b []byte) {
	t := bytetext.New(b)
	for i := range t.Lines() {
		sb.WriteString(prefix)
		sb.Write(t.Line(i))
	}
}
