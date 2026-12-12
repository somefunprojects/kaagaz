package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

var keyValue = regexp.MustCompile(`(^|\s)[a-z0-9]+=\S`)

// R77, promises 9 and 10, in every scene of the demo (dt -shots): every row
// of the composite, in view or not, none is a key=value line of the
// document.
func TestR77NoKeyValueLineInAnyScene(t *testing.T) {
	l, o := newLoop(t)
	closed := false
	defer func() {
		if !closed {
			l.Close()
		}
	}()
	s := newSurface(t, l.W)
	scenes := 0
	scan := func(scene string) {
		scenes++
		for _, row := range heads(l.W) {
			if keyValue.MatchString(row) {
				t.Errorf("%s: %q", scene, row)
			}
		}
	}
	l.W.Play(DemoScript(l), time.Nanosecond)
	for end := time.Now().Add(90 * time.Second); ; {
		s.frame()
		if name := l.W.TakeShot(); name != "" {
			scan(name)
		}
		if done, err := l.W.ScriptState(); done {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("the script did not end")
		}
		time.Sleep(time.Millisecond)
	}
	s.settle()
	closed = true
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	l = again
	s = newSurface(t, l.W)
	s.settle()
	scan("after-restart")
	if scenes < 10 {
		t.Fatalf("premise: %d scenes", scenes)
	}
}

// A fact line that repeats the item's path is behind More: not required,
// never seen, accounted for; a fact that says more stays.
func TestR77PathOnlyFactsAreBehindMore(t *testing.T) {
	for _, name := range []string{"calc.go", "größe 文.go"} {
		t.Run(name, func(t *testing.T) {
			const old = "package main\n\nfunc sum() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\te := 5\n\treturn a + b + c + d + e\n}\n"
			r := newR77(t, func(r *r77Rig) { r.write(name, old) })
			r.write(name, strings.NewReplacer("a := 1", "a := 10", "e := 5", "e := 50").Replace(old))
			r.reload()
			w, s := r.w, r.s
			w.codeAction(s.h, 0, reviewcomp.ActDismiss)
			s.size.Y = 4000
			w.setFocus(s.h, paneRight)
			s.settle()
			it := w.rv.shown.Items[0]
			var moved []string
			for _, l := range it.Lines() {
				if l.Kind == reviewdoc.LineMeta && it.BehindMore(l) {
					moved = append(moved, strings.TrimSpace(l.Text))
				}
			}
			if len(moved) < 2 {
				t.Fatal("premise: one hunk")
			}
			for _, l := range heads(w) {
				if keyValue.MatchString(l) {
					t.Errorf("in the default view: %q", l)
				}
			}
			// (R115: the paint record and receipt checks are gone)

			r.toggle()
			all := heads(w) // in plain words (no raw form): "changed lines"
			if n := len(slices.DeleteFunc(slices.Clone(all), func(h string) bool { return h != "changed lines" })); n != len(moved) {
				t.Errorf("not behind More: %q, %d rows of them under it: %q", moved, n, all)
			}
		})
	}
}

// Every other fact stays, and is still required for "reviewed".
func TestR77AFactThatSaysMoreStays(t *testing.T) {
	r := newR77(t, nil)
	if err := os.Chmod(filepath.Join(r.o.Root, "f0.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.reload()
	w := r.w
	it := w.rv.shown.Items[0]
	for _, l := range it.Lines() {
		if l.Kind != reviewdoc.LineMeta {
			continue
		}
		if it.BehindMore(l) || !slices.Contains(heads(w), "mode 100644 → 100755") { // in plain words (no raw form)
			t.Errorf("a fact is gone from the default view: %q", l.Text)
		}
	}
	for _, text := range []string{
		"hunk path=other.txt", "hunk path=f0.txt mode=100644→100755", "hunk path=f0.txt from=old.txt", "eol path=f0.txt", "hunk path=f0.txt detail=x",
	} {
		if it.BehindMore(reviewdoc.Line{Kind: reviewdoc.LineMeta, Text: "    " + text}) {
			t.Errorf("behind More: %q", text)
		}
	}
}
