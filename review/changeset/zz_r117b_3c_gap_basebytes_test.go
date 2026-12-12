package changeset_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B 3c gap, base bytes (r117b_basebytes_shapes_keep_test.go
// TestR117BBaseBytesShapes: "premise: no held base lib/l.go"). lib is a
// submodule; the walk went into it and listed lib/l.go (edited) and
// lib/gone.txt (deleted) with their bases. git's list makes a submodule
// one row and never reads inside it (front's ruling 3; review DECISIONS
// "A submodule is one row"), so there is no lib/l.go row and no base to
// hold: the old test's premise names a shape the ruling removed. What the
// person must still get is the submodule's row saying its checkout
// differs, and a load that does not count as covered while it is not
// shown. Passes.
func TestZZR117b3cGapBasebytesSubmoduleIsOneUnexaminedRow(t *testing.T) {
	lib := newWalkFix(t)
	lib.write("l.go", "package lib\n\nvar L = 1\n")
	lib.write("gone.txt", "lib gone\n")
	lib.commit()
	f := newWalkFix(t)
	f.write("a.go", "package a\n")
	f.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", lib.dir, "lib")
	f.commit()
	f.write("lib/l.go", "package lib\n\nvar L = 2\n")
	f.remove("lib/gone.txt")
	f.write("a.go", "package a // edited\n")
	cs := f.load()
	for _, p := range []string{"lib/l.go", "lib/gone.txt"} {
		if fc := fileAt(cs, p); fc != nil {
			t.Errorf("%s: a row inside the submodule: %s", p, row(fc))
		}
	}
	sub := fileAt(cs, "lib/")
	if sub == nil {
		t.Fatalf("no row for the submodule lib/: %q", rows(cs))
	}
	unexamined := false
	for _, c := range sub.Changes {
		unexamined = unexamined || c.Kind == changeset.KindUnexamined
	}
	if d := details(sub); !unexamined || !strings.Contains(d, "submodule") || !strings.Contains(d, "modified content") {
		t.Errorf("lib/: %s, details %q; want one unexamined row saying git's \"modified content\"", row(sub), d)
	}
	if fc := fileAt(cs, "a.go"); fc == nil || fc.Status != changeset.Modified || string(fc.Old.Data) != "package a\n" {
		t.Errorf("a.go beside the submodule: %v", rows(cs))
	}
}

// The rest of the old test's shapes through the review's load (git's list,
// gitguard's blobs): every held base is git's blob, byte for byte, in a
// SHA-1 and a SHA-256 repository and from a root below the top, before
// and after a repack; the submodule is its one row. Passes.
func TestZZR117b3cGapBasebytesShapesThroughGitList(t *testing.T) {
	for _, tc := range []struct{ name, format, sub string }{
		{"sha1", "sha1", ""}, {"sha1-subroot", "sha1", "pkg"}, {"sha256", "sha256", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			top := r117bRepo(t, tc.format)
			if real, err := filepath.EvalSymlinks(top); err == nil {
				top = real
			}
			f := &walkFix{t: t, dir: top}
			if tc.sub != "" {
				f.dir = filepath.Join(top, tc.sub)
				f.opts.Confine = true
			}
			first := gap3cBasebytesHeld(t, f, top, tc.sub)
			r117bGit(t, top, "repack", "-q", "-a", "-d")
			r117bGit(t, top, "prune-packed")
			if second := gap3cBasebytesHeld(t, f, top, tc.sub); second != first {
				t.Fatalf("held bases differ after a repack:\n%s\nthen\n%s", first, second)
			}
		})
	}
}

func gap3cBasebytesHeld(t *testing.T, f *walkFix, top, sub string) string {
	t.Helper()
	cs := f.load()
	var held []string
	for _, fc := range cs.Files {
		if fc.OldPath == "" || fc.Old.Mode == 0 || fc.Old.Mode == changeset.ModeGitlink {
			continue
		}
		if fc.Old.Data == nil && fc.Old.Size > 0 {
			t.Errorf("%s: base not held (%d bytes)", fc.OldPath, fc.Old.Size)
			continue
		}
		want := r117bGit(t, top, "cat-file", "blob", "HEAD:"+r117bPath(sub, fc.OldPath))
		if string(fc.Old.Data) != want {
			t.Errorf("%s: holds %q, git's blob is %q", fc.OldPath, fc.Old.Data, want)
		}
		held = append(held, fmt.Sprintf("%v %s %d", fc.Status, fc.OldPath, len(fc.Old.Data)))
	}
	out := strings.Join(held, "\n")
	want := []string{" crlf.txt ", " nul.bin ", " renamed.go ", " deleted.go ", " link ", " bom.txt ", " run.sh "}
	if sub != "" {
		want = []string{" crlf.txt ", " gone.go ", " 日本 語.txt ", " sub/deep.go "}
	} else if lib := fileAt(cs, "lib/"); lib == nil || !strings.Contains(details(lib), "modified content") {
		t.Errorf("lib/: no submodule row saying modified content: %q", rows(cs))
	}
	for _, w := range want {
		if !strings.Contains(out+"\n", w) {
			t.Errorf("no held base%sin\n%s", w, out)
		}
	}
	return out
}
