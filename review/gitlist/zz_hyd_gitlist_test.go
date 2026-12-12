package gitlist

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestZZHydTempIndexAndRealIndexMtime verifies Claim (2):
//   - real .git/index mtime is untouched and no index.lock is left;
//   - no kaagaz-gitlist-* temp directory is left behind after normal List,
//     timeout/cancellation, or Close.
func TestZZHydTempIndexAndRealIndexMtime(t *testing.T) {
	t.Run("real_index_mtime_untouched", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "a.txt", "one\ntwo\n")
		write(t, dir, "b.txt", "alpha\nbeta\n")
		commitAll(t, dir)

		git(t, dir, "rm", "-q", "--cached", "a.txt")
		write(t, dir, "a.txt", "one\ntwo\nthree\n")
		write(t, dir, "b.txt", "alpha\nbeta\ngamma\n")

		idxPath := filepath.Join(dir, ".git", "index")
		before, err := os.Stat(idxPath)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)

		_, res := list(t, dir, Options{})
		after, err := os.Stat(idxPath)
		if err != nil {
			t.Fatal(err)
		}
		if !after.ModTime().Equal(before.ModTime()) {
			t.Fatalf(".git/index mtime changed: before=%v after=%v", before.ModTime(), after.ModTime())
		}
		if _, err := os.Stat(idxPath + ".lock"); !os.IsNotExist(err) {
			t.Fatalf(".git/index.lock exists or stat err: %v", err)
		}
		r := rowOf(res, "a.txt")
		if r == nil || r.Status != Untracked || !r.NoLongerTracked() || !r.Counted || r.Added != 1 {
			t.Fatalf("unexpected row for a.txt: %+v", r)
		}
	})

	t.Run("temp_dir_removed_on_timeout_and_close", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "a.txt", "one\n")
		commitAll(t, dir)
		git(t, dir, "rm", "-q", "--cached", "a.txt")

		tmpRoot := t.TempDir()
		t.Setenv("TMPDIR", tmpRoot)

		ctx, cancel := context.WithCancel(context.Background())
		l, err := New(context.Background(), dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		cancel()
		_, _ = l.List(ctx, "")

		entries, err := os.ReadDir(tmpRoot)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("temp entries left after cancel: %v", entries)
		}

		slowGit := fakeGit(t, `
for a in "$@"; do
  case "$a" in
    version) echo "git version 2.40.0"; exit 0 ;;
    --show-toplevel) pwd; exit 0 ;;
    --show-prefix) echo ""; exit 0 ;;
    update-index) sleep 5; exit 0 ;;
  esac
done
exec git "$@"
`)
		l2, err := New(context.Background(), dir, Options{Git: slowGit, Timeout: 5 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			time.Sleep(150 * time.Millisecond)
			l2.Close()
		}()
		_, _ = l2.List(context.Background(), "")

		entries, err = os.ReadDir(tmpRoot)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("temp entries left after Close: %v", entries)
		}
	})
}

// TestZZHydConverts checks Claim (3) against real git attributes and core.autocrlf.
func TestZZHydConverts(t *testing.T) {
	t.Run("valueless_autocrlf_in_config", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "a.txt", "hello\n")
		commitAll(t, dir)
		write(t, dir, "a.txt", "hello\nworld\n")

		// In git config, `[core]\n\tautocrlf` with no `=` means true.
		cfgPath := filepath.Join(dir, ".git", "config")
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, append(raw, []byte("\n[core]\n\tautocrlf\n")...), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(git(t, dir, "config", "--bool", "core.autocrlf")); got != "true" {
			t.Fatalf("expected git config --bool core.autocrlf == true, got %q", got)
		}

		_, res := list(t, dir, Options{})
		r := rowOf(res, "a.txt")
		if r == nil {
			t.Fatal("missing a.txt")
		}
		if !r.Converts {
			t.Fatalf("a.txt Converts=false with valueless [core] autocrlf (git treats it as true)")
		}
	})

	t.Run("attributes_matrix", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, ".gitattributes", strings.Join([]string{
			"* text=auto",
			"*.bin -text",
			"*.crlf eol=crlf",
			"*.utf16 working-tree-encoding=UTF-16LE",
		}, "\n")+"\n")
		write(t, dir, "auto.txt", "a\n")
		write(t, dir, "raw.bin", "b\n")
		write(t, dir, "win.crlf", "c\n")
		write(t, dir, "u.utf16", "d\x00\n\x00")
		commitAll(t, dir)

		write(t, dir, "auto.txt", "a\nx\n")
		write(t, dir, "raw.bin", "b\nx\n")
		write(t, dir, "win.crlf", "c\nx\n")
		write(t, dir, "u.utf16", "d\x00x\x00\n\x00")

		_, res := list(t, dir, Options{})
		want := map[string]bool{
			"auto.txt": true,
			"raw.bin":  false,
			"win.crlf": true,
			"u.utf16":  true,
		}
		for p, w := range want {
			r := rowOf(res, p)
			if r == nil {
				t.Fatalf("missing %s", p)
			}
			if r.Converts != w {
				t.Errorf("%s: Converts=%v, want %v", p, r.Converts, w)
			}
		}
	})

	t.Run("symlink_not_converted_under_autocrlf", func(t *testing.T) {
		dir := newRepo(t)
		git(t, dir, "config", "core.autocrlf", "true")
		write(t, dir, "target.txt", "hello\n")
		if err := os.Symlink("target.txt", filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		commitAll(t, dir)

		os.Remove(filepath.Join(dir, "link"))
		if err := os.Symlink("other.txt", filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}

		_, res := list(t, dir, Options{})
		r := rowOf(res, "link")
		if r == nil {
			t.Fatal("missing link")
		}
		if r.Converts {
			t.Fatalf("symlink link has Converts=true under core.autocrlf=true, but git never converts symlinks")
		}
	})

	t.Run("autocrlf_input", func(t *testing.T) {
		dir := newRepo(t)
		git(t, dir, "config", "core.autocrlf", "input")
		write(t, dir, "a.txt", "hello\n")
		commitAll(t, dir)
		write(t, dir, "a.txt", "hello\nworld\n")

		_, res := list(t, dir, Options{})
		r := rowOf(res, "a.txt")
		if r == nil || !r.Converts {
			t.Fatalf("expected Converts=true under core.autocrlf=input, got %+v", r)
		}
	})
}

