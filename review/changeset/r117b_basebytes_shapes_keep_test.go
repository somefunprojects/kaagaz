package changeset_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// R117 B (base bytes from git) keep test, written on the object reader's
// path before the load's base bytes came from git: every base side the
// change set holds (Old.Data) is git's blob of that path at the change
// set's base, byte for byte, in the repository shapes the four big
// fixtures do not have: a submodule's files, a root below the top, a
// SHA-256 repository, line ends, a byte order mark, a NUL, a symlink, an
// executable, a rename and a deletion; and after git repacks the objects
// it read loose between two loads (the gitobj repack fixture's shape).
func TestR117BBaseBytesShapes(t *testing.T) {
	needGit(t)
	for _, tc := range []struct {
		name   string
		format string
		sub    string // the root Load is given, below the top
	}{
		{"sha1", "sha1", ""},
		{"sha1-subroot", "sha1", "pkg"},
		{"sha256", "sha256", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			top := r117bRepo(t, tc.format)
			root := top
			if tc.sub != "" {
				root = filepath.Join(top, tc.sub)
			}
			first := r117bCheck(t, top, root, tc.sub)
			// git packs every loose object it held, and drops them loose:
			// the next load reads them from the new pack
			r117bGit(t, top, "repack", "-q", "-a", "-d")
			r117bGit(t, top, "prune-packed")
			if second := r117bCheck(t, top, root, tc.sub); second != first {
				t.Fatalf("held bases differ after a repack:\n%s\nthen\n%s", first, second)
			}
		})
	}
}

// r117bCheck loads root against HEAD and checks every held base side
// against git's blob; it returns the held paths and sizes, in order.
func r117bCheck(t *testing.T, top, root, sub string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Confine: the root below the top as the remote server loads it
	cs, err := changeset.Load(ctx, root, "HEAD", "", changeset.Options{Git: gitsource.Git, Confine: sub != ""})
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(r117bGit(t, top, "rev-parse", "HEAD"))
	if cs.Base.ID != head {
		t.Fatalf("base %s, want HEAD %s", cs.Base.ID, head)
	}
	var held []string
	for _, fc := range cs.Files {
		if fc.OldPath == "" || fc.Old.Mode == 0 || fc.Old.Mode == changeset.ModeGitlink {
			continue
		}
		if fc.Old.Data == nil && fc.Old.Size > 0 {
			t.Errorf("%s: base not held (%d bytes)", fc.OldPath, fc.Old.Size)
			continue
		}
		var want []byte
		full := r117bPath(sub, fc.OldPath)
		if rest, ok := strings.CutPrefix(full, "lib/"); ok {
			// a file of the submodule: its blob at the commit the base records
			commit := strings.Fields(r117bGit(t, top, "ls-tree", "HEAD", "lib"))[2]
			want = []byte(r117bGit(t, filepath.Join(top, "lib"), "cat-file", "blob", commit+":"+rest))
		} else {
			want = []byte(r117bGit(t, top, "cat-file", "blob", "HEAD:"+full))
		}
		got := fc.Old.Data
		if got == nil {
			got = []byte{}
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: holds %q, git's blob is %q", fc.OldPath, got, want)
		}
		held = append(held, fmt.Sprintf("%v %s %d", fc.Status, fc.OldPath, len(got)))
	}
	out := strings.Join(held, "\n")
	// lib is a submodule: one row on git's list, never read inside
	// (TestZZR117b3cGapBasebytesSubmoduleIsOneUnexaminedRow), so no lib/ base is held
	want := []string{" crlf.txt ", " nul.bin ", " renamed.go ", " deleted.go ", " link "}
	if sub != "" {
		want = []string{" crlf.txt ", " gone.go ", " 日本 語.txt ", " sub/deep.go "}
	}
	for _, w := range want {
		if !strings.Contains(out+"\n", w) {
			t.Fatalf("premise: no held base%sin\n%s", w, out)
		}
	}
	return out
}

