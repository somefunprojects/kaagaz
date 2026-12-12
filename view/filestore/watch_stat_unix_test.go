//go:build darwin || linux

package filestore

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Real-disk lying-stat test: mutating a file through a live MAP_SHARED mmap
// (before munmap/msync) changes the bytes read from the file while leaving
// dev, ino, size, mtime, and ctime untouched on APFS. The watcher's slow sweep
// still notices the change within one sweep (N * poll).
func TestWatchSlowSweepLyingStatMmap(t *testing.T) {
	dir := t.TempDir()
	const nDocs = 5
	poll := 20 * time.Millisecond
	l := Local{Poll: poll}

	var paths [nDocs]string
	var chs [nDocs]chan Identity
	for i := range nDocs {
		p := filepath.Join(dir, fmt.Sprintf("m%d.txt", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("orig-%d", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		paths[i] = p
		chs[i] = make(chan Identity, 16)
		c := chs[i]
		cancel, err := l.Watch(p, func(id Identity) {
			select {
			case c <- id:
			default:
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cancel)
	}

	target := paths[2]
	stBefore, err := l.Stat(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}

	fd, err := unix.Open(target, unix.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })

	mapped, err := unix.Mmap(fd, 0, int(stBefore.Size), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Munmap(mapped) })

	time.Sleep(15 * time.Millisecond)
	after := []byte("MMAP-2")
	copy(mapped, after)

	stAfter, err := l.Stat(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if !statMatches(stBefore, stAfter) {
		t.Skipf("kernel updated stat on live mmap write (mtimeSame=%v ctimeSame=%v); covered deterministically by TestWatchSlowSweepLyingStatDeterministic",
			stBefore.ModTime.Equal(stAfter.ModTime), stBefore.ChangeTime.Equal(stAfter.ChangeTime))
	}

	dt := waitHash(t, chs[2], sha256.Sum256(after), 2*time.Second)
	t.Logf("real-disk mmap lying-stat (identical mtime+ctime) notice across %d docs (poll=%v, sweep=%v): %v",
		nDocs, poll, time.Duration(nDocs)*poll, dt)
	if dt > 2*time.Duration(nDocs)*poll+200*time.Millisecond {
		t.Errorf("mmap lying-stat took %v, expected within ~1 sweep (%v)", dt, time.Duration(nDocs)*poll)
	}
}
