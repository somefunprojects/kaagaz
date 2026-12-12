package changeset_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B 3c gap, line ends (regress_test.go TestLineEndingConversion). The
// walk compared the bytes on disk with the blob (R9): a fresh
// core.autocrlf checkout showed one line-end change per converted file.
// git's list asks git, whose clean turns CRLF back to LF: such a checkout
// is clean (front's ruling, review DECISIONS "Line ends": a file git
// converts by line ends only is shown on git's cleaned side). The person
// sees what `git status` and a commit would: nothing. These tests assert
// that ruled shape, and that a line-end change git does see is still shown
// as one.

func gap3cEolClone(t *testing.T) *walkFix {
	t.Helper()
	src := newWalkFix(t)
	src.write(".gitattributes", "*.bat text eol=crlf\n")
	var lines []string
	for i := range 30 {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	src.write("a.txt", strings.Join(lines, "\n")+"\n")
	src.write("run.bat", "echo 1\necho 2\necho 3\n")
	src.commit()
	clone := filepath.Join(t.TempDir(), "clone")
	cmd := testgit.Command(t.TempDir(), "-c", "core.autocrlf=true", "clone", "-q", src.dir, clone)
	cmd.Env = cleanEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone: %v %s", err, out)
	}
	if real, err := filepath.EvalSymlinks(clone); err == nil {
		clone = real
	}
	f := &walkFix{t: t, dir: clone}
	f.git("config", "core.autocrlf", "true")
	if data, _ := os.ReadFile(f.abs("a.txt")); !bytes.Contains(data, []byte("\r\n")) {
		t.Fatal("premise: the checkout did not write CRLF")
	}
	return f
}

// A fresh autocrlf checkout: no rows (the walk's three line-end changes
// were checkout noise git does not see).
func TestZZR117b3cGapEolFreshAutocrlfCheckoutIsClean(t *testing.T) {
	f := gap3cEolClone(t)
	cs := f.load()
	wantRows(t, cs)
	if len(cs.Warnings) != 0 {
		t.Errorf("warnings: %q", cs.Warnings)
	}
}

// An edit under autocrlf: the one edited line is the change, not every
// line's ends; what is held to check the disk against is the disk's bytes.
func TestZZR117b3cGapEolEditUnderAutocrlfIsItsEdit(t *testing.T) {
	f := gap3cEolClone(t)
	data, _ := os.ReadFile(f.abs("a.txt"))
	edited := bytes.Replace(data, []byte("line 7\r\n"), []byte("line SEVEN\r\n"), 1)
	f.write("a.txt", string(edited))
	cs := f.load()
	wantRows(t, cs, "modified a.txt")
	fc := fileAt(cs, "a.txt")
	var kinds []string
	var news []string
	for _, c := range fc.Changes {
		kinds = append(kinds, c.Kind.String())
		for _, h := range c.Hunks {
			news = append(news, string(h.New))
		}
	}
	if len(fc.Changes) != 1 || fc.Changes[0].Kind != changeset.KindHunk || len(news) != 1 || strings.TrimRight(news[0], "\r\n") != "line SEVEN" {
		t.Errorf("changes %v, new lines %q; want one hunk, line SEVEN", kinds, news)
	}
	if sum, ok := cs.TargetSum("a.txt"); !ok || sum != changeset.SumOf(edited) {
		t.Errorf("TargetSum is not the bytes on disk (ok %v)", ok)
	}
	if err := cs.Verify(); err != nil {
		t.Error(err)
	}
}

// A line-end change git sees (no conversion configured: LF in the blob,
// CRLF on disk) is a line-end change, as the walk showed it.
func TestZZR117b3cGapEolCRLFWithoutConversionIsShown(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "one\ntwo\nthree\n")
	f.commit()
	f.write("a.txt", "one\r\ntwo\r\nthree\r\n")
	cs := f.load()
	wantRows(t, cs, "modified a.txt")
	if fc := fileAt(cs, "a.txt"); len(fc.Changes) != 1 || fc.Changes[0].Kind != changeset.KindEOL {
		t.Errorf("changes of a.txt: %s (%d), want one line-end change", details(fc), len(fc.Changes))
	}
}

// Under autocrlf, a blob that holds CRLF itself and a disk file turned to
// LF: git sees the change (its clean leaves LF, the blob has CRLF), and so
// must the review, as a line-end change.
func TestZZR117b3cGapEolCRLFBlobTurnedLFUnderAutocrlfIsShown(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "one\r\ntwo\r\nthree\r\n")
	f.commit()
	f.git("config", "core.autocrlf", "true")
	f.write("a.txt", "one\ntwo\nthree\n")
	cs := f.load()
	wantRows(t, cs, "modified a.txt")
	if fc := fileAt(cs, "a.txt"); len(fc.Changes) != 1 || fc.Changes[0].Kind != changeset.KindEOL {
		t.Errorf("changes of a.txt: %s (%d), want one line-end change", details(fc), len(fc.Changes))
	}
}
