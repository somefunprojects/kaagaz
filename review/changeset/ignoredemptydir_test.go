package changeset

import (
	"os"
	"path/filepath"
	"testing"
)

// A directory that holds nothing but ignored entries produces no rows
// against HEAD; adding a non-ignored file in it does.
func TestEmptyDirVersusOnlyIgnored(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "*.o\n")
	r.write("a.txt", "a\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "c")
	os.Mkdir(filepath.Join(r.dir, "plain"), 0o755)
	r.write("plain/b.o", "b\n")
	cs := r.load("HEAD")
	if len(cs.Files) != 0 {
		t.Fatalf("want no rows, got:\n%s", dump(cs))
	}
	if !zzRevNamed(cs, "plain/b.o") {
		t.Errorf("plain/b.o not named as ignored: %v", cs.Ignored)
	}
	// Still a change: an empty directory that gains a file git shows.
	r.write("plain/c.txt", "c\n")
	cs = r.load("HEAD")
	if !zzRevRowFor(cs, "plain/c.txt") {
		t.Fatalf("no row for plain/c.txt:\n%s", dump(cs))
	}
}
