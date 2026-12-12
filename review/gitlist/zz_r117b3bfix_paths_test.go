package gitlist

import (
	"context"
	"crypto/sha1"
	"fmt"
	"strings"
	"testing"
)

// R117 B 3b fix review, open question 1: every git call that takes a path
// takes it as the file's name, whatever its bytes: a leading quote, dash,
// colon, glob or bracket, a newline, a backslash, a tab (APFS refuses non-UTF-8).
var oddNames = []string{`"q`, `"q"`, `-x`, `--y`, `:a`, `:(glob)*`, `*`, `[b]`, "a\nb", `back\slash`, "t\tab", `?`, `x\"`}

func gitBlobID(data string) string {
	return fmt.Sprintf("%x", sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(data), data))))
}

func TestZZR117b3bFixOddPathsHashListConvert(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "plain.txt", "p\n")
	for i, n := range oddNames {
		write(t, dir, n, fmt.Sprintf("odd %d\n", i))
	}
	// decoys the glob/magic forms would match if read as pathspecs
	write(t, dir, "q", "decoy\n")
	write(t, dir, "b", "decoy\n")
	write(t, dir, "a", "decoy\n")
	write(t, dir, "x", "decoy\n")
	commitAll(t, dir)
	for i, n := range oddNames {
		write(t, dir, n, fmt.Sprintf("odd %d changed\n", i))
	}
	l, res := list(t, dir, Options{})
	for _, n := range oddNames {
		if rowOf(res, n) == nil {
			t.Errorf("modified %q: no row", n)
		}
	}
	for _, d := range []string{"q", "b", "a", "x"} {
		if rowOf(res, d) != nil {
			t.Errorf("unchanged decoy %q has a row", d)
		}
	}
	ctx := context.Background()
	ids, err := l.Hash(ctx, append([]string{"plain.txt"}, oddNames...))
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if ids[0] != gitBlobID("p\n") {
		t.Errorf("plain.txt: %q", ids[0])
	}
	for i, n := range oddNames {
		if want := gitBlobID(fmt.Sprintf("odd %d changed\n", i)); ids[i+1] != want {
			t.Errorf("Hash %q = %q, want %q", n, ids[i+1], want)
		}
	}
	conv, _, err := l.Conversions(ctx, oddNames)
	if err != nil {
		t.Fatalf("Conversions: %v", err)
	}
	for i, n := range oddNames {
		if conv[i] {
			t.Errorf("Conversions %q: converts, with no attribute or autocrlf", n)
		}
	}
	head := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	for i, n := range oddNames {
		if strings.Contains(n, "\n") {
			continue // TreeEntry refuses no newline; checked below
		}
		_, typ, oid, err := l.TreeEntry(ctx, head, n)
		if err != nil || typ != "blob" || oid != gitBlobID(fmt.Sprintf("odd %d\n", i)) {
			t.Errorf("TreeEntry %q: %s %s %v", n, typ, oid, err)
		}
	}
	_, typ, oid, err := l.TreeEntry(ctx, head, "a\nb")
	if err != nil || typ != "blob" || oid != gitBlobID(fmt.Sprintf("odd %d\n", 8)) {
		t.Errorf("TreeEntry %q: %s %s %v", "a\nb", typ, oid, err)
	}
}
