package changeset_test

import (
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// The rows where git's list has its own view of the tree (front's table,
// 2026-12-06): filters, index flags, nested repositories, submodules,
// special files, modes, symlinks and .git metadata.

// wantClean fails unless plain git calls the tree clean: the premise of a
// "git says clean" row.
func (f *walkFix) wantClean() {
	f.t.Helper()
	if st := f.git("status", "--porcelain"); st != "" {
		f.t.Fatalf("premise: git status is not clean:\n%s", st)
	}
}

// A CRLF checkout under core.autocrlf: git calls it clean, so the review
// lists no row (paint: ui r117b_walk_paint_test.go). Today the walk
// compares raw bytes and lists a line-ending change. NAMED CHANGE.
func TestR117bWalkAutoCRLFCheckoutHasNoRow(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	f.git("config", "core.autocrlf", "true")
	f.write("a.txt", "one\ntwo\n")
	f.write("b.txt", "b\n")
	f.commit()
	f.remove("a.txt")
	f.git("checkout", "--", "a.txt")
	if data, _ := os.ReadFile(f.abs("a.txt")); string(data) != "one\r\ntwo\r\n" {
		t.Fatalf("premise: the checkout wrote %q, not CRLF", data)
	}
	f.wantClean()
	wantRows(t, f.load())
}

// A file under a clean filter whose cleaned bytes are the blob: git calls
// it clean, no row. Today the walk lists the raw difference. NAMED CHANGE.
func TestR117bWalkCleanFilterHasNoRow(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	f.git("config", "filter.up.clean", "tr a-z A-Z")
	f.git("config", "filter.up.smudge", "cat")
	f.write(".gitattributes", "*.txt filter=up\n")
	f.write("a.txt", "abc\n")
	f.commit()
	if blob := f.git("cat-file", "-p", "HEAD:a.txt"); blob != "ABC\n" {
		t.Fatalf("premise: the blob is %q, not the cleaned bytes", blob)
	}
	f.wantClean()
	wantRows(t, f.load())
}

// An LFS-style pointer: the blob is a pointer, the disk the content, and
// git (running the clean filter) calls it clean. No row. git-lfs itself is
// not needed: a filter that writes a fixed pointer is the same to git.
// Today the walk lists pointer → content. NAMED CHANGE.
func TestR117bWalkLFSPointerHasNoRow(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	lfsFilter(f)
	f.write("big.bin", "the real large content\n")
	f.write("b.txt", "b\n")
	f.commit()
	if blob := f.git("cat-file", "-p", "HEAD:big.bin"); !strings.HasPrefix(blob, "version https://git-lfs") {
		t.Fatalf("premise: the blob is %q, not a pointer", blob)
	}
	f.wantClean()
	wantRows(t, f.load())
}

// lfsPointer is the blob lfsFilter's clean writes for any content.
const lfsPointer = "version https://git-lfs.github.com/spec/v1\noid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 23\n"

// lfsFilter sets *.bin to a filter that cleans any content to lfsPointer.
func lfsFilter(f *walkFix) {
	f.t.Helper()
	f.git("config", "filter.fakelfs.clean", "cat >/dev/null; printf '"+strings.ReplaceAll(lfsPointer, "\n", `\n`)+"'")
	f.git("config", "filter.fakelfs.smudge", "cat")
	f.git("config", "filter.fakelfs.required", "true")
	f.write(".gitattributes", "*.bin filter=fakelfs\n")
}

// assume-unchanged and skip-worktree: git lists no row for a file so
// flagged, whatever its disk bytes. Today the walk shows the edit. NAMED
// CHANGE.
func TestR117bWalkIndexFlagsHideTheRow(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(strings.TrimPrefix(flag, "--"), func(t *testing.T) {
			namedChange(t)
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			f.write("b.txt", "b\n")
			f.commit()
			f.write("a.txt", "edited\n")
			f.write("b.txt", "edited\n")
			f.git("update-index", flag, "a.txt")
			wantRows(t, f.load(), "modified b.txt")
		})
	}
}

// A nested repository (not a submodule): one row, its content not walked.
// KEEP (git: `?? nested/`).
func TestR117bWalkNestedRepositoryIsOneRow(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	g := newWalkFix(t)
	g.write("n.txt", "n\n")
	g.write("deep/m.txt", "m\n")
	g.commit()
	if err := os.Rename(g.dir, f.abs("nested")); err != nil {
		t.Fatal(err)
	}
	cs := f.load()
	if len(cs.Files) != 1 || strings.TrimSuffix(cs.Files[0].Path(), "/") != "nested" {
		t.Fatalf("rows %q, want one row for nested/", rows(cs))
	}
}

// Front's ruling 3: a submodule with edits inside is one row "modified
// content" at the submodule, not walked. Today the walk lists the edited
// files inside it. NAMED CHANGE.
func TestR117bWalkSubmoduleEditsAreOneRow(t *testing.T) {
	namedChange(t)
	s := newWalkFix(t)
	s.write("s.txt", "s\n")
	s.write("t.txt", "t\n")
	s.commit()
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", s.dir, "sub")
	f.commit()
	f.write("sub/s.txt", "edited\n")
	f.write("sub/new.txt", "new\n")
	cs := f.load()
	if len(cs.Files) != 1 {
		t.Fatalf("rows %q, want the submodule as one row", rows(cs))
	}
	fc := cs.Files[0]
	if strings.TrimSuffix(fc.Path(), "/") != "sub" {
		t.Fatalf("row %q, want sub", row(fc))
	}
	if said := details(fc) + " " + strings.Join(fc.Labels, " "); !strings.Contains(said, "modified content") {
		t.Errorf("sub: %q does not say \"modified content\"", said)
	}
}

