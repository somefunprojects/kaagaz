package comments

// Independent review, round 2. Every test here FAILS on the code as reviewed
// and names the written promise it holds the package to.

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type review2RecFS struct {
	OS
	mu  sync.Mutex
	log []string
}

func (f *review2RecFS) note(s string) { f.mu.Lock(); f.log = append(f.log, s); f.mu.Unlock() }

func (f *review2RecFS) OpenAppend(name string, create, excl bool) (File, error) {
	_, statErr := os.Stat(name)
	file, err := f.OS.OpenAppend(name, create, excl)
	if err == nil && create && os.IsNotExist(statErr) {
		f.note("created " + filepath.Base(name))
	}
	return file, err
}

func (f *review2RecFS) SyncDir(dir string) error {
	f.note("syncdir " + filepath.Base(dir))
	return f.OS.SyncDir(dir)
}

// Promise broken: doc.go 13 ("A mutating method that returns nil has
// appended its record and, with FileJournal's default options, fsynced it")
// and 15 (committed = its newline is in the file). A freshly created sidecar
// is fsynced but its directory entry never is (SyncDir is only called after a
// Compact rename), so after a power loss on a file system that needs it
// (ext4, XFS) the whole sidecar, with every acknowledged comment, may not
// exist.
// Repro: OpenFileJournal on a new path, Add one comment (returns nil); the
// FS never saw SyncDir of the sidecar's directory.
func TestReview2_NewSidecarIsNotDurableUntilItsDirectoryIsSynced(t *testing.T) {
	fs := &review2RecFS{}
	name := filepath.Join(t.TempDir(), "ws", "comments.jsonl")
	j := must(OpenFileJournal(name, FileOptions{FS: fs}))(t)
	defer j.Close()
	b := must(OpenBook(j, testOptions()))(t)
	buf := newBuf("alpha\nbeta\n")
	must(b.Attach("a.go", buf))(t)
	must(b.Add("a.go", sel(buf, 0, 5), "acknowledged", Human))(t)

	fs.mu.Lock()
	defer fs.mu.Unlock()
	created, synced := false, false
	for _, e := range fs.log {
		switch e {
		case "created comments.jsonl":
			created = true
		case "syncdir ws":
			synced = synced || created
		}
	}
	if created && !synced {
		t.Fatalf("Add returned nil, but the new sidecar's directory entry was never fsynced; FS calls: %q", fs.log)
	}
}