func r117bPath(sub, p string) string {
	if sub == "" {
		return p
	}
	return sub + "/" + p
}

// r117bRepo is a repository of the given object format whose HEAD holds
// every shape, with the working tree changed so each is a change.
func r117bRepo(t *testing.T, format string) string {
	t.Helper()
	dir := t.TempDir()
	lib := filepath.Join(dir, "libsrc")
	top := filepath.Join(dir, "top")
	for _, d := range []string{lib, top} {
		r117bGit(t, dir, "init", "-q", "--object-format="+format, "-b", "main", d)
		r117bGit(t, d, "config", "gc.auto", "0")
	}
	write := func(d, p, s string, mode os.FileMode) {
		full := filepath.Join(d, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(lib, "l.go", "package lib\n\nvar L = 1\n", 0o644)
	write(lib, "gone.txt", "lib gone\n", 0o644)
	r117bGit(t, lib, "add", "-A")
	r117bGit(t, lib, "commit", "-q", "-m", "lib")

	files := map[string]string{
		"a.go":            "package a\n\nfunc A() int { return 1 }\n",
		"crlf.txt":        "one\r\ntwo\r\nthree\r\n",
		"bom.txt":         "\xef\xbb\xbfhello\nworld\n",
		"nul.bin":         "head\x00tail\n",
		"noeol.txt":       "no final newline",
		"empty.txt":       "",
		"renamed.go":      "package a\n\n" + strings.Repeat("// keep this line the same\n", 20),
		"deleted.go":      "package a\n\nvar D = 1\n",
		"pkg/p.go":        "package pkg\n\nvar P = 1\n",
		"pkg/crlf.txt":    "a\r\nb\r\n",
		"pkg/gone.go":     "package pkg\n\nvar G = 1\n",
		"pkg/日本 語.txt":    "unicode name\n",
		"pkg/sub/deep.go": "package sub\n\nvar Deep = 1\n",
	}
	for p, s := range files {
		write(top, p, s, 0o644)
	}
	write(top, "run.sh", "#!/bin/sh\necho hi\n", 0o755)
	if err := os.Symlink("a.go", filepath.Join(top, "link")); err != nil {
		t.Fatal(err)
	}
	r117bGit(t, top, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
	r117bGit(t, top, "add", "-A")
	r117bGit(t, top, "commit", "-q", "-m", "base")

	// the working tree: every file changed, one renamed, two deleted
	edits := map[string]string{
		"a.go":            "package a\n\nfunc A() int { return 2 }\n",
		"crlf.txt":        "one\r\nTWO\r\nthree\r\n",
		"bom.txt":         "\xef\xbb\xbfhello\nthere\n",
		"nul.bin":         "head\x00TAIL\n",
		"noeol.txt":       "no final newline, still",
		"empty.txt":       "now something\n",
		"pkg/p.go":        "package pkg\n\nvar P = 2\n",
		"pkg/crlf.txt":    "a\r\nB\r\n",
		"pkg/日本 語.txt":    "unicode name, changed\n",
		"pkg/sub/deep.go": "package sub\n\nvar Deep = 2\n",
		"run.sh":          "#!/bin/sh\necho bye\n",
		"lib/l.go":        "package lib\n\nvar L = 2\n",
	}
	for p, s := range edits {
		write(top, p, s, 0o644)
	}
	if err := os.Chmod(filepath.Join(top, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(top, "link"))
	if err := os.Symlink("crlf.txt", filepath.Join(top, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(top, "renamed.go"), filepath.Join(top, "moved.go")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"deleted.go", "pkg/gone.go", "lib/gone.txt"} {
		if err := os.Remove(filepath.Join(top, filepath.FromSlash(p))); err != nil {
			t.Fatal(err)
		}
	}
	return top
}

func r117bGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, stderr.String())
	}
	return string(out)
}
