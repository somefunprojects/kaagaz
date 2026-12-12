package changeset_test

import (
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"os"
	"strings"
	"testing"
)

// R117 B 3b last review of 35f1f8cb7: git's unreadable-folder warning read
// from its end. A folder named "': Permission denied\nq" puts the words
// "/': Permission denied\n" inside the locked folder's own path: the row
// must be the locked folder, not its readable grandparent.
func TestR117b3bLastUnreadableBelowReasonNamedFolder(t *testing.T) {
	r117b3bLastUnreadable(t, "p/': Permission denied\nq")
}

// The control: the same tree with a plain folder name.
func TestR117b3bLastUnreadableControlPlainName(t *testing.T) {
	r117b3bLastUnreadable(t, "p/q")
}

func r117b3bLastUnreadable(t *testing.T, weird string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	f := newWalkFix(t)
	f.write("p/t.txt", "t\n")
	f.commit()
	f.write(weird+"/n.txt", "n\n")
	f.write(weird+"/locked/x.txt", "x\n")
	if err := os.Chmod(f.abs(weird+"/locked"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(f.abs(weird+"/locked"), 0o755) })
	f.write("p/t.txt", "t2\n")
	cs := relistLoad(t, f, &writingGit{GitList: gitsourceGit()})
	got := strings.Join(rows(cs), "\n")
	if !strings.Contains(got, "t.txt") {
		t.Errorf("the modified tracked file p/t.txt is not shown:\n%s", got)
	}
	if !strings.Contains(got, "locked") {
		t.Errorf("no row names the locked folder %q/locked:\n%s", weird, got)
	}
	for _, r := range rows(cs) {
		if !strings.Contains(r, "q/") && !strings.Contains(r, "q\\n") && !strings.Contains(r, "t.txt") {
			t.Errorf("a row other than the locked folder's: %q (all:\n%s)", r, got)
		}
	}
}

func gitsourceGit() changeset.GitList { return gitsource.Git }
