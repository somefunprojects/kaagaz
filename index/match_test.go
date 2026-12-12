package index

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// findAll is the reference: regexp's FindAllIndex, zero-width matches dropped.
func findAll(re *regexp.Regexp, src []byte) [][2]int {
	var out [][2]int
	for _, m := range re.FindAllIndex(src, -1) {
		if m[1] > m[0] {
			out = append(out, [2]int{m[0], m[1]})
		}
	}
	return out
}

func stream(m matcher, src []byte) [][2]int {
	var out [][2]int
	m(src, func(a, b int) bool { out = append(out, [2]int{a, b}); return true })
	return out
}

func same(a, b [][2]int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestMatchersEqualFindAll: the streaming matchers (fold literal, regexp
// from an offset with and without look-back assertions) find exactly
// FindAllIndex's non-empty matches, over random inputs rich in case pairs,
// fold orbits (k K U+212A, s S U+017F), word and line boundaries and
// invalid UTF-8.
func TestMatchersEqualFindAll(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	alpha := []string{"a", "A", "b", "k", "K", "K", "s", "S", "ſ", "é", "É", " ", "\n", "_", "\xff", "\xe2\x82", "�", "ab", "AB"}
	gen := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(alpha[rng.Intn(len(alpha))])
		}
		return b.String()
	}
	regexps := []string{`a`, `ab`, `\bab`, `^a`, `a$`, `\Ba`, `^`, `\b`, `a*`, `a*?`, `(?:a|ab)`, `k+`, `s.`, `^$`, `\Aa`, `b\b`, `[^a]+`, `é|\bk`}
	for iter := 0; iter < 3000; iter++ {
		src := []byte(gen(rng.Intn(40)))
		ic := rng.Intn(2) == 0
		// Literal ignoring case.
		lit := gen(1 + rng.Intn(3))
		if strings.ContainsRune(lit, '\xff') || !utf8Valid(lit) {
			lit = "k"
		}
		ref := regexp.MustCompile("(?m)(?i)" + regexp.QuoteMeta(lit))
		if got, want := stream(newFoldMatcher(lit).match, src), findAll(ref, src); !same(got, want) {
			t.Fatalf("fold %q in %q: %v, want %v", lit, src, got, want)
		}
		// Regular expressions.
		p := regexps[rng.Intn(len(regexps))]
		m, err := regexpMatcher(p, ic)
		if err != nil {
			t.Fatal(err)
		}
		pre := "(?m)"
		if ic {
			pre = "(?m)(?i)"
		}
		if got, want := stream(m, src), findAll(regexp.MustCompile(pre+p), src); !same(got, want) {
			t.Fatalf("regexp %q ic=%v in %q: %v, want %v", p, ic, src, got, want)
		}
	}
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "") == s }
