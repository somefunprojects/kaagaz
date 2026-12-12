package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view/composite"
)

// What an excerpt shows around its parts is recorded from the file as the
// review read it, and compared with the buffer: every way of putting a
// line on the screen that is not the review's must be seen, and nothing
// that is not on the screen.
func TestShownHolds(t *testing.T) {
	disk := "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\n"
	at := func(s, needle string) int { return strings.Index(s, needle) }
	// one part: the line l5; a removal point: before l5
	part := [][2]int{{at(disk, "l5"), at(disk, "l6")}}
	point := [][2]int{{at(disk, "l5"), at(disk, "l5")}}
	two := [][2]int{{at(disk, "l3"), at(disk, "l4")}, {at(disk, "l6"), at(disk, "l7")}}

	focuses := func(text string, ranges [][2]int, shift func(off int) int) []composite.Focus {
		var fs []composite.Focus
		for _, r := range ranges {
			fs = append(fs, composite.Focus{Start: shift(r[0]), End: shift(r[1])})
		}
		return fs
	}
	same := func(off int) int { return off }

	cases := []struct {
		name          string
		ranges        [][2]int
		before, after int
		text          string
		shift         func(int) int
		nowB, nowA    int
		want          bool
	}{
		{"as read", part, 2, 2, disk, same, 2, 2, true},
		{"a context line above changed", part, 2, 2, strings.Replace(disk, "l3", "L3", 1), same, 2, 2, false},
		{"a context line below changed", part, 2, 2, strings.Replace(disk, "l7", "L7", 1), same, 2, 2, false},
		{"a line beyond the context changed", part, 2, 2, strings.Replace(disk, "l9", "L9", 1), same, 2, 2, true},
		{"a line beyond the context above changed", part, 2, 2, strings.Replace(disk, "l1", "L1", 1), same, 2, 2, true},
		// drift is a byte check only (note 06 plan §5): other counts (an
		// expand, a shrink, a zoom) show other lines, not other bytes
		{"the bounds moved", part, 2, 2, disk, same, 2, 3, true},
		{"zoomed to the whole file", part, 2, 2, disk, same, composite.Whole, composite.Whole, true},
		{"removal point as read", point, 2, 2, disk, same, 2, 2, true},
		// a line put in at the removal point, the focus staying before it ...
		{"a line at the removal point, after the focus", point, 2, 2, strings.Replace(disk, "l5", "new\nl5", 1), same, 2, 2, false},
		// ... or after it
		{"a line at the removal point, before the focus", point, 2, 2, strings.Replace(disk, "l5", "new\nl5", 1),
			func(off int) int { return off + len("new\n") }, 2, 2, false},
		{"two parts as read", two, 1, 1, disk, same, 1, 1, true},
		{"between two parts changed", two, 1, 1, strings.Replace(disk, "l5", "L5", 1), same, 1, 1, false},
		// fewer lines than the context asks for: the file's start and end are shown
		{"the whole file as read", part, 9, 9, disk, same, 9, 9, true},
		{"a line put in at the file's start, which the excerpt shows", part, 9, 9, "new\n" + disk,
			func(off int) int { return off + len("new\n") }, 9, 9, false},
		{"a line put in at the file's end, which the excerpt shows", part, 9, 9, disk + "new\n", same, 9, 9, false},
		{"a line put in at the file's start, out of the excerpt", part, 2, 2, "new\n" + disk,
			func(off int) int { return off + len("new\n") }, 2, 2, true},
	}
	for _, c := range cases {
		sh := shownOf(disk, c.ranges, c.before, c.after)
		_, _ = c.nowB, c.nowA // the counts now: holds does not look at them
		got := sh.holds(rope.FromString(c.text), focuses(c.text, c.ranges, c.shift))
		if got != c.want {
			t.Errorf("%s: holds = %v, want %v (pre %q post %q mids %q bof %v eof %v)", c.name, got, c.want, sh.pre, sh.post, sh.mids, sh.bof, sh.eof)
		}
	}
}

// A character of several bytes around a part must not make the comparison
// slice inside it.
func TestShownHoldsMultibyte(t *testing.T) {
	disk := "é1\né2\né3\n"
	r := [][2]int{{strings.Index(disk, "é2"), strings.Index(disk, "é3")}}
	sh := shownOf(disk, r, 1, 1)
	now := "x\nyé2\né3\n" // the focus is found one byte into where "é1\n" would have to start
	a := strings.Index(now, "é2")
	if sh.holds(rope.FromString(now), []composite.Focus{{Start: a, End: a + len("é2\n")}}) {
		t.Fatal("other text above the part holds")
	}
}
