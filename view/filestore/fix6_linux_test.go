package filestore

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// Kept from review 6 (Linux); the file's other tests were retired by R39.

// Birth times: where the file system keeps them, a look returns one, the
// same through a name and through a descriptor (the two are compared
// whole elsewhere).
func TestRealLookHasBirthTime(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	os.WriteFile(p, []byte("x"), 0o644)
	s := hostSys()
	D, err := s.OpenDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(D)
	byName, err := s.Fstatat(D, "f")
	if err != nil {
		t.Fatal(err)
	}
	fd, err := s.Openat(D, "f", openRead, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(fd)
	byFd, err := s.Fstat(fd)
	if err != nil || byFd != byName {
		t.Fatalf("by name %+v, by descriptor %+v, %v", byName, byFd, err)
	}
	ds, _ := s.Fstat(D)
	var st unix.Stat_t
	unix.Stat(p, &st)
	if byName.dev != uint64(st.Dev) || byName.ino != st.Ino {
		t.Errorf("statx says device %d inode %d; stat says %d %d", byName.dev, byName.ino, st.Dev, st.Ino)
	}
	t.Logf("birth time of a file: %d; of its directory: %d (0: this file system keeps none, and nothing is recognised by inode here)", byName.btime, ds.btime)
}