// An empty folder, a FIFO and a socket are not listed (git lists no such
// thing). Today each is a "special" row. NAMED CHANGE.
func TestR117bWalkSpecialObjectsAreNotListed(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("a.txt", "b\n")
	if err := os.MkdirAll(f.abs("empty/deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(f.abs("fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if l, err := net.Listen("unix", f.abs("sock")); err == nil { // a long temp path can refuse a socket
		t.Cleanup(func() { l.Close() })
	}
	wantRows(t, f.load(), "modified a.txt")
}

// `make clean`: a tracked folder emptied by deleting its files is its
// deleted files, and no "empty directory" row (KNOWN-LIMITS' empty-dir
// line). Today the folder is also a special row. NAMED CHANGE.
func TestR117bWalkEmptiedFolderIsItsDeletedFiles(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.write("build/x.o", "x\n")
	f.write("build/y.o", "y\n")
	f.commit()
	f.remove("build/x.o")
	f.remove("build/y.o")
	wantRows(t, f.load(), "deleted build/x.o", "deleted build/y.o")
}

// The exec bit honours core.fileMode. With fileMode true (git's default
// here) a chmod +x is a mode-only row: KEEP.
func TestR117bWalkExecBitWithFileMode(t *testing.T) {
	f := newWalkFix(t)
	f.write("run.sh", "echo\n")
	f.commit()
	if err := os.Chmod(f.abs("run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	cs := f.load()
	wantRows(t, cs, "mode-only run.sh")
	if fc := cs.Files[0]; fc.Old.Mode != changeset.ModeFile || fc.New.Mode != changeset.ModeExec {
		t.Errorf("modes %v -> %v, want %v -> %v", fc.Old.Mode, fc.New.Mode, changeset.ModeFile, changeset.ModeExec)
	}
}

// With core.fileMode false git ignores the exec bit: no row. Today the
// walk takes it from stat. NAMED CHANGE.
func TestR117bWalkExecBitWithoutFileMode(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	f.write("run.sh", "echo\n")
	f.write("b.txt", "b\n")
	f.commit()
	f.git("config", "core.fileMode", "false")
	if err := os.Chmod(f.abs("run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.write("b.txt", "c\n")
	wantRows(t, f.load(), "modified b.txt")
}

// A symlink is its target: a retargeted link is one modified row whose
// bytes are the new target (git's blob of mode 120000). KEEP.
func TestR117bWalkSymlinkIsItsTarget(t *testing.T) {
	f := newWalkFix(t)
	f.write("t.txt", "t\n")
	f.write("u.txt", "u\n")
	if err := os.Symlink("t.txt", f.abs("l")); err != nil {
		t.Fatal(err)
	}
	f.commit()
	f.remove("l")
	if err := os.Symlink("u.txt", f.abs("l")); err != nil {
		t.Fatal(err)
	}
	cs := f.load()
	wantRows(t, cs, "modified l")
	fc := cs.Files[0]
	if fc.Content != changeset.Symlink || fc.New.Mode != changeset.ModeSymlink {
		t.Fatalf("l: content %v mode %v, want a symlink", fc.Content, fc.New.Mode)
	}
	var old, new string
	for _, c := range fc.Changes {
		if c.Kind == changeset.KindReplace {
			old, new = string(c.Old), string(c.New)
		}
	}
	if old != "t.txt" || new != "u.txt" {
		t.Errorf("l: %q -> %q, want the targets t.txt -> u.txt", old, new)
	}
}

// Changes inside the repository's own .git (a hook, the config) are no
// row, today and after. KEEP. ("local git settings changed" is the
// ignored line's: r117b_walk_ignored_test.go.)
func TestR117bWalkTopGitMetadataIsNoRow(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.writeMode(".git/hooks/pre-commit", "#!/bin/sh\nexit 0\n", 0o755)
	f.git("config", "x.y", "z")
	wantRows(t, f.load())
}

// A .git appearing inside a tracked folder (`git init pkg`) is one row
// (R117 B hiding #5, front's ruling: in a tracked folder every .git is the
// .git metadata row, KindNested: shown, never read, under Internals).
// NAMED CHANGE.
func TestR117bWalkNestedGitMetadataIsOneRow(t *testing.T) {
	namedChange(t)
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.write("pkg/p.txt", "p\n")
	f.commit()
	f.git("init", "-q", "pkg")
	f.write("a.txt", "b\n")
	cs := f.load()
	wantRows(t, cs, "modified a.txt", "worktree-only pkg/.git")
	if fc := fileAt(cs, "pkg/.git"); fc == nil || len(fc.Changes) != 1 || fc.Changes[0].Kind != changeset.KindNested {
		t.Errorf("pkg/.git is not the .git metadata row (KindNested): %q", details(fc))
	}
}