// TestZZHydCutOutputAndWrongOID verifies Claim (4):
// - a cut diff numstat output never yields a wrong count;
// - a git cat-file answer for a different object id is an error, not bytes.
func TestZZHydCutOutputAndWrongOID(t *testing.T) {
	t.Run("cut_diff_numstat", func(t *testing.T) {
		dir := newRepo(t)
		for i := range 10 {
			name := fmt.Sprintf("f%02d.txt", i)
			write(t, dir, name, "a\nb\n")
		}
		commitAll(t, dir)
		for i := range 10 {
			name := fmt.Sprintf("f%02d.txt", i)
			write(t, dir, name, "a\nb\nc\n")
		}
		// Raw section for 10 files is ~10*105 = 1050 bytes; numstat is ~10*12 = 120 bytes.
		// MaxOutput=1110 cuts mid-numstat.
		_, res := list(t, dir, Options{MaxOutput: 1110})
		if res.Uncounted == 0 {
			t.Fatalf("expected Uncounted > 0 when numstat is cut, got 0")
		}
		for _, r := range res.Rows {
			if r.Counted && r.Added != 1 {
				t.Fatalf("row %s has wrong Added=%d (want 1)", r.Path, r.Added)
			}
		}
	})

	t.Run("wrong_oid_from_cat_file", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "a.txt", "hello\n")
		commitAll(t, dir)
		wantID := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD:a.txt"))
		otherID := strings.Repeat("a", len(wantID))
		if otherID == wantID {
			otherID = strings.Repeat("b", len(wantID))
		}

		badGit := fakeGit(t, fmt.Sprintf(`
for a in "$@"; do
  case "$a" in
    version) echo "git version 2.40.0"; exit 0 ;;
    --show-toplevel) pwd; exit 0 ;;
    --show-prefix) echo ""; exit 0 ;;
    --batch-command)
      while IFS= read -r line; do
        printf '%%s blob 6\nhello\n\n' %q
      done
      exit 0
      ;;
  esac
done
exec git "$@"
`, otherID))
		l, err := New(context.Background(), dir, Options{Git: badGit})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()

		data, err := l.Blob(context.Background(), wantID, 1024)
		if err == nil || len(data) != 0 {
			t.Fatalf("expected error and no bytes for wrong OID answer, got data=%q err=%v", data, err)
		}
		var e *Error
		if !errors.As(err, &e) || e.Kind != BadOutput {
			t.Fatalf("expected BadOutput error, got %v", err)
		}
	})
}

// TestZZHydNonASCIIAndUntrackedFolderRenames tests non-ASCII names and
// renames into/out of untracked folders.
func TestZZHydNonASCIIAndUntrackedFolderRenames(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "café/old_naïve.txt", "line1\nline2\nline3\nline4\nline5\n")
	write(t, dir, "dir1/moved.txt", "alpha\nbeta\ngamma\ndelta\n")
	commitAll(t, dir)

	if err := os.MkdirAll(filepath.Join(dir, "dir2"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "mv", "dir1/moved.txt", "dir2/moved.txt")
	write(t, dir, "dir1/untracked.txt", "u\n")

	git(t, dir, "rm", "-q", "--cached", "café/old_naïve.txt")
	write(t, dir, "café/old_naïve.txt", "line1\nline2\nline3\nline4\nline5\nline6\n")
	write(t, dir, "café/extra_日本語.txt", "jp\n")

	_, res := list(t, dir, Options{})
	rMoved := rowOf(res, "dir2/moved.txt")
	if rMoved == nil || rMoved.Status != Renamed || rMoved.OldPath != "dir1/moved.txt" {
		t.Fatalf("expected Renamed dir1/moved.txt -> dir2/moved.txt, got %+v", rMoved)
	}
	rDir1 := rowOf(res, "dir1/")
	if rDir1 == nil || rDir1.Status != Untracked || rDir1.Files != 1 || rDir1.BaseFiles != 0 {
		t.Fatalf("expected dir1/ Untracked Files=1 BaseFiles=0, got %+v", rDir1)
	}
	rCafe := rowOf(res, "café/")
	if rCafe == nil || rCafe.Status != Untracked || rCafe.Files != 2 || rCafe.BaseFiles != 1 || !rCafe.NoLongerTracked() {
		t.Fatalf("expected café/ Untracked Files=2 BaseFiles=1 NoLongerTracked, got %+v", rCafe)
	}
}
