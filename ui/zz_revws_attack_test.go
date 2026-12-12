package ui

// rev-tf-review-ws: a reviewer's attacks on tf-review-ws. Each test states
// the promise it checks; a failure is a finding.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

const revwsBase = "package main\n\nfunc F() {\n\ta := 1\n\tb := 2\n\treturn\n}\n"

// revwsEscapes are the review text's escapes of blanks and line ends: the
// plain dt text, never a row of the default view (promise 2).
func revwsNoEscapes(t *testing.T, all, what string) {
	t.Helper()
	for _, bad := range []string{`\t`, `\x20`, `\r`, `\n`} {
		if strings.Contains(all, bad) {
			t.Errorf("%s: the escape %q is drawn, not the blank made visible quietly:\n%s", what, bad, all)
		}
	}
}

// Promise 2: an indent changed from a tab to spaces is a whitespace-only
// change of that line even when the next line has a real change; its
// blanks are made visible, or the two rows read the same ("\ta := 1" drawn
// with a tab guide, "    a := 1" with nothing).
func TestRevWSIndentChangeBesideARealChangeIsVisible(t *testing.T) {
	target := strings.Replace(revwsBase, "\ta := 1\n\tb := 2\n", "    a := 1\n\tb := 3\n", 1)
	r := newR77(t, func(r *r77Rig) { r.write("main.go", revwsBase) })
	tfwsWrite(r, target)
	all := tfwsNoRaw(t, r.w, "mixed indent")
	added, removed := tfwsBlanks(r.w.ReviewComposite())
	if !strings.Contains(strings.Join(added, "|"), "    ") || !strings.Contains(strings.Join(removed, "|"), "\t") {
		t.Errorf("the indent change of `a := 1` draws no blanks: added %q removed %q\n%s", added, removed, all)
	}
}

// Promise 2: trailing spaces added to the last line of a file with no
// final newline are an ordinary row with the blanks made visible, not the
// review text's escapes.
func TestRevWSTrailingSpacesOnLastLineWithoutNewline(t *testing.T) {
	base := strings.TrimSuffix(revwsBase, "\n")
	r := newR77(t, func(r *r77Rig) { r.write("main.go", base) })
	tfwsWrite(r, base+"  ")
	all := tfwsNoRaw(t, r.w, "no final newline")
	revwsNoEscapes(t, all, "no final newline")
	if added, _ := tfwsBlanks(r.w.ReviewComposite()); strings.Join(added, "|") != "  " {
		t.Errorf("blanks drawn visibly: %q, want the two spaces\n%s", added, all)
	}
}

// Promise 2: in a CRLF file (every line ends "\r\n", nothing about line
// endings changed) a line of only a tab, and trailing spaces, are ordinary
// rows with the blanks made visible.
func TestRevWSWhitespaceInACRLFFile(t *testing.T) {
	base := strings.ReplaceAll(revwsBase, "\n", "\r\n")
	for name, target := range map[string]string{
		"a line of only a tab": strings.Replace(base, "\ta := 1\r\n", "\ta := 1\r\n\t\r\n", 1),
		"trailing spaces":      strings.Replace(base, "\ta := 1\r\n", "\ta := 1  \r\n", 1),
	} {
		t.Run(name, func(t *testing.T) {
			r := newR77(t, func(r *r77Rig) { r.write("main.go", base) })
			tfwsWrite(r, target)
			all := tfwsNoRaw(t, r.w, name)
			revwsNoEscapes(t, all, name)
			if added, _ := tfwsBlanks(r.w.ReviewComposite()); len(added) == 0 {
				t.Errorf("no blanks drawn visibly\n%s", all)
			}
			if !strings.Contains(all, "whitespace changed") {
				t.Errorf("no plain reason\n%s", all)
			}
		})
	}
}

