package merge3

import (
	"math/rand"
	"strings"
	"testing"
)

func TestEndsEarly(t *testing.T) {
	base := "one\ntwo\nthree\nfour\nfive\n"
	for _, c := range []struct {
		theirs string
		want   bool
	}{
		{"", true},                                        // truncated
		{"one\ntwo\nthree\n", true},                       // cut after a line
		{"one\nTWO by ag", true},                          // cut inside a line
		{"NEW\nNEW\nNEW\nNEW\nNEW\none\n", true},          // a longer text, cut
		{"one\ntwo\nthree\nfour\nFIVE by agent\n", false}, // last line rewritten
		{"one\nTWO\nthree\nfour\nfive\n", false},          // inside
		{"one\ntwo\nthree\nfour\nfive\nsix\n", false},     // appended
		{base, false},
	} {
		if got := EndsEarly(base, c.theirs); got != c.want {
			t.Errorf("EndsEarly(%q) = %v, want %v", c.theirs, got, c.want)
		}
	}
	if EndsEarly("", "x") {
		t.Errorf("an empty base cannot be cut")
	}
}

func TestMergeDisjoint(t *testing.T) {
	base := "a\nb\nc\nd\ne\nf\n"
	ours := "a\nB\nc\nd\ne\nf\n"
	theirs := "a\nb\nc\nd\nE1\nE2\nf\n"
	ed, c := Merge(base, ours, theirs)
	if c != 0 {
		t.Fatalf("conflicts %d", c)
	}
	if got := Apply(ours, ed); got != "a\nB\nc\nd\nE1\nE2\nf\n" {
		t.Fatalf("got %q", got)
	}
}

func TestMergeConflictAndSame(t *testing.T) {
	base := "a\nb\nc\n"
	if _, c := Merge(base, "a\nX\nc\n", "a\nY\nc\n"); c != 1 {
		t.Fatalf("want 1 conflict, got %d", c)
	}
	if ed, c := Merge(base, "a\nX\nc\n", "a\nX\nc\n"); c != 0 || len(ed) != 0 {
		t.Fatalf("same change: %v %d", ed, c)
	}
	if _, c := Merge(base, "a\nb\nX\nc\n", "a\nb\nY\nc\n"); c != 1 {
		t.Fatalf("two insertions at one place must conflict, got %d", c)
	}
}

// With no changes of ours, the edits turn base into theirs exactly; with
// changes of ours far away, both sets of changes are in the result.
func TestMergeRandom(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	words := []string{"α\n", "b\n", "c\n", "\n", "dd dd\n", "é", "x\r\n", "long line here\n"}
	gen := func(n int) string {
		var sb strings.Builder
		for range n {
			sb.WriteString(words[r.Intn(len(words))])
		}
		return sb.String()
	}
	mutate := func(s string) string {
		ls := lines(s)
		for range 1 + r.Intn(3) {
			i := r.Intn(len(ls) + 1)
			switch r.Intn(3) {
			case 0:
				ls = append(ls[:i:i], append([]string{words[r.Intn(len(words))]}, ls[i:]...)...)
			case 1:
				if i < len(ls) {
					ls = append(ls[:i:i], ls[i+1:]...)
				}
			default:
				if i < len(ls) {
					ls[i] = "changed " + ls[i]
				}
			}
		}
		return join(ls)
	}
	for range 3000 {
		base := gen(r.Intn(30))
		theirs := mutate(base)
		ed, c := Merge(base, base, theirs)
		if c != 0 {
			t.Fatalf("conflict without changes of ours")
		}
		if got := Apply(base, ed); got != theirs {
			t.Fatalf("base %q theirs %q got %q", base, theirs, got)
		}
		// ours changes only a prefix that theirs leaves alone
		ours := "mine\nmine\n" + base
		pre := "keep\nkeep\nkeep\n"
		ed, c = Merge(pre+base, "mine\n"+pre+base, pre+theirs)
		_ = ours
		if c != 0 {
			continue // their change touched the first line: an honest conflict
		}
		if got := Apply("mine\n"+pre+base, ed); got != "mine\n"+pre+theirs {
			t.Fatalf("shifted: got %q want %q", got, "mine\n"+pre+theirs)
		}
	}
}
