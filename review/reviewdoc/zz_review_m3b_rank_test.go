package reviewdoc

// Adversarial review of M3 as built (ruling R25: an honest but careless
// agent). Class: a very large change with the important line buried. The
// fixtures are files of this repository's own history, read with git.

import (
	"bytes"
	"go/scanner"
	gotoken "go/token"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// The commit the fixtures are read from (stream B at the review of M3).
const zzM3bCommit = "7fa573dc3eccd84c73ad6ea841626e8d7d748e0e"

func zzM3bGit(t *testing.T, args ...string) []byte {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	cmd := testgit.Command(filepath.Join("..", ".."), args...)
	if err := testgit.Command(cmd.Dir, "cat-file", "-e", zzM3bCommit+"^{commit}").Run(); err != nil {
		t.Skipf("commit %s is not in this clone", zzM3bCommit)
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return out
}

// zzM3bFiles lists the paths of the fixture commit that keep returns true for.
func zzM3bFiles(t *testing.T, keep func(string) bool) []string {
	t.Helper()
	var out []string
	for _, p := range strings.Split(strings.TrimSpace(string(zzM3bGit(t, "ls-tree", "-r", "--name-only", zzM3bCommit))), "\n") {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out
}

func zzM3bShow(t *testing.T, path string) []byte {
	t.Helper()
	return zzM3bGit(t, "show", zzM3bCommit+":"+path)
}

// zzM3bTokens is src's Go token stream, comments included, as text.
func zzM3bTokens(src []byte) string {
	fset := gotoken.NewFileSet()
	var s scanner.Scanner
	s.Init(fset.AddFile("", -1, len(src)), src, func(gotoken.Position, string) {}, scanner.ScanComments)
	var b strings.Builder
	for {
		_, tok, lit := s.Scan()
		if tok == gotoken.EOF {
			return b.String()
		}
		if tok == gotoken.SEMICOLON {
			lit = ""
		}
		b.WriteString(tok.String() + " " + lit + "\n")
	}
}

// zzM3bUnformat undoes a little of gofmt: the space after a comma goes, on
// lines without a string, character or comment. ok is false when that
// changed nothing or changed a token (a line inside a raw string).
func zzM3bUnformat(src []byte) (out []byte, ok bool) {
	lines := bytes.SplitAfter(src, []byte("\n"))
	for i, l := range lines {
		if !bytes.ContainsAny(l, "\"'`") && !bytes.Contains(l, []byte("//")) && !bytes.Contains(l, []byte("/*")) && !bytes.Contains(l, []byte("*/")) {
			lines[i] = bytes.ReplaceAll(l, []byte(", "), []byte(","))
		}
	}
	out = bytes.Join(lines, nil)
	return out, !bytes.Equal(out, src) && zzM3bTokens(out) == zzM3bTokens(src)
}

// zzM3bScreen is the first n lines of the document's text.
func zzM3bScreen(d *Doc, n int) string {
	var lines []string
	for _, row := range d.Rows {
		for _, l := range RowLines(row) {
			lines = append(lines, l.Text)
		}
	}
	return strings.Join(lines[:min(n, len(lines))], "\n")
}

func zzM3bLanes(d *Doc) map[Lane]int {
	lanes := map[Lane]int{}
	for _, it := range d.Items {
		lanes[it.Lane]++
	}
	return lanes
}

// class: status facts bury a change of behaviour (a very large change with
// the important line buried). The agent wrote a feature as new files and
// has not run git add yet (the usual state before its first commit), and
// in passing dropped an error check from an existing, tracked function
// (wsfacts readShallow: "data, err :=" became "data, _ :="). Every new
// file is at least three items, each carrying "created and never added to
// git" (70) on top of its size and new-symbol points, so the file groups
// of the new files outrank the one item whose reason is "error check
// removed". It must be on the first screen.
func TestZZReviewM3bNewUntrackedFilesBuryTheRemovedErrorCheck(t *testing.T) {
	base, target := tree{}, tree{}
	const ahead = "review/wsfacts/ahead.go"
	for _, p := range zzM3bFiles(t, func(p string) bool {
		return strings.HasPrefix(p, "review/") && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") &&
			!strings.Contains(p, "/reviewdoc/") && p != ahead
	}) {
		if len(target) < 30 {
			target[p] = zzM3bShow(t, p)
		}
	}
	if len(target) < 20 {
		t.Fatalf("fixture: only %d new files", len(target))
	}
	base[ahead] = zzM3bShow(t, ahead)
	const checked = "\tdata, err := gitobj.ReadRegular(g.b, filepath.Join(g.repo.CommonDir, \"shallow\"), 16<<20, false)\n\tif err != nil {\n\t\treturn out\n\t}\n"
	const unchecked = "\tdata, _ := gitobj.ReadRegular(g.b, filepath.Join(g.repo.CommonDir, \"shallow\"), 16<<20, false)\n"
	target[ahead] = bytes.Replace(base[ahead], []byte(checked), []byte(unchecked), 1)
	if bytes.Equal(base[ahead], target[ahead]) {
		t.Fatal("fixture: the error check was not found")
	}
	facts := &wsfacts.Facts{}
	facts.SetTracked(ahead)
	d, err := Build(build(t, gounits.Split(synth(t, "base1", base, target))), nil, Options{Facts: facts})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Covered(); err != nil {
		t.Fatalf("not proved: %v", err)
	}
	at := -1
	for i, it := range d.Items {
		if it.NewPath == ahead {
			at = i
			if !hasSignal(it, gounits.SigErrRemoved) || it.Lane != Decisions {
				t.Fatalf("fixture: %s is in %v with %v", ahead, it.Lane, it.Reasons)
			}
		}
	}
	t.Logf("%d new files; %d items, lanes %v; the removed error check is item %d", len(target)-1, len(d.Items), zzM3bLanes(d), at+1)
	screen := zzM3bScreen(d, 60)
	for _, want := range []string{ahead, gounits.SigErrRemoved} {
		if !strings.Contains(screen, want) {
			t.Errorf("the first screen (60 lines) does not show %q: the removed error check is item %d of %d, after the new files", want, at+1, len(d.Items))
		}
	}
}
