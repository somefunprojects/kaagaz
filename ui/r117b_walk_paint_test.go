package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// R117 B piece 3a, front's ruling (2026-12-06): paint uses git's cleaned
// side, so a file git calls clean paints no change in its tab. The rows
// themselves are review/changeset r117b_walk_gitview_test.go.

// r117bPaintPointer is the blob of an LFS-style file: what the clean
// filter below makes of any content.
const r117bPaintPointer = "version https://git-lfs.github.com/spec/v1\noid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 23\n"

// r117bPaintMarks opens name in a workspace whose base holds base, whose
// disk holds disk, with git configured by config (key, value pairs), and
// returns the tab's change marks once settled. It fails unless git calls
// the tree clean.
func r117bPaintMarks(t *testing.T, base, disk map[string]string, config []string, name string) string {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	head, err := NewScratchWorkspace(root, base)
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := testgit.Command(root, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	for i := 0; i+1 < len(config); i += 2 {
		git("config", config[i], config[i+1])
	}
	for p, s := range disk {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("read-tree", "HEAD") // the fixture's index holds the base's sizes: start it from the tree
	git("update-index", "-q", "--refresh")
	if st := git("status", "--porcelain"); st != "" {
		t.Fatalf("premise: git status is not clean:\n%s", st)
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: head, StateDir: filepath.Join(dir, "state"), Open: name, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.settle()
	return chgMarked(l.W)
}

// A CRLF checkout under core.autocrlf (blob LF, disk CRLF): no marks in
// its tab. The tab's diff already compares lines without their ends: KEEP.
func TestR117bWalkCRLFCheckoutPaintsNoChange(t *testing.T) {
	body := strings.Join(chgLines(12, "\n"), "")
	got := r117bPaintMarks(t,
		map[string]string{"a.txt": body, "b.txt": "b\n"},
		map[string]string{"a.txt": strings.ReplaceAll(body, "\n", "\r\n")},
		[]string{"core.autocrlf", "true"}, "a.txt")
	if got != "" {
		t.Errorf("a CRLF checkout git calls clean paints %q", got)
	}
}

// An LFS-style pointer (blob a pointer, disk the content; git's clean
// filter makes the content the pointer): no marks in its tab. Today the
// tab diffs the pointer against the content. NAMED CHANGE (zz_skips_test).
func TestR117bWalkLFSPointerPaintsNoChange(t *testing.T) {
	got := r117bPaintMarks(t,
		map[string]string{".gitattributes": "*.bin filter=fakelfs\n", "big.bin": r117bPaintPointer, "b.txt": "b\n"},
		map[string]string{"big.bin": "the real large content\n"},
		[]string{
			"filter.fakelfs.clean", "cat >/dev/null; printf '" + strings.ReplaceAll(r117bPaintPointer, "\n", `\n`) + "'",
			"filter.fakelfs.smudge", "cat",
			"filter.fakelfs.required", "true",
		}, "big.bin")
	if got != "" {
		t.Errorf("an LFS pointer git calls clean paints %q", got)
	}
}

// Control: the same harness paints a real edit, so an empty result above
// is not a harness that paints nothing.
func TestR117bWalkPaintControlRealEditPaints(t *testing.T) {
	body := strings.Join(chgLines(12, "\n"), "")
	l, _ := chgLoop(t, map[string]string{"a.txt": body}, map[string]string{"a.txt": strings.Replace(body, "line 3\n", "line three\n", 1)}, "a.txt")
	if got := chgMarked(l.W); got != "L4-L4" {
		t.Errorf("a real edit paints %q, want L4-L4", got)
	}
}
