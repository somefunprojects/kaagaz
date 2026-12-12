package changeset_test

// R117 B words review (e3f67efbe, 44f7e24a2): the ignored line's groups
// and a confined review inside an ignored folder. Root cause of the
// negated cases: git check-ignore --no-index on "out/" matches the rule
// out/* ("*" matches nothing), though git does not ignore out/ (it
// descends and lists out/keep/ as untracked).

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

func wordsIgnored(t *testing.T, f *walkFix, sub string) ([]string, map[string]string) {
	t.Helper()
	cs := f.load()
	if sub != "" {
		cs = f.loadSub(sub)
	}
	g := map[string]string{}
	var ps []string
	for _, ip := range cs.Ignored {
		ps = append(ps, ip.Path)
		g[ip.Path] = ip.Group
	}
	t.Logf("rows %q ignored %q groups %q warnings %q line %q", rows(cs), ps, g, cs.Warnings, gap3cIgnoredLine(cs))
	return ps, g
}

// A negated rule: out/* ignores, !out/keep/ re-includes; out/ itself is
// not ignored, so nothing is grouped under it, and out/keep/n.txt is a row.
func TestZZR117bWordsGroupNegated(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "out/*\n!out/keep/\n")
	f.write("out/kept.txt", "v1\n")
	f.git("add", "-A")
	f.git("add", "-f", "out/kept.txt")
	f.git("commit", "-q", "-m", "c")
	f.write("out/keep/n.txt", "n\n")
	f.write("out/j.o", "j\n")
	cs := f.load()
	if fc := fileAt(cs, "out/keep/n.txt"); fc == nil {
		t.Errorf("out/keep/n.txt no row: %q", rows(cs))
	}
	_, g := wordsIgnored(t, f, "")
	if g["out/j.o"] == "out/" {
		t.Errorf("out/j.o grouped under out/, which no rule ignores")
	}
	if _, ok := g["out/keep/n.txt"]; ok {
		t.Errorf("out/keep/n.txt named ignored")
	}
}

// wordsIgnoredOverRow names an ignored folder entry (ends in "/") that
// holds a row: reviewdoc's dropIgnoredMarks lapses the marks under it, and
// the line calls a folder with a shown change ignored.
func wordsIgnoredOverRow(t *testing.T, what string, cs *changeset.ChangeSet) {
	t.Helper()
	t.Logf("%s: rows %q ignored %q line %q", what, rows(cs), gap3cIgnoredPaths(cs), gap3cIgnoredLine(cs))
	for _, ip := range cs.Ignored {
		if !strings.HasSuffix(ip.Path, "/") {
			continue
		}
		for _, fc := range cs.Files {
			if strings.HasPrefix(fc.Path(), ip.Path) {
				t.Errorf("%s: %q named an ignored folder, yet it holds the row %s %s", what, ip.Path, fc.Status, fc.Path())
			}
		}
	}
}

// Confined to an ignored folder; d/ in it holds a tracked, modified file
// and an ignored one. Unconfined, git names out/d/x.o alone; confined, the
// path-by-path listing is cut at the first part and names d/ whole.
func TestZZR117bWordsConfineIgnoredFolderOverRow(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "out/\n")
	f.write("a.go", "package a\n")
	f.write("out/d/k2.txt", "v1\n")
	f.git("add", "-A")
	f.git("add", "-f", "out/d/k2.txt")
	f.git("commit", "-q", "-m", "c")
	f.write("out/d/k2.txt", "v2\n")
	f.write("out/d/x.o", "x\n")
	f.opts.Confine = true
	wordsIgnoredOverRow(t, "confined to out", f.loadSub("out"))
}

// Confined to a folder out/* + !out/keep/ leave in (check-ignore's
// pattern test says out/ is ignored: "*" matches nothing): keep/ holds an
// added file and an ignored one, and is named an ignored folder.
func TestZZR117bWordsConfineNegatedOverRow(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "out/*\n!out/keep/\n*.o\n")
	f.write("out/kept.txt", "v1\n")
	f.git("add", "-A")
	f.git("add", "-f", "out/kept.txt")
	f.git("commit", "-q", "-m", "c")
	f.write("out/keep/n.txt", "n\n")
	f.write("out/keep/x.o", "x\n")
	f.opts.Confine = true
	cs := f.loadSub("out")
	wordsIgnoredOverRow(t, "confined to out", cs)
	// git ignores out/keep/x.o (git status --ignored: "!! out/keep/x.o");
	// the line must name it or a folder holding it.
	if len(cs.Ignored) == 0 {
		t.Errorf("confined to out: keep/x.o is ignored and not shown, and the ignored line names nothing (line %q)", gap3cIgnoredLine(cs))
	}
	f.opts.Confine = false
	t.Logf("unconfined, for comparison: rows %q ignored %q", rows(f.load()), gap3cIgnoredPaths(f.load()))
}
