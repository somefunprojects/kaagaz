package comments

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Deep review round 2 (R84): a pre-fix kaagaz run that opened a workspace
// without writing any new comments created an empty 0-byte .kaagaz/comments.jsonl
// (or kaagaz/comments/.../comments.jsonl) via OpenFileJournal. On upgrade,
// migrateLegacySidecar checks os.Stat(name) == nil and skips migration,
// silently opening an empty Book while pre-rename doctalk comments and drafts
// are still orphaned in the doctalk sidecar.
func TestZZRev2_EmptyKaagazSidecarStillMigratesDoctalk(t *testing.T) {
	t.Run("InWorkspace", func(t *testing.T) {
		root := t.TempDir()
		old := must(OpenWorkspace(root, oldWorkspaceLoc{}, testOptions()))(t)
		buf := newBuf("alpha\nbeta\n")
		must(old.Attach("a.go", buf))(t)
		must(old.Add("a.go", sel(buf, 0, 5), "pre-rename comment", Human))(t)
		must(old.Add("a.go", sel(buf, 6, 10), "pre-rename draft", Human))(t)
		ok(t, old.Close())

		// Simulate an earlier pre-fix kaagaz OpenWorkspace creating an empty
		// 0-byte kaagaz sidecar.
		newPath, err := (InWorkspace{}).Sidecar(root)
		ok(t, err)
		j, err := OpenFileJournal(newPath, FileOptions{})
		ok(t, err)
		ok(t, j.Close())

		b, err := OpenWorkspace(root, InWorkspace{}, testOptions())
		if err != nil {
			oldPath, _ := (oldWorkspaceLoc{}).Sidecar(root)
			if !strings.Contains(err.Error(), oldPath) && !strings.Contains(err.Error(), ".doctalk") {
				t.Fatalf("refusal error %q does not name legacy sidecar %s", err, oldPath)
			}
			return
		}
		defer b.Close()
		if got := len(b.List("")); got != 2 {
			t.Fatalf("opened Book with %d comments after 0-byte kaagaz sidecar; want 2 migrated from .doctalk/comments.jsonl", got)
		}
		if got := len(b.Draft()); got != 2 {
			t.Fatalf("opened Book with %d drafts after 0-byte kaagaz sidecar; want 2 migrated", got)
		}
	})

	t.Run("PerUser_nil_locator", func(t *testing.T) {
		cfg := setTestUserConfigDir(t)
		root := filepath.Join(t.TempDir(), "ws")
		ok(t, os.Mkdir(root, 0o700))

		old := must(OpenWorkspace(root, PerUser{Dir: filepath.Join(cfg, "doctalk", "comments")}, testOptions()))(t)
		buf := newBuf("alpha\nbeta\n")
		must(old.Attach("a.go", buf))(t)
		must(old.Add("a.go", sel(buf, 0, 5), "pre-rename per-user comment", Human))(t)
		must(old.Add("a.go", sel(buf, 6, 10), "pre-rename per-user draft", Human))(t)
		ok(t, old.Close())

		newPath, err := (PerUser{}).Sidecar(root)
		ok(t, err)
		j, err := OpenFileJournal(newPath, FileOptions{})
		ok(t, err)
		ok(t, j.Close())

		b, err := OpenWorkspace(root, nil, testOptions())
		if err != nil {
			oldPath, _ := PerUser{Dir: filepath.Join(cfg, "doctalk", "comments")}.Sidecar(root)
			if !strings.Contains(err.Error(), oldPath) && !strings.Contains(err.Error(), "doctalk") {
				t.Fatalf("refusal error %q does not name legacy sidecar %s", err, oldPath)
			}
			return
		}
		defer b.Close()
		if got := len(b.List("")); got != 2 {
			t.Fatalf("opened Book with %d comments after 0-byte kaagaz sidecar; want 2 migrated from doctalk/comments", got)
		}
		if got := len(b.Draft()); got != 2 {
			t.Fatalf("opened Book with %d drafts after 0-byte kaagaz sidecar; want 2 migrated", got)
		}
	})
}
