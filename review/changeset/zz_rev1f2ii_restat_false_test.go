package changeset_test

import (
	"context"
	"os"
	"testing"
)

// MINOR (pre-existing in Moved on editor 67da677f0, now run every 2 s by F2(ii)'s
// Restat): Restat marks "changed since loaded" on writes that leave both the
// file bytes and git's tracked mode unchanged:
//  1. atomic_0600_same_bytes: rewriting a 0644 file with identical bytes via
//     0600 temp+rename (e.g. os.CreateTemp + os.Rename); git only tracks the
//     executable bit (100644 vs 100755), so the review shows no change.
//  2. symlink_same_target: replacing a listed symlink with an identical symlink
//     target; Restat calls sameBytes -> gitobj.OpenRegular, which always fails
//     on symlinks.
func TestZZRev1F2iiRestatFalseChangedOnUnchangedBytes(t *testing.T) {
	t.Run("atomic_0600_same_bytes", func(t *testing.T) {
		f := newWalkFix(t)
		f.write("f.txt", "f\n")
		f.commit()
		f.write("f.txt", "edited\n")
		cs := f.load()
		if p, err := cs.Restat(context.Background()); p != "" || err != nil {
			t.Fatalf("premise: Restat=%q err=%v right after load", p, err)
		}
		tmp := f.abs("f.txt.tmp")
		if err := os.WriteFile(tmp, []byte("edited\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, f.abs("f.txt")); err != nil {
			t.Fatal(err)
		}
		if p, err := cs.Restat(context.Background()); p != "" || err != nil {
			t.Fatalf("same-bytes 0600 atomic replace falsely marked %q (err=%v)", p, err)
		}
	})

	t.Run("symlink_same_target", func(t *testing.T) {
		f := newWalkFix(t)
		f.write("a.txt", "a\n")
		f.write("b.txt", "b\n")
		if err := os.Symlink("a.txt", f.abs("link")); err != nil {
			t.Fatal(err)
		}
		f.commit()
		if err := os.Remove(f.abs("link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("b.txt", f.abs("link")); err != nil {
			t.Fatal(err)
		}
		cs := f.load()
		if p, err := cs.Restat(context.Background()); p != "" || err != nil {
			t.Fatalf("premise: Restat=%q err=%v right after load", p, err)
		}
		if err := os.Remove(f.abs("link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("b.txt", f.abs("link")); err != nil {
			t.Fatal(err)
		}
		if p, err := cs.Restat(context.Background()); p != "" || err != nil {
			t.Fatalf("identical-target symlink replace falsely marked %q (err=%v)", p, err)
		}
	})
}
