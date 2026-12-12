//go:build darwin || linux

package filestore

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// What a save killed inside a write leaves is not always a prefix of what
// it was writing. Seen on APFS on 2026-11-20 (48 MiB written in 1 MiB
// calls, SIGKILL during the fifteenth, machine under load): a temporary
// file of 14 MiB + 192 KiB, the 14 MiB the text, the 192 KiB zeros. Since
// R43 no leftover is offered at all: torn, a true prefix, or complete, the
// next open deletes it (R34 holds trivially). Names of earlier versions
// are deleted alike; another file's leftovers and anything a running save
// holds locked are left alone.
func TestLeftoversAreDeletedNeverOffered(t *testing.T) {
	oldC := []byte("old\n")
	newC := bytes.Repeat([]byte("the text of a save\n"), 4096)
	cut := len(newC) / 2
	nh := sha256.Sum256(newC)
	for _, c := range []struct {
		what string
		left []byte
	}{
		{"text, then zeros where a killed write made the file longer", append(append([]byte{}, newC[:cut]...), make([]byte, 16384)...)},
		{"a true prefix of the text", newC[:cut]},
		{"only zeros", make([]byte, 16384)},
		{"the complete text", newC},
	} {
		dir := t.TempDir()
		name := filepath.Join(dir, "f.txt")
		if err := os.WriteFile(name, oldC, 0o644); err != nil {
			t.Fatal(err)
		}
		_, seen, err := Local{}.Read(bg, name)
		if err != nil {
			t.Fatal(err)
		}
		mine := []string{
			tempName("f.txt", 7),
			fmt.Sprintf("%s%s-%x-%x-%08x-w", tempPrefix, nameKey("f.txt"), seen.Hash[:16], nh[:16], 7), // an earlier version's name
		}
		keep := []string{tempName("g.txt", 7), "f.txt"}
		for _, n := range append(mine, keep[0]) {
			if err := os.WriteFile(filepath.Join(dir, n), c.left, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := (Local{}).RemoveLeftovers(bg, name); err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		for _, n := range mine {
			if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
				t.Errorf("%s: %s is still there", c.what, n)
			}
		}
		for _, n := range keep {
			if _, err := os.Lstat(filepath.Join(dir, n)); err != nil {
				t.Errorf("%s: %s was deleted: %v", c.what, n, err)
			}
		}
		if got, _ := os.ReadFile(name); !bytes.Equal(got, oldC) {
			t.Errorf("%s: the file holds %q", c.what, got)
		}
	}
}

// A temporary file that a running save of another kaagaz holds locked is
// not deleted; once the lock is gone it is.
func TestLeftoverHeldByARunningSaveStays(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "f.txt")
	os.WriteFile(name, []byte("old\n"), 0o644)
	tmp := filepath.Join(dir, tempName("f.txt", 9))
	os.WriteFile(tmp, []byte("being written\n"), 0o600)
	f, err := os.Open(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := (Local{}).RemoveLeftovers(bg, name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(tmp); err != nil {
		t.Errorf("a locked temporary file was deleted: %v", err)
	}
	f.Close()
	if err := (Local{}).RemoveLeftovers(bg, name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(tmp); err == nil {
		t.Errorf("the temporary file is still there once nothing holds it")
	}
}
