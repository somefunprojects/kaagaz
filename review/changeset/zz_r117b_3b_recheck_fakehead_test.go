package changeset_test

import (
	"os"
	"strings"
	"testing"
)

// R117 B 3b re-check (reviewer), e4f846d85/7788c8a6e: a folder's name may
// hold git's whole warning head ("\nwarning: could not open directory '").
// A locked folder below one named "b\nwarning: could not open directory 'x"
// makes git's warning read as two, the second naming "x/c/": a real,
// readable folder at the top with a tracked edit in it. No split of that
// second warning is a locked folder, so the first is taken: x/c/ is called
// unreadable, and the locked folder is not named.
func TestZZR117b3bRecheckFakeWarningHeadNamesReadableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	f := newWalkFix(t)
	f.write("x/c/t.txt", "t\n")
	f.commit()
	f.write("x/c/t.txt", "t2\n")
	weird := "a/b\nwarning: could not open directory 'x/c"
	f.write(weird+"/n.txt", "n\n")
	if err := os.Chmod(f.abs(weird), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(f.abs(weird), 0o755) })
	cs := relistLoad(t, f, &writingGit{GitList: gitsourceGit()})
	got := strings.Join(rows(cs), "\n")
	if !strings.Contains(got, "modified x/c/t.txt") {
		t.Errorf("the tracked edit x/c/t.txt is not shown as modified:\n%s", got)
	}
	for _, r := range rows(cs) {
		if strings.HasPrefix(r, "unreadable x/c") {
			t.Errorf("the readable folder x/c is called unreadable: %q", r)
		}
	}
}
