package gitlist

import "testing"

// b4: the ruling (2026-12-05) says binary is a NUL in the first 8000 raw
// bytes, one predicate everywhere, and the review (changeset) ignores
// .gitattributes. The git list's "binary" cell is git's numstat, which
// honours attributes: a plain text file marked -diff is "binary" in the
// git list and diffed by line in the review; a NUL file marked diff is
// counted by line in the list and one "binary" row in the review.
func TestZZB4GitListBinaryIgnoresAttributes(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, ".gitattributes", "notes.txt -diff\nblob.dat diff\n")
	write(t, dir, "notes.txt", "one\ntwo\n")
	write(t, dir, "blob.dat", "a\x00b\nc\n")
	commitAll(t, dir)
	write(t, dir, "notes.txt", "one\ntwo changed\n")
	write(t, dir, "blob.dat", "a\x00b\nc changed\n")
	_, res := list(t, dir, Options{})
	if r := rowOf(res, "notes.txt"); r == nil || r.Binary {
		t.Errorf("notes.txt (text, no NUL; -diff attribute): row %+v says binary; the review diffs it by line", r)
	}
	if r := rowOf(res, "blob.dat"); r == nil || !r.Binary {
		t.Errorf("blob.dat (NUL at byte 1; diff attribute): row %+v is counted by line; the review shows one binary row", r)
	}
}
