package changeset

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These tests pin the rule that a path is stable only on evidence that
// nothing wrote it between its first read and its recheck, never on equal
// content (R22.5, DECISIONS "Stable means not written"). Each one writes a
// path and writes it back to the bytes the walk read (an ABA), at a seam of
// the walk, so that a check by content alone would call it stable.

// writeBack writes mid to full and then final, and fails unless the file's
// change time moved: the ABA is real, only the content is the same.
func writeBack(t *testing.T, full, mid, final string) {
	t.Helper()
	before := lstatOf(full)
	if err := os.WriteFile(full, []byte(mid), 0o644); err != nil {
		t.Error(err)
	}
	if err := os.WriteFile(full, []byte(final), 0o644); err != nil {
		t.Error(err)
	}
	if after := lstatOf(full); after.ctime == before.ctime && after.mtime == before.mtime {
		t.Error("the file's times did not move: no ABA was made")
	}
}

// scanAtom returns the detail of the "changed during scan" atom at p, or "".
func scanAtom(cs *ChangeSet, p string) string {
	f := file(cs, p)
	if f == nil {
		return ""
	}
	for _, c := range f.Changes {
		if strings.Contains(c.Detail, "changed during scan") {
			return c.Detail
		}
	}
	return ""
}

// TestABADuringTheRead: the file is written and written back between the
// fstat of the open descriptor and the read. The read alone must see it
// (the fstat after the read differs), not only the recheck.
func TestABADuringTheRead(t *testing.T) {
	r := newRepoT(t)
	r.write("f.txt", "0\n")
	r.commit()
	full := filepath.Join(r.dir, "f.txt")
	r.write("f.txt", "")
	testHookAfterOpen = func(p string) {
		if p == full {
			writeBack(t, full, "15\n", "")
		}
	}
	t.Cleanup(func() { testHookAfterOpen = nil })
	cs := r.load("HEAD")
	if d := scanAtom(cs, "f.txt"); !cs.Torn || !strings.Contains(d, "written while it was read") {
		t.Fatalf("a file written during its read was not caught by the read: %q\n%s", d, dump(cs))
	}
}

// TestWriterStalledAfterTruncate is the state TestConcurrentWriter once saw,
// made deterministic: the writer of version 2 has written f00..f06 and
// truncated f07, and stalls there for the whole load. The tree really holds
// f07 empty; the load is not torn and shows exactly that state.
func TestWriterStalledAfterTruncate(t *testing.T) {
	r := newRepoT(t)
	const n = 100
	name := func(i int) string { return fmt.Sprintf("f%02d.txt", i) }
	for i := range n {
		r.write(name(i), "0\n")
	}
	r.commit()
	want := make([]int, n)
	for i := range n {
		r.write(name(i), "1\n")
		want[i] = 1
	}
	for i := range 7 {
		r.write(name(i), "2\n")
		want[i] = 2
	}
	f, err := os.OpenFile(filepath.Join(r.dir, name(7)), os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() // the stalled writer: truncated, not yet written
	want[7] = writerEmpty
	cs := r.load("HEAD")
	if cs.Torn {
		t.Fatalf("a load with the writer stalled is torn:\n%s", dump(cs))
	}
	if got := writerVersions(cs, n, name); !slices.Equal(got, want) || !writerStateExisted(got) {
		t.Fatalf("the load shows %v, the tree holds %v", got, want)
	}
}

// TestWriterStateOracle: the oracle accepts the states the writer passes
// through and nothing else.
func TestWriterStateOracle(t *testing.T) {
	E := writerEmpty
	for _, c := range []struct {
		vs []int
		ok bool
	}{
		{[]int{3, 3, 3, 3}, true},
		{[]int{3, 3, 2, 2}, true},
		{[]int{3, 3, E, 2}, true},
		{[]int{E, 2, 2, 2}, true},
		{[]int{3, 3, 3, E}, true},
		{[]int{1, 1, E, 0}, true},
		{[]int{2, 3, 3, 3}, false},
		{[]int{3, 2, 2, 1}, false},
		{[]int{3, 3, E, 3}, false},
		{[]int{3, 2, E, 2}, false},
		{[]int{3, E, 2, 1}, false},
		{[]int{3, E, E, 2}, false},
		{[]int{E, 3, 2, 2}, false},
		{[]int{3, 3, 2, E}, false},
	} {
		if writerStateExisted(c.vs) != c.ok {
			t.Errorf("%v: got %v, want %v", c.vs, !c.ok, c.ok)
		}
	}
}
