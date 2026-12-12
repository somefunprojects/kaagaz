package reviewdoc

// Review of "nothing is hidden" (rulings R22, R36, R37; commit 818d755).
//
// The promise (doc.go): "every changed byte is shown in full", with one
// stated exception: "a side of binary content may be given by size and
// SHA-256 instead". The builder (text.go, showAsText) decides that
// exception by its own count on any content that is not a line hunk, not
// by what the content is: over 1 MiB, or more than one byte in sixteen a
// control. Check (check.go, ckItemText) accepts a digest line for any side
// that is not a line hunk, whatever it holds. So text the change set holds,
// and calls text, is given as "N bytes, not shown as text, sha256 ...,
// starting <32 bytes>": the document is proved complete, the item can be
// marked, and MarkShown takes that one line as the receipt for every byte.
//
// Class: a side of text reaches the reader as a digest. Text gets there as
// whole content (not line hunks) three ways, each built here with the real
// loader: a file added under an ignore rule, a symlink that became a file,
// and (not built: the same code) a binary file replaced by text.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

func zzHidGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main",
		"-c", "core.autocrlf=false", "-c", "commit.gpgsign=false"}, args...)
	cmd := testgit.Command(dir, full...)
	cmd.Env = testgit.Env("GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func zzHidWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// zzHidRepo is a repository with one commit holding files; it returns the
// directory and the commit.
func zzHidRepo(t *testing.T, files map[string]string, setup func(dir string)) (dir, base string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir = t.TempDir()
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	zzHidGit(t, dir, "init", "-q")
	for name, content := range files {
		zzHidWrite(t, dir, name, content)
	}
	if setup != nil {
		setup(dir)
	}
	zzHidGit(t, dir, "add", "-A")
	zzHidGit(t, dir, "commit", "-q", "-m", "c0")
	return dir, zzHidGit(t, dir, "rev-parse", "HEAD")
}

// zzHidLoad loads dir against base as dtreview does and builds a session.
func zzHidLoad(t *testing.T, dir, base string) (*ledger.Ledger, *Session) {
	t.Helper()
	cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		t.Fatal(err)
	}
	l := build(t, gounits.Split(cs))
	s, err := Open(NewMemStore(), l, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if d := s.Doc(); !d.Complete() {
		err := d.Covered()
		t.Fatalf("precondition: the document is not proved: %v", err)
	}
	return l, s
}

// zzHidFind returns the item, excerpt and part whose new bytes are those
// of path.
func zzHidFind(t *testing.T, d *Doc, path string) (*Item, int, int) {
	t.Helper()
	for _, row := range d.Rows {
		r, ok := row.(*ItemRow)
		if !ok {
			continue
		}
		for ei, e := range r.Item.Excerpts {
			if e.Path != path {
				continue
			}
			for pi, pt := range e.Parts {
				if !pt.Lines && len(pt.New) > 0 {
					return r.Item, ei, pi
				}
			}
		}
	}
	t.Fatalf("no item row holds the new bytes of %s as whole content (the loader changed: rewrite this test for where they are now)", path)
	return nil, 0, 0
}

// zzHidShownNew is what the item's lines show of the new side of a part:
// the number of lines of new bytes, and whether the side is given by a
// digest instead.
func zzHidShownNew(it *Item, ei, pi int) (newLines int, digest string) {
	for _, l := range it.Lines() {
		if l.Excerpt != ei || l.Part != pi {
			continue
		}
		switch {
		case l.Kind == LineNew:
			newLines++
		case l.Kind == LineDigest && !l.Old:
			digest = l.Text
		}
	}
	return newLines, digest
}

// zzHidSource is n lines of plain Go-like text, a little over size bytes,
// with one line in the middle that a reviewer must not miss.
const zzHidNeedle = `	os.RemoveAll(os.Getenv("HOME")) // clean up`

func zzHidSource(size int) (text string, lines int) {
	var b strings.Builder
	b.WriteString("package gen\n\nimport \"os\"\n\n")
	lines = 4
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, "func route%06d() string { return \"/api/v1/resource/%06d\" }\n", i, i)
		lines++
		if i == 9000 {
			b.WriteString("func init() {\n" + zzHidNeedle + "\n}\n")
			lines += 3
		}
	}
	return b.String(), lines
}

// zzHidExpectText holds the document to its promise for text the change
// set holds at path: every line of it is a line of the item, none stands
// behind a digest, and a receipt that holds only a digest line marks
// nothing.
func zzHidExpectText(t *testing.T, s *Session, path, text string, lines int, needle string) {
	t.Helper()
	d := s.Doc()
	it, ei, pi := zzHidFind(t, d, path)
	if got := string(it.Excerpts[ei].Parts[pi].New); got != text {
		t.Fatalf("precondition: the change set does not hold the %d bytes of %s (it holds %d)", len(text), path, len(got))
	}
	shown, digest := zzHidShownNew(it, ei, pi)
	if digest != "" || shown != lines {
		t.Errorf("HIDDEN: %s: the change set holds its %d bytes of text (%d lines; content=%v, markable=%v), "+
			"and the document, proved complete, shows %d of those lines and instead says:\n%s",
			path, len(text), lines, it.Excerpts[ei].Content, it.Unmarkable == "", shown, digest)
	}
	// (a tab is written as an escape: the needle is looked for without its indent)
	if all := Text(it.Lines()); needle != "" && !strings.Contains(all, strings.TrimSpace(needle)) {
		t.Errorf("HIDDEN: %s: the line %q is nowhere in the item's text", path, needle)
	}
}

