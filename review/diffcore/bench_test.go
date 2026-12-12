package diffcore

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// Benchmarks for the targets in section D4 of the design. The inputs are
// synthetic Go-like code: mostly distinct lines, with the braces, blank
// lines and short statements that make real code repetitive.

// codeFile returns n lines of Go-like code.
func codeFile(r *rand.Rand, n int) [][]byte {
	var lines [][]byte
	for f := 0; len(lines) < n; f++ {
		lines = append(lines, fmt.Appendf(nil, "func fn%d(ctx context.Context, x%d int) error {\n", f, r.IntN(100)))
		for range 3 + r.IntN(25) {
			switch r.IntN(6) {
			case 0:
				lines = append(lines, []byte("\tif err != nil {\n"), []byte("\t\treturn err\n"), []byte("\t}\n"))
			case 1:
				lines = append(lines, []byte("\n"))
			default:
				lines = append(lines, fmt.Appendf(nil, "\tv%d := compute(x%d, %d)\n", r.IntN(50), r.IntN(100), r.IntN(1000)))
			}
		}
		lines = append(lines, []byte("\treturn nil\n"), []byte("}\n"), []byte("\n"))
	}
	return lines[:n]
}

// scatter changes k random lines: most are modified in place, some removed,
// some gain a new line after them.
func scatter(r *rand.Rand, lines [][]byte, k int) [][]byte {
	out := make([][]byte, 0, len(lines)+k)
	p := float64(k) / float64(len(lines))
	for _, l := range lines {
		if r.Float64() >= p {
			out = append(out, l)
			continue
		}
		switch r.IntN(10) {
		case 0: // delete
		case 1: // insert after
			out = append(out, l, fmt.Appendf(nil, "\tlog.Printf(\"step %d\")\n", r.IntN(1000)))
		default: // modify
			out = append(out, append(bytes.Clone(bytes.TrimSuffix(l, []byte("\n"))), " // edited\n"...))
		}
	}
	return out
}

func benchDiff(b *testing.B, a, c []byte, o Options) {
	ta, tc := bytetext.New(a), bytetext.New(c)
	b.SetBytes(int64(len(a) + len(c)))
	b.ReportAllocs()
	var r Result
	for b.Loop() {
		var err error
		r, err = Diff(context.Background(), ta, tc, o)
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(r.Hunks)), "hunks")
	if r.Precision == Coarse {
		b.ReportMetric(1, "coarse")
	}
}

func scattered(n, k int) (a, c []byte) {
	r := rand.New(rand.NewPCG(1, uint64(n)))
	lines := codeFile(r, n)
	return bytes.Join(lines, nil), bytes.Join(scatter(r, lines, k), nil)
}

// D4 target: 10k lines, 1k scattered changes, inner edits included: <= 15 ms.
func BenchmarkDiff10kLines1kChanges(b *testing.B) {
	a, c := scattered(10_000, 1_000)
	benchDiff(b, a, c, Options{})
}

// D4 target: 100k lines, 5% changed: <= 120 ms.
func BenchmarkDiff100kLines5Percent(b *testing.B) {
	a, c := scattered(100_000, 5_000)
	benchDiff(b, a, c, Options{})
}

// D4 target: 100k lines, everything changed, many duplicates: bounded by
// the deadline, coarse result in <= 2 s.
func BenchmarkDiff100kAllChangedDeadline(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	var a, c bytes.Buffer
	for range 100_000 {
		fmt.Fprintf(&a, "%c\n", 'a'+r.IntN(4))
		fmt.Fprintf(&c, "%c\n", 'a'+r.IntN(4))
	}
	benchDiff(b, a.Bytes(), c.Bytes(), Options{Deadline: 2 * time.Second})
}

// The same input with a deterministic work budget instead of a deadline.
func BenchmarkDiff100kAllChangedMaxCost(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	var a, c bytes.Buffer
	for range 100_000 {
		fmt.Fprintf(&a, "%c\n", 'a'+r.IntN(4))
		fmt.Fprintf(&c, "%c\n", 'a'+r.IntN(4))
	}
	benchDiff(b, a.Bytes(), c.Bytes(), Options{MaxCost: 50_000_000})
}

func BenchmarkDiff1MLines(b *testing.B) {
	a, c := scattered(1_000_000, 10_000)
	benchDiff(b, a, c, Options{})
}

func BenchmarkDiff10MBLine(b *testing.B) {
	a := bytes.Repeat([]byte("abcdefghij"), 1<<20)
	c := bytes.Clone(a)
	c[len(c)/2] = 'X'
	benchDiff(b, a, c, Options{})
}

// BenchmarkVerify10k isolates the cost of the always-on verification.
func BenchmarkVerify10k(b *testing.B) {
	a, c := scattered(10_000, 1_000)
	ta, tc := bytetext.New(a), bytetext.New(c)
	r, err := Diff(context.Background(), ta, tc, Options{})
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(a) + len(c)))
	for b.Loop() {
		if err := Verify(ta, tc, r); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkNewText10k isolates line indexing.
func BenchmarkNewText10k(b *testing.B) {
	a, _ := scattered(10_000, 0)
	b.SetBytes(int64(len(a)))
	for b.Loop() {
		bytetext.New(a)
	}
}

// The input that made the old gap merge quadratic: 128k lines.
func BenchmarkDiffCascade128k(b *testing.B) {
	a, c := cascade(64000)
	benchDiff(b, a, c, Options{})
}

func BenchmarkDiffCascade128kDeadline50ms(b *testing.B) {
	a, c := cascade(64000)
	benchDiff(b, a, c, Options{Deadline: 50 * time.Millisecond})
}
