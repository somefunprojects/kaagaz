package gitlist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// b5: reconcileAttrBinary re-counts every row that has any `diff`
// attribute with attr.tree=<empty tree>, which also drops text/eol/filter
// attributes. A CRLF file with `text eol=crlf` (stored LF) then counts
// every line as changed; the same file without `diff` counts the one
// line that changed. Common in C#/Windows repos (`*.cs text eol=crlf diff=csharp`).
func TestZZB5AttrDiffKeepsEOLCounts(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, ".gitattributes", "a.txt text eol=crlf diff\nb.txt text eol=crlf\n")
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, "line")
	}
	body := strings.Join(lines, "\r\n") + "\r\n"
	write(t, dir, "a.txt", body)
	write(t, dir, "b.txt", body)
	commitAll(t, dir)
	lines[4] = "changed"
	body = strings.Join(lines, "\r\n") + "\r\n"
	write(t, dir, "a.txt", body)
	write(t, dir, "b.txt", body)

	_, res := list(t, dir, Options{})
	b := rowOf(res, "b.txt")
	if b == nil || b.Added != 1 || b.Deleted != 1 {
		t.Fatalf("premise: b.txt (no diff attribute) row=%+v, want +1 -1", b)
	}
	if a := rowOf(res, "a.txt"); a == nil || a.Binary || a.Added != 1 || a.Deleted != 1 {
		t.Errorf("a.txt (same bytes, plus `diff`): row=%+v, want +1 -1 like b.txt", a)
	}
}

// b5: a text file marked -diff in .git/info/attributes (which attr.tree
// does not override): the sample turns Binary off but the counts stay at
// git's binary "-\t-" (0/0), so a changed file shows +0 -0.
func TestZZB5InfoAttributesTextCounts(t *testing.T) {
	dir := newRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".git", "info", "attributes"), []byte("t.txt -diff\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "t.txt", "one\ntwo\nthree\n")
	commitAll(t, dir)
	write(t, dir, "t.txt", "one\ntwo changed\nthree\n")
	_, res := list(t, dir, Options{})
	if r := rowOf(res, "t.txt"); r == nil || r.Binary || !r.Counted || r.Added != 1 || r.Deleted != 1 {
		t.Errorf("t.txt (text, info/attributes -diff, one line changed): row=%+v, want non-binary +1 -1", r)
	}
}

// b5: git decides binary on the cleaned bytes (after working-tree-encoding),
// the review on the raw file. A UTF-16LE file with
// working-tree-encoding=UTF-16LE has NULs in its first raw bytes: binary by
// the one predicate (the review's now side), yet the list counts it as text.
// reconcileAttrBinary only looks at rows with a `diff` attribute.
func TestZZB5WorkingTreeEncodingRawNUL(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, ".gitattributes", "u.txt working-tree-encoding=UTF-16LE\n")
	enc := func(s string) string {
		var out []byte
		for _, u := range utf16.Encode([]rune(s)) {
			out = append(out, byte(u), byte(u>>8))
		}
		return string(out)
	}
	write(t, dir, "u.txt", enc("one\ntwo\nthree\n"))
	commitAll(t, dir)
	write(t, dir, "u.txt", enc("one\ntwo changed\nthree\n"))
	raw, err := os.ReadFile(filepath.Join(dir, "u.txt"))
	if err != nil || !isBinary(raw) {
		t.Fatalf("premise: the raw working file has a NUL in its first 8000 bytes (err=%v)", err)
	}
	_, res := list(t, dir, Options{})
	if r := rowOf(res, "u.txt"); r == nil || !r.Binary {
		t.Errorf("u.txt (raw UTF-16LE, NUL at byte 1): row=%+v, want Binary like the review's now side", r)
	}
}