// Promise 1: the same base and the same buffer text show the same blanks
// drawn visibly, whether the text was saved or reached by an unsaved edit
// over a saved one (the builder's exception covers the head, not the code
// rows; the marks are part of the code rows).
func TestRevWSMarksDoNotDependOnThePath(t *testing.T) {
	target := strings.Replace(revwsBase, "\ta := 1\n", "    a := 1\n", 1)
	direct := newR77(t, func(r *r77Rig) { r.write("main.go", revwsBase) })
	tfwsWrite(direct, target)
	wa, wr := tfwsBlanks(direct.w.ReviewComposite())
	wantRows := strings.Join(tfwsPane(direct.w), "\n")

	r := newR77(t, func(r *r77Rig) { r.write("main.go", revwsBase) })
	tfwsWrite(r, strings.Replace(target, "    a := 1\n", "    a := 1 // x\n", 1))
	tfwsAt(r, "    a := 1 // x")
	for range len(" // x") {
		r.s.press(port.KeyBackspace, 0)
	}
	r.s.settle()
	if got := tfwsDoc(r); got != target {
		t.Fatalf("setup: %q", got)
	}
	ga, gr := tfwsBlanks(r.w.ReviewComposite())
	if strings.Join(ga, "|") != strings.Join(wa, "|") || strings.Join(gr, "|") != strings.Join(wr, "|") {
		t.Errorf("unsaved over a save: blanks drawn added %q removed %q; written directly: %q %q\nrows now:\n%s\nrows direct:\n%s",
			ga, gr, wa, wr, strings.Join(tfwsPane(r.w), "\n"), wantRows)
	}
}

// The builder's second exception: between a disk write and the tab taking
// it in, the item is a copy. Promise 2 still holds for it: the owner's
// tab-only line is not drawn as the escape "+\t".
func TestRevWSDiskNotYetInShowsNoEscapes(t *testing.T) {
	r := newR77(t, func(r *r77Rig) { r.write("main.go", tfwsBase) })
	r.write("main.go", tfwsTab)
	r.reload()
	all := tfwsNoRaw(t, r.w, "disk not yet in")
	revwsNoEscapes(t, all, "disk not yet in")
}

// revwsLoop is g84Loop's route with f.txt going from old to new.
func revwsLoop(t *testing.T, old, new string) (*Loop, *surface, *g84Port) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "top")
	if _, err := NewScratchWorkspace(root, map[string]string{"f.txt": old}); err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := &g84Port{}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "f.txt", Font: testFont(), Port: p, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	p.root = root
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	write(new)
	l.W.checkDisk()
	s.until("the edit", func() bool {
		return l.W.DocumentOf("f.txt").Buf.Snapshot().Text().String() == new && len(l.W.ReviewItems()) > 0
	})
	s.settle()
	return l, s, p
}

// R84 on a whitespace-only row: a comment on an added line of trailing
// spaces, and on a removed one, reaches the harness with that line and its
// real bytes (never a mark, never an escape).
func TestRevWSCommentOnAWhitespaceRow(t *testing.T) {
	for _, c := range []struct {
		name, old, new, needle, quote string
		removed                       bool
	}{
		{"added trailing spaces", "one\ntwo\nthree\n", "one\ntwo  \nthree\n", "two", "two  ", false},
		{"removed trailing spaces", "one\ntwo  \nthree\n", "one\ntwo\nthree\n", "two", "two  \n", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, s, p := revwsLoop(t, c.old, c.new)
			d := s.driver()
			if c.removed {
				at, ok := l.W.CodeRemovedPoint(c.needle)
				if !ok {
					t.Fatalf("the removed row is not painted:\n%s", strings.Join(tfwsPane(l.W), "\n"))
				}
				l.W.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
				l.W.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
			} else {
				if err := l.W.CodeGoTo(s.h, c.needle); err != nil {
					t.Fatalf("%v\n%s", err, strings.Join(tfwsPane(l.W), "\n"))
				}
				s.frame()
				l.W.Run(s.h, CmdComment)
			}
			s.frame()
			if !l.W.Composing() {
				t.Fatalf("no box: %q", l.W.Message())
			}
			d.Type("the words")
			d.Press("ctrl-alt-enter")
			s.until("the hand-over", func() bool { return len(p.prompts()) == 1 })
			it := p.prompts()[0].Items[0]
			want := comments.Lines{First: 2, Last: 2}
			got := it.Now
			if c.removed {
				got = it.Anchor.Lines
			}
			if got != want || it.Anchor.Quote != c.quote {
				t.Errorf("on %v quote %q, want %v %q", got, it.Anchor.Quote, want, c.quote)
			}
		})
	}
}
