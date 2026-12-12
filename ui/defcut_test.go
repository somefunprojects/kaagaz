package ui

import (
	"context"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/wire"
)

func cutWord(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// cutLines are long lines of every width of character: alone, mixed, with
// combining marks, names and references at each alignment, and with words
// and paths longer than the window (refWindow either side).
func cutLines() map[string]string {
	out := map[string]string{}
	for name, ch := range map[string]string{"1": ".", "2": "§", "3": "—", "4": "🙂", "marks": "ȩ́ ", "mixed": ".§—🙂é ", "crlf": "—"} {
		pad := strings.Repeat(ch, 700/len(ch))
		s := pad + " Helper " + pad + " b.go:3 x" + pad + " noḿ_2 " + pad
		for i, lead := range []string{"", "x", "xx", "xxx"} {
			l := "first\n" + lead + s
			if name == "crlf" {
				l += "\r"
			}
			out[name+"/"+string(rune('0'+i))] = l + "\nlast"
		}
	}
	for name, ch := range map[string]string{"name 1": "a", "name 2": "é", "name 3": "界", "name 4": "𐐀", "name marks": "é"} {
		out[name] = "first\n" + strings.Repeat(ch, 900/len(ch)) + " Helper\nlast"
	}
	out["path"] = "first\n" + strings.Repeat("dir/", 220) + "b.go:3\nlast"
	for _, n := range []int{245, 246, 247, 248, 249, 250, 251, 252} { // the window's edge in the line number, at each place
		out["line number/"+string(rune('a'+n-245))] = "first\n" + strings.Repeat("x", n) + ".go:1234-5678" + " tail\nlast"
	}
	out["empty"] = ""
	out["short"] = "é\r\n\r\n🙂"
	return out
}

// At every byte, inside a character too: no panic, and no name or
// reference that is not whole in the line. One shorter than the window is
// always found.
func TestCaretWindowAtEveryByte(t *testing.T) {
	w, _, _ := gatedWorkspace(t, map[string]string{"a.go": "package a\n"})
	for name, s := range cutLines() {
		t.Run(name, func(t *testing.T) {
			text := rope.FromString(s)
			for off := 0; off <= text.Len(); off++ {
				ln := text.OffsetToPoint(off).Line
				ls := text.LineStart(ln)
				line := s[ls:text.LineEnd(ln)]
				col := min(off-ls, len(line))

				got, at, ok := nameAt(text, off)
				if ok {
					a, b := at-ls, at-ls+len(got)
					if a < 0 || b > len(line) || line[a:b] != got || col < a || col > b {
						t.Fatalf("offset %d: %q at %d is not at the caret", off, got, at)
					}
					before, n := utf8.DecodeLastRuneInString(line[:a])
					after, m := utf8.DecodeRuneInString(line[b:])
					if n > 0 && cutWord(before) || m > 0 && cutWord(after) {
						t.Fatalf("offset %d: a %d-byte piece of a longer name given as the name", off, len(got))
					}
				}
				for _, want := range []string{"Helper", "noḿ_2"} {
					if i := strings.Index(line, want); i >= 0 && col >= i && col <= i+len(want) && (!ok || got != want) {
						t.Fatalf("offset %d: in %q, got %q, %v", off, want, got, ok)
					}
				}

				ref, rok := w.findRef(text, off)
				if rok {
					whole := false
					all, _ := wire.ExtractRefs(line)
					for _, r := range all {
						whole = whole || r.String() == ref.String()
					}
					if !whole {
						t.Fatalf("offset %d: reference %.80q is not in the line", off, ref.String())
					}
				}
				if i := strings.Index(line, "b.go:3 "); i >= 0 && col >= i && col <= i+len("b.go:3") && (!rok || ref.String() != "b.go:3") {
					t.Fatalf("offset %d: in b.go:3, got %q, %v", off, ref.String(), rok)
				}
			}
		})
	}
}

// The caret alone in such a line, no key: frames are painted with no
// panic, with a lookup service (the strip asks nameAt and findRef) and
// without, in the file pane and in a multibuffer, and in a line long
// enough that the view windows it too.
func TestFramesWithCaretInALongMultiByteLine(t *testing.T) {
	mixed := strings.Repeat(".§—🙂é ", 90)
	for name, c := range map[string]struct {
		line       string
		lookup, mb bool
		step       int
	}{
		"file":           {line: mixed, step: 1},
		"file, lookups":  {line: mixed, lookup: true, step: 1},
		"multibuffer":    {line: mixed, lookup: true, mb: true, step: 3},
		"very long line": {line: strings.Repeat(mixed, 6), lookup: true, step: 37},
	} {
		t.Run(name, func(t *testing.T) {
			src := "package a\n" + c.line + " Helper\n"
			w, _, s := gatedWorkspace(t, map[string]string{"a.go": src})
			w.cfg.Strict = false // counted, as the live editor counts them
			if c.lookup {
				w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) { return wire.LookupResult{}, nil })
			}
			ed := w.FileEditor()
			if c.mb {
				if err := w.OpenMultibuffer(s.h, []string{"a.go:1-2"}); err != nil {
					t.Fatal(err)
				}
				s.settle()
				if err := w.MultibufferGoTo(s.h, "package"); err != nil {
					t.Fatal(err)
				}
				_, ed = w.MultibufferList().Focused()
			}
			from := strings.Index(src, "\n") + 1
			for off := from; off <= len(src); off += c.step {
				if !utf8.RuneStart(append([]byte(src), 0)[off]) {
					continue // the editor's caret is only ever between characters
				}
				ed.SelectRange(s.h, off, off)
				s.frame()
				if n, last := w.Panics(); n > 0 {
					t.Fatalf("caret at %d: the frame panicked: %s", off, last)
				}
			}
		})
	}
}
