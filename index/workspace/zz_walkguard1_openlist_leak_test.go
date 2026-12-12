//go:build unix

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// openList opens the subdirectory before calling testHold/listDir inside one
// GuardValue without deferring sub.Close() on panic. A panic during listing
// therefore leaks the opened directory file descriptor, whereas the old
// separate openDir + listing closed sub unconditionally in the caller.
func TestZZWalkGuard1OpenListPanicClosesSubdirFD(t *testing.T) {
	prevGC := debug.SetGCPercent(-1)
	t.Cleanup(func() { debug.SetGCPercent(prevGC) })

	for _, tc := range walkPair(t) {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(gitobj.Revive)
			var want unix.Stat_t
			if err := unix.Stat(filepath.Join(tc.root, "a"), &want); err != nil {
				t.Fatal(err)
			}
			hooks(t, func(op, rel string) {
				if op == "readdir" && rel == "a" {
					panic("readdir bug in openList")
				}
			}, nil)

			_, _ = tc.w.Refresh(context.Background())

			if leaked := countOpenFDsForInode(t, uint64(want.Dev), want.Ino); leaked > 0 {
				t.Fatalf("openList leaked %d open file descriptor(s) for subdirectory a after panic during listing", leaked)
			}
		})
	}
}

func countOpenFDsForInode(t *testing.T, dev uint64, ino uint64) int {
	t.Helper()
	ents, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Fatalf("ReadDir /dev/fd: %v", err)
	}
	n := 0
	for _, e := range ents {
		fd, err := strconv.Atoi(e.Name())
		if err != nil || fd < 3 {
			continue
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			continue
		}
		if uint64(st.Dev) == dev && st.Ino == ino {
			n++
		}
	}
	return n
}
