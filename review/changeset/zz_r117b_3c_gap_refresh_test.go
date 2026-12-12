package changeset_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// R117 B 3c gaps, Refresh: R103's promise (refresh.go: "the result is what
// Load would return if, since cs was loaded, only the named paths had
// changed on disk") through the production path, as refresh_test.go's
// TestRefreshEqualsColdLoad, TestRefreshAlsoReadsTheOpenFiles and
// zz_ss_refresh_test.go's TestSSRefreshChainedAndTransitions hold it for
// the walk, in what a person reads (rows, labels, details, warnings,
// ignored).

// gap3cSeen is what a person can see of cs: its rows, each row's labels,
// details and change count, the warnings and the ignored paths.
func gap3cSeen(cs *changeset.ChangeSet) string {
	var b strings.Builder
	for _, fc := range cs.Files {
		b.WriteString(row(fc))
		b.WriteString(" labels=" + strings.Join(fc.Labels, ","))
		b.WriteString(" changes=" + strings.Repeat("|", len(fc.Changes)))
		b.WriteString(" details=" + details(fc) + "\n")
	}
	b.WriteString("warnings=" + strings.Join(cs.Warnings, ";") + "\n")
	for _, ip := range cs.Ignored {
		b.WriteString("ignored=" + ip.Path + " group=" + ip.Group + "\n")
	}
	if cs.LocalRulesChanged {
		b.WriteString("local rules changed\n")
	}
	return b.String()
}

// gap3cRefreshEqualsCold refreshes prev with paths (also: the open files)
// and compares it with a cold load: what a person sees (gap3cSeen) and
// what Moved says must agree.
func gap3cRefreshEqualsCold(t *testing.T, f *walkFix, prev *changeset.ChangeSet, memo *gitobj.Memo, what string, also []string, paths ...string) *changeset.ChangeSet {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	got, err := prev.Refresh(ctx, paths, also, memo)
	if err != nil {
		t.Fatalf("%s: refresh: %v", what, err)
	}
	cold := f.load()
	if gs, cs := gap3cSeen(got), gap3cSeen(cold); gs != cs {
		t.Errorf("%s: A PERSON SEES A DIFFERENCE:\nrefresh:\n%scold:\n%s", what, gs, cs)
	}
	if mg, mc := f.moved(got), f.moved(cold); mg != mc {
		t.Errorf("%s: Moved says %q of the refresh, %q of a cold load", what, mg, mc)
	}
	return got
}

// TestZZR117b3cGapRefreshEqualsColdLoad: TestRefreshEqualsColdLoad's
// steps, as a person sees them: passes.
func TestZZR117b3cGapRefreshEqualsColdLoad(t *testing.T) { gap3cEqualsColdSteps(t) }

func gap3cEqualsColdSteps(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.go", "package a\n\nfunc A() int { return 1 }\n")
	f.write("b.go", "package a\n\nfunc B() int { return 2 }\n")
	f.write("d/c.txt", "sea\n")
	f.write("empty.txt", "")
	f.write(".gitignore", "*.log\n")
	f.write("big.bin", strings.Repeat("x", 3000))
	f.commit()
	f.write("a.go", "package a\n\nfunc A() int { return 10 }\n")
	f.write("new.go", "package a\n")
	f.write("skip.log", "ignored\n")
	memo := gitobj.NewMemo()
	f.opts.Memo = memo
	cs := f.load()

	f.write("a.go", "package a\n\nfunc A() int { return 100 }\n")
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "a changed file saved again", nil, "a.go")
	f.write("b.go", "package a\n\nfunc B() int { return 20 }\n")
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "an unchanged file saved with a change", nil, "b.go")
	f.write("a.go", "package a\n\nfunc A() int { return 1 }\n")
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "a file saved back to the base", nil, "a.go")
	fi, _ := os.Stat(f.abs("b.go"))
	f.write("b.go", "package a\n\nfunc B() int { return 30 }\n")
	os.Chtimes(f.abs("b.go"), fi.ModTime(), fi.ModTime())
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "a same-size save with the mtime put back", nil, "b.go")
	f.write("empty.txt", "now some\n")
	f.write("new.go", "package a\n\nvar N = 1\n")
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "two files at once, one added in the change", nil, "empty.txt", "new.go")
	os.WriteFile(f.abs("d/c.tmp"), []byte("see\n"), 0o644)
	os.Rename(f.abs("d/c.tmp"), f.abs("d/c.txt"))
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "saved by rename over", nil, "d/c.txt")
	f.write("big.bin", strings.Repeat("y", 3000))
	gap3cRefreshEqualsCold(t, f, cs, memo, "a file over HugeBytes is opaque either way", nil, "big.bin")
}

// TestZZR117b3cGapRefreshOpenFiles: TestRefreshAlsoReadsTheOpenFiles: an
// agent's write to an open file the change set does not hold yet.
func TestZZR117b3cGapRefreshOpenFiles(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.go", "package a\n")
	f.write("b.go", "package a\n\nvar B = 1\n")
	f.write(".gitignore", "*.log\n")
	f.commit()
	f.write("a.go", "package a // changed\n")
	f.write("x.log", "ignored\n")
	cs := f.load()
	f.write("a.go", "package a // saved\n")
	f.write("b.go", "package a\n\nvar B = 2\n")
	gap3cRefreshEqualsCold(t, f, cs, nil, "a save, b.go written by an agent and open", []string{"a.go", "b.go", "x.log", "none.go"}, "a.go")
}

// TestZZR117b3cGapRefreshChained: TestSSRefreshChainedAndTransitions's
// first steps: saves chained without a load, a file leaving and entering
// the change set.
func TestZZR117b3cGapRefreshChained(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.go", "package a\n\nfunc A() int { return 1 }\n")
	f.write("b.go", "package a\n\nvar B = 1\n")
	f.write("ren_src.txt", "line1\nline2\nline3\nline4\nline5\nline6\n")
	f.commit()
	f.remove("ren_src.txt")
	f.write("ren_dst.txt", "line1\nline2\nline3\nline4\nline5\nline6-edit\n")
	memo := gitobj.NewMemo()
	f.opts.Memo = memo
	cs := f.load()
	f.write("a.go", "package a\n\nfunc A() int { return 2 }\n")
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "first save on a.go", nil, "a.go")
	f.write("a.go", "package a\n\nfunc A() int { return 3 }\n")
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "second chained save on a.go", nil, "a.go")
	f.write("a.go", "package a\n\nfunc A() int { return 1 }\n")
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "revert a.go to base", nil, "a.go")
	f.write("b.go", "package a\n\nvar B = 2\n")
	cs = gap3cRefreshEqualsCold(t, f, cs, memo, "b.go enters the change set", nil, "b.go")
	f.write("b.go", "package a\n\nvar B = 1\n")
	gap3cRefreshEqualsCold(t, f, cs, memo, "b.go leaves the change set", nil, "b.go")
}
