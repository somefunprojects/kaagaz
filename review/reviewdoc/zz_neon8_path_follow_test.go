// Promise 3: Per file in StateDir (including marks.json), nothing of an older
// editor/writer lands after anything a newer editor wrote or read; writes go
// through the owner's folder handle (os.Root), and a store opened by path must
// not become a second writer on a folder that another writer already owns.
package reviewdoc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestZZNeon8PathStoreBeforeDirExistsClobbersOwnerRemadeFolder checks Promise 3
// and the path-following rule: when a path-opened store is made while its
// folder does not exist (e.g. removed, or NewFileStore when folder creation
// fails), storeAt gets root == nil and keys the writer by path string. Once the
// folder is (re-)made and owned by an OpenRootFileStore writer (keyed by
// dir dev:ino), the old path-opened writer is a SECOND independent writer on
// the same folder whose refollow() is a no-op (cur == nil) and whose writeFile
// writes by path straight into the owner's folder.
func TestZZNeon8PathStoreBeforeDirExistsClobbersOwnerRemadeFolder(t *testing.T) {
	t.Skip("manager ruling 2026-11-27 (front): known-open — StateDir deleted and remade at the same path while an editor lives")
	parent := t.TempDir()
	dir := filepath.Join(parent, "state")
	path := filepath.Join(dir, "marks.json")

	// Open a path-based store while dir cannot be created (simulating a missing
	// or temporarily unavailable folder, as NewFileStore falls back to storeAt
	// with root == nil, or OpenResolvedFileStore after dir was removed).
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })

	oldStore := NewFileStore(path)
	oldMark := Mark{Scope: "s", Content: ContentID{0x11}, Title: "from-old-path-writer"}
	if err := oldStore.Put(oldMark); err != nil {
		t.Fatal(err)
	}
	if err := oldStore.Flush(2 * time.Second); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("premise: Flush with missing dir = %v, want ErrMarksNotWritten", err)
	}

	// Folder is now created and owned by an os.Root-backed writer (as embed's
	// StateDir owner creates via OpenRootFileStore).
	if err := os.Chmod(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	ownerStore := OpenRootFileStore(root, path)
	newMark := Mark{Scope: "s", Content: ContentID{0x22}, Title: "from-owner-writer"}
	if err := ownerStore.Put(newMark); err != nil {
		t.Fatal(err)
	}
	if err := ownerStore.Flush(5 * time.Second); err != nil {
		t.Fatalf("owner Flush: %v", err)
	}

	// Now the old path-opened store retries its queued write. Because dir
	// already has an owner writer (ownerStore), the old writer must NOT write
	// by path into the owned folder as a second concurrent writer.
	_ = oldStore.Flush(5 * time.Second)

	got, err := ownerStore.Marks("s")
	if err != nil {
		t.Fatalf("owner Marks: %v", err)
	}
	for _, m := range got {
		if m.Content == oldMark.Content {
			t.Fatalf("Promise 3: path-opened writer (key=%q, root=%v) wrote old mark %q into folder owned by OpenRootFileStore writer (key=%q, sameWriter=%v)",
				oldStore.w.key, oldStore.w.store.root.Load() != nil, m.Title, ownerStore.w.key, oldStore.w == ownerStore.w)
		}
	}
}
