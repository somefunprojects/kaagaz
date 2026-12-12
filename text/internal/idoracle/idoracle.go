// Package idoracle is a test oracle for merging two changes to one text,
// independent of package change: every rune of the texts it is used on is
// unique, so the merged text says by itself which change each rune came
// from and where it sat.
package idoracle

import (
	"fmt"
	"slices"
	"unicode"
)

// Edit replaces runes [Start, End) of the base text with Text. Offsets
// are rune indexes.
type Edit struct {
	Start, End int
	Text       string
}

// Conflicts reports whether two edits of one text conflict by the rule of
// the design (§4.9): they delete a common rune, or one inserts strictly
// inside the range the other deletes.
func Conflicts(a, b Edit) bool {
	inside := func(ins, del Edit) bool {
		return ins.Start == ins.End && del.Start < ins.Start && ins.Start < del.End
	}
	return max(a.Start, b.Start) < min(a.End, b.End) || inside(a, b) || inside(b, a)
}

// Check verifies that merged is a correct merge of l (made first) and x
// (made against the same base, applied after): every rune of base not
// deleted by either survives, nothing deleted survives, both inserted
// texts appear whole, and everything is where it belongs. A rune from base
// at index i goes before x's text if i < x.Start and after it if i >=
// x.End; l's text goes before x's if l's range ends at or before x's
// start, and after it if it starts at or after x's end; when both are
// insertions at one point, l's goes first. The same holds against l's
// text. Edits must not conflict.
func Check(base string, l, x Edit, merged string) error {
	br, mr := []rune(base), []rune(merged)
	pos := make(map[rune]int, len(mr))
	for i, c := range mr {
		if _, dup := pos[c]; dup {
			return fmt.Errorf("rune %q appears twice in %q", c, merged)
		}
		pos[c] = i
	}
	deleted := func(i int) bool { return l.Start <= i && i < l.End || x.Start <= i && i < x.End }
	var want []rune
	for i, c := range br {
		if !deleted(i) {
			want = append(want, c)
		}
	}
	want = append(want, []rune(l.Text)...)
	want = append(want, []rune(x.Text)...)
	if len(want) != len(mr) {
		return fmt.Errorf("merged %q has %d runes, want %d", merged, len(mr), len(want))
	}
	for _, c := range want {
		if _, ok := pos[c]; !ok {
			return fmt.Errorf("rune %q missing from %q", c, merged)
		}
	}
	// Order: base runes keep their order; each text is contiguous and sits
	// between the right base runes, and the two texts are in the right
	// order.
	prev := -1
	for i, c := range br {
		if deleted(i) {
			continue
		}
		if pos[c] < prev {
			return fmt.Errorf("base runes reordered in %q", merged)
		}
		prev = pos[c]
	}
	place := func(e Edit, name string) error {
		t := []rune(e.Text)
		if len(t) == 0 {
			return nil
		}
		first := pos[t[0]]
		for k, c := range t {
			if pos[c] != first+k {
				return fmt.Errorf("%s's text %q split in %q", name, e.Text, merged)
			}
		}
		for i, c := range br {
			if deleted(i) {
				continue
			}
			if i < e.Start && pos[c] > first || i >= e.End && pos[c] < first {
				return fmt.Errorf("%s's text %q misplaced relative to %q in %q", name, e.Text, c, merged)
			}
		}
		return nil
	}
	if err := place(l, "l"); err != nil {
		return err
	}
	if err := place(x, "x"); err != nil {
		return err
	}
	if l.Text != "" && x.Text != "" {
		lp, xp := pos[[]rune(l.Text)[0]], pos[[]rune(x.Text)[0]]
		lFirst := l.End <= x.Start
		xFirst := x.End <= l.Start && !(l.Start == l.End && x.Start == x.End)
		switch {
		case lFirst && lp > xp:
			return fmt.Errorf("l's text %q should precede x's %q in %q", l.Text, x.Text, merged)
		case xFirst && xp > lp:
			return fmt.Errorf("x's text %q should precede l's %q in %q", x.Text, l.Text, merged)
		}
	}
	return nil
}

// Ranges returns every edit range [s, e) of a text of n runes.
func Ranges(n int) [][2]int {
	var out [][2]int
	for s := 0; s <= n; s++ {
		for e := s; e <= n; e++ {
			out = append(out, [2]int{s, e})
		}
	}
	return out
}

// ByteOffset returns the byte offset of rune index i in s.
func ByteOffset(s string, i int) int { return len(string([]rune(s)[:i])) }

// Apply applies e to s.
func Apply(s string, e Edit) string {
	r := []rune(s)
	return string(slices.Concat(r[:e.Start], []rune(e.Text), r[e.End:]))
}

// RestatedConflicts reports whether l conflicts with an edit whose stated
// range is stated and whose actual change (after trimming what it
// restates unchanged) is core: by Conflicts on the core, or because l lies
// within the stated range or touches it and lies in one word of base with
// the core: every seam from the one to the other is between two word
// runes (letters, digits, marks, '_'), so that the merge would put both
// edits inside one word, whether or not they touch.
func RestatedConflicts(base string, l, stated, core Edit) bool {
	if Conflicts(l, core) {
		return true
	}
	if stated.Start == core.Start && stated.End == core.End {
		return false
	}
	if l.End < stated.Start || l.Start > stated.End {
		return false
	}
	lo, hi := l.End, core.Start
	if l.End > core.Start {
		lo, hi = core.End, l.Start
	}
	r := []rune(base)
	word := func(c rune) bool { return c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c) || unicode.IsMark(c) }
	for p := lo; p <= hi; p++ {
		if p <= 0 || p >= len(r) || !word(r[p-1]) || !word(r[p]) {
			return false
		}
	}
	return true
}
