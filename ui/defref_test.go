package ui

// rev-calib promise 5, attacked: the reference under the caret is a whole
// one of the line's, at each end of the window and of the line.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestReferenceUnderTheCaretIsWhole(t *testing.T) {
	w, _, _ := gatedWorkspace(t, map[string]string{"a.go": "package a\n"})
	type at struct {
		from, to int
		ref      string
	}
	type built struct {
		text string
		refs []at
	}
	build := func(parts ...string) built { // refs are the odd parts
		var b built
		for i, p := range parts {
			if i%2 == 1 {
				b.refs = append(b.refs, at{len(b.text), len(b.text) + len(p), p})
			}
			b.text += p
		}
		return b
	}
	lines := []built{
		build("see ", "b.go:1", " and ", "b.go:12"),
		build("see ", "b.go:12", " and ", "b.go:1"),
		build("see ", "b.go:3", " and ", "dir/b.go:3"),
		build("", "dir/b.go:3", " ", "b.go:3"),
		build("", "b.go:3-5", " and ", "b.go:3", " here"),
		build("", "b.go:3", " and ", "b.go:3-5"),
		build("(", "a.go:1", ")(", "a.go:10", ")[", "a.go:100-200", "]"),
		build("é—🙂 ", "b.go:7", "\t", "x/b.go:7-9", " — end"),
		build("'", "b.go:2", "' `", "b.go:20", "` \"", "b.go:200", "\""),
		build("", "b.go:1", "\r"),
		build("", "b.go:007", " ", "b.go:70"),
	}
	long := strings.Repeat("d/", 123) + "xx.go"
	for n := 238; n <= 262; n++ { // the window's edge at each place of a reference, either side
		for _, r := range []string{"b.go:1-15", "b.go:15", "dir/b.go:3"} {
			fill := strings.Repeat(".", n-1) + " "
			wide := strings.Repeat("—", n/3) + " "
			lines = append(lines,
				build("", "a.go:9", fill, r),
				build(fill, r, " tail"),
				build(fill, r, fill, "a.go:9"),
				build(wide, r, wide))
		}
	}
	for pad := range 10 {
		p := strings.Repeat("e", pad) + long
		lines = append(lines, build("", p+":1-15", " tail"), build("", p+":15"), build("x ", p+":123"))
	}
	same := func(got wire.Ref, want string) bool {
		r, err := wire.ParseRef(want)
		return err == nil && got.String() == r.String()
	}
	for _, l := range lines {
		for _, shape := range []string{"", "first\n", "first\r\n"} {
			doc := shape + l.text
			if shape != "" {
				doc += "\nlast b.go:999"
			}
			text := rope.FromString(doc)
			// -short: a long line at the places where the answer can change, the
			// ends of each reference and of a window that has one at its edge
			edge := func(off int) bool {
				if off%41 == 0 || off >= len(l.text)-3 {
					return true
				}
				for _, r := range l.refs {
					for _, e := range [...]int{r.from, r.to} {
						if d := max(off-e, e-off); d <= 3 || d >= refWindow-3 && d <= refWindow+3 {
							return true
						}
					}
				}
				return false
			}
			for off := 0; off <= len(l.text); off++ {
				if testing.Short() && len(l.text) > 100 && (shape == "first\n" || !edge(off)) {
					continue
				}
				got, ok := w.findRef(text, len(shape)+off)
				var in *at
				for i := range l.refs {
					if off >= l.refs[i].from && off <= l.refs[i].to {
						in = &l.refs[i]
						break
					}
				}
				switch {
				case in != nil && (ok || len(in.ref) < 120):
					if !ok || !same(got, in.ref) {
						t.Fatalf("caret %d in %q of %.90q: given %q, %v", off, in.ref, l.text, got.String(), ok)
					}
				case in == nil && ok:
					whole := false
					for _, r := range l.refs {
						whole = whole || same(got, r.ref)
					}
					if !whole || len(l.refs) != 1 && len(l.text) > 2*refWindow {
						t.Fatalf("caret %d outside of %.90q: given %q", off, l.text, got.String())
					}
				}
			}
		}
	}
}

func TestReferenceFollowedBeforeTheNextFrame(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": "package a\n// see b.go:1 and b.go:12\n",
		"b.go": strings.Repeat("// line\n", 20),
	})
	text := "package a\n// see b.go:1 and b.go:12\n"
	at := strings.Index(text, "b.go:12") + 2
	w.FileEditor().SelectRange(s.h, at, at)
	if !w.Run(s.h, CmdFollow) { // no frame since the caret moved
		t.Fatal("no follow")
	}
	s.settle()
	if ln := w.cur.doc.Buf.Snapshot().Text().OffsetToPoint(w.cur.ed.Selections().Main().From()).Line + 1; w.cur.path != "b.go" || ln != 12 {
		t.Fatalf("followed to %s:%d", w.cur.path, ln)
	}
}
