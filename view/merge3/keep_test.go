package merge3

import "testing"

// Kept is a fact of the three texts (review 12): a line of ours that holds
// theirs already is never named.
func TestKeptIsAFactOfTheThreeTexts(t *testing.T) {
	for _, c := range []struct {
		base, ours, theirs string
		want               []Lines
	}{
		{"1\n2\n3\n4\n5\n", "1\n2\n3\nM4\n5x\n", "1\n2\n3\n4\n5x\n", nil}, // theirs' line 5 is in ours
		{"1\n2\n3\n", "1\nM2\n3\n", "1\n2x\n3\n", []Lines{{2, 2}}},        // both changed line 2
		{"1\n2\n3\n", "1\nM2\n3\n", "1\n3\n", []Lines{{2, 2}}},            // theirs deleted ours' line
		{"1\n2\n", "1\nx\n", "1\nx\n", nil},                               // ours is theirs
		{"1\n2\n", "1\nM2\n", "1\n2\n", nil},                              // theirs is base
	} {
		got := Kept(c.base, c.ours, c.theirs)
		if len(got) != len(c.want) || len(got) > 0 && got[0] != c.want[0] {
			t.Errorf("Kept(%q, %q, %q) = %v, want %v", c.base, c.ours, c.theirs, got, c.want)
		}
	}
}

// Keep (R40(a)): the person's text wins where the two meet; the agent's
// other lines come in, also inside a change that replaces as many lines
// as it puts in.
func TestKeepPersonWinsWhereTheyMeet(t *testing.T) {
	for _, c := range []struct {
		name, base, ours, theirs, want string
		changed, kept                  int
	}{
		{"apart", "a\nb\nc\nd\n", "A\nb\nc\nd\n", "a\nb\nc\nD\n", "A\nb\nc\nD\n", 1, 0},
		{"same line", "a\nb\nc\n", "a\nmine\nc\n", "a\ntheirs\nc\n", "a\nmine\nc\n", 0, 1},
		{"one hunk, line by line", "a\nb\nc\nd\n", "a\nmine\nc\nd\n", "A\nB\nC\nd\n", "A\nmine\nC\nd\n", 2, 1},
		{"line by line after an insertion of ours", "a\nb\nc\n", "new\na\nmine\nc\n", "a\nB\nC\n", "new\na\nmine\nC\n", 1, 1},
		{"sizes differ: ours kept whole", "a\nb\nc\n", "a\nmine\nc\n", "x\n", "a\nmine\nc\n", 0, 1},
		{"the same change on both sides", "a\nb\n", "a\nB\n", "a\nB\n", "a\nB\n", 0, 0},
	} {
		edits, r := Keep(c.base, c.ours, c.theirs)
		if got := Apply(c.ours, edits); got != c.want || len(r.Changed) != c.changed || len(r.Kept) != c.kept {
			t.Errorf("%s: got %q (changed %v, kept %v), want %q", c.name, got, r.Changed, r.Kept, c.want)
		}
	}
}

// Overwritten (a save's note): a deletion of theirs counts only where ours
// puts lines in at that place; an edit beside it leaves it on disk.
func TestOverwrittenCountsADeletionOnlyWhereOursPutsLinesBack(t *testing.T) {
	for _, c := range []struct {
		base, ours, theirs string
		want               []Lines
	}{
		{"one\ntwo\nthree\nfour\n", "x one\nthree\nmine four\n", "one\nthree\nfour\n", nil}, // edit beside the deletion
		{"one\ntwo\nthree\n", "one\nthree x\n", "one\nthree\n", nil},                        // edit after it
		{"1\n2\n3\n", "1\nM2\n3\n", "1\n3\n", []Lines{{2, 2}}},                              // ours puts a line back
		{"1\n2\n3\n", "1\nM2\n3\n", "1\n2x\n3\n", []Lines{{2, 2}}},                          // both changed line 2
		{"1\n2\n", "1\nx\n", "1\nx\n", nil},                                                 // ours is theirs
	} {
		got := Overwritten(c.base, c.ours, c.theirs)
		if len(got) != len(c.want) || len(got) > 0 && got[0] != c.want[0] {
			t.Errorf("Overwritten(%q, %q, %q) = %v, want %v", c.base, c.ours, c.theirs, got, c.want)
		}
	}
}
