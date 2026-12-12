package buffer

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// TestDiffLines checks that the hunks turn a into b, are separated by
// equal lines, and are minimal in lines touched (against an LCS model).
func TestDiffLines(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	words := []string{"a\n", "b\n", "c\n", "d\n", "é\n", "x"}
	gen := func(n int) string {
		var sb strings.Builder
		for range n {
			sb.WriteString(words[r.IntN(len(words)-1)])
		}
		if r.IntN(3) == 0 {
			sb.WriteString("x")
		}
		return sb.String()
	}
	for iter := range 20000 {
		a, b := gen(r.IntN(12)), gen(r.IntN(12))
		hunks, ok := diffLines(a, b)
		if !ok {
			t.Fatalf("iter %d: no diff for small texts", iter)
		}
		var out strings.Builder
		pa := 0
		touched := 0
		for i, h := range hunks {
			if i > 0 && h.a0 <= hunks[i-1].a1 {
				t.Fatalf("iter %d: hunks not separated: %+v", iter, hunks)
			}
			out.WriteString(a[pa:h.a0])
			out.WriteString(b[h.b0:h.b1])
			pa = h.a1
			touched += len(splitLines(a[h.a0:h.a1])) + len(splitLines(b[h.b0:h.b1]))
		}
		out.WriteString(a[pa:])
		if out.String() != b {
			t.Fatalf("iter %d: hunks %+v turn %q into %q, want %q", iter, hunks, a, out.String(), b)
		}
		la, lb := splitLines(a), splitLines(b)
		if want := len(la) + len(lb) - 2*lcs(la, lb); touched != want {
			t.Fatalf("iter %d: %d lines touched, minimum %d (%q -> %q)", iter, touched, want, a, b)
		}
	}
}

func lcs(a, b []string) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp[0][0]
}

func TestDiffLinesLimits(t *testing.T) {
	big := strings.Repeat("a\n", maxRefineLines)
	if _, ok := diffLines(big, big+"b\n"); ok {
		t.Error("diff of too many lines accepted")
	}
	var a, b strings.Builder
	for i := range 2 * maxRefineEdits {
		a.WriteString("a" + string(rune('0'+i%10)) + "\n")
		b.WriteString("b\n")
	}
	if _, ok := diffLines(a.String(), b.String()); ok {
		t.Error("diff of too many edits accepted")
	}
}