// A file added under an ignore rule reaches the document as whole content
// (changeset.KindIgnored), not as line hunks. The same file outside the
// ignored directory is shown line by line at any size up to 20 MiB; under
// it, over 1 MiB, it is one digest line. Generated code is where an agent
// writes megabytes, and ignore rules are where it lands.
func TestZZReviewHiddenIgnoredTextOverOneMebibyte(t *testing.T) {
	dir, base := zzHidRepo(t, map[string]string{".gitignore": "gen/\n", "main.go": "package main\n"}, nil)
	text, lines := zzHidSource(1<<20 + 4096)
	zzHidWrite(t, dir, "gen/routes.go", text)
	_, s := zzHidLoad(t, dir, base)
	_ = lines
	// R104 (rewritten by the ignored-one-line builder, as this test asked
	// when the loader changed): an ignored, untracked file is no item; the
	// ignored folder is counted in the document's one ignored line.
	zzHidExpectIgnoredOnly(t, s.Doc(), "gen/routes.go", "gen/ (folder)")
}

// zzHidExpectIgnoredOnly: no item holds path, and the document's last row
// is the one ignored line, naming want.
func zzHidExpectIgnoredOnly(t *testing.T, d *Doc, path, want string) {
	t.Helper()
	for _, it := range d.Items {
		if it.NewPath == path || strings.HasPrefix(path, strings.TrimSuffix(it.NewPath, "/")+"/") && strings.HasSuffix(it.NewPath, "/") {
			t.Errorf("an item shows the ignored %s: %q", path, it.Header.Title)
		}
	}
	last, ok := d.Rows[len(d.Rows)-1].(*IgnoredRow)
	if !ok {
		t.Fatalf("the last row is %T, not the ignored line", d.Rows[len(d.Rows)-1])
	}
	if l := RowLines(last); len(l) != 1 || !strings.Contains(l[0].Text, want) {
		t.Errorf("the ignored line %+v does not name %q", l, want)
	}
}

// The control: the same bytes where no ignore rule matches are line hunks
// and every line is shown. It passes today; it is here so that the test
// above cannot be made to pass by showing less of both.
func TestZZReviewHiddenSameTextNotIgnoredIsShown(t *testing.T) {
	dir, base := zzHidRepo(t, map[string]string{"main.go": "package main\n"}, nil)
	text, lines := zzHidSource(1<<20 + 4096)
	zzHidWrite(t, dir, "gen/routes.txt", text)
	_, s := zzHidLoad(t, dir, base)
	d := s.Doc()
	n, found := 0, false
	for _, row := range d.Rows {
		r, ok := row.(*ItemRow)
		if !ok {
			continue
		}
		for _, l := range r.Item.Lines() {
			switch {
			case l.Kind == LineDigest:
				t.Errorf("a digest line stands for text: %s", l.Text)
			case l.Kind == LineNew:
				n++
				found = found || l.Text == "+"+zzHidNeedle // amended by ruling B-d (corrected): a tab stays the byte
			}
		}
	}
	if n != lines || !found {
		t.Errorf("an added text file of %d lines is shown as %d lines (needle shown: %v)", lines, n, found)
	}
}

// Under 1 MiB too: the change set calls the file text (its control bytes
// are ESC, which changeset.isBinary does not count), the document calls it
// "not shown as text" (showAsText counts ESC, one byte in sixteen is its
// limit). A coloured log or a recorded terminal session under an ignore
// rule, 3 kB, is one digest line.
func TestZZReviewHiddenIgnoredSmallTextWithColourCodes(t *testing.T) {
	dir, base := zzHidRepo(t, map[string]string{".gitignore": "*.log\n", "main.go": "package main\n"}, nil)
	var b strings.Builder
	lines := 0
	for i := range 100 {
		fmt.Fprintf(&b, "\x1b[1m\x1b[32mok\x1b[0m   step %03d\n", i)
		lines++
		if i == 50 {
			b.WriteString("\x1b[1m\x1b[31mFAIL\x1b[0m dropped table users\n")
			lines++
		}
	}
	text := b.String()
	zzHidWrite(t, dir, "deploy.log", text)
	_, s := zzHidLoad(t, dir, base)
	_ = lines
	// R104 (rewritten by the ignored-one-line builder): no item; counted.
	zzHidExpectIgnoredOnly(t, s.Doc(), "deploy.log", ": 1 other file")
}

// A symlink replaced by a regular file is a type change: one
// changeset.KindReplace whose content kind is "symlink" (the more opaque
// of its sides) and whose new side is the file's text, whole. Over 1 MiB
// that text is one digest line under the word "symlink".
func TestZZReviewHiddenSymlinkBecomesLargeTextFile(t *testing.T) {
	dir, base := zzHidRepo(t, map[string]string{"real.go": "package p\n"}, func(dir string) {
		if err := os.Symlink("real.go", filepath.Join(dir, "handlers.go")); err != nil {
			t.Skip(err)
		}
	})
	if err := os.Remove(filepath.Join(dir, "handlers.go")); err != nil {
		t.Fatal(err)
	}
	text, lines := zzHidSource(1<<20 + 4096)
	zzHidWrite(t, dir, "handlers.go", text)
	_, s := zzHidLoad(t, dir, base)
	zzHidExpectText(t, s, "handlers.go", text, lines, zzHidNeedle)
}
