package view

import (
	"bytes"
	"strings"
	"unicode"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// The file pane's outline (DECISIONS "Outline"): the top-level
// declarations of a Go file's current text, from the document's memo (the
// one the sticky header reads), for the header's last crumb and its list.

// OutlineEntry is a top-level func, method, type, var or const of a Go
// file (one per spec of a group).
type OutlineEntry struct {
	Label string // "func Width", "func (T) Width", "type Box", "var a, b"
	Off   int    // the start of its keyword's line (a grouped spec's own line)
}

// Outline returns the top-level declarations of the current text, in file
// order, with the revision they are of and the index of the one whose
// lines hold the main caret (-1: none). ok is false for a file that is
// not Go, one past godecl.MaxBytes, or during a frame. ready is false
// while a big text's parse runs elsewhere (godecl.Memo.Try, started here;
// a frame is asked for when it ends): no entries until then.
func (e *Editor) Outline() (es []OutlineEntry, rev buffer.Rev, at int, ready, ok bool) {
	if !e.goText() {
		return nil, 0, -1, false, false
	}
	if _, _, ready = e.tryDecl(0); !ready {
		return nil, e.rev, -1, false, true
	}
	ds := e.Doc.decls.All(uint64(e.rev), e.textBytes) // held: Try answered for this revision
	at = -1
	if d, in := godecl.Enclosing(ds, e.caretLine()); in {
		for i := range ds {
			if ds[i] == d {
				at = i
			}
		}
	}
	es = make([]OutlineEntry, len(ds))
	for i, d := range ds {
		es[i] = OutlineEntry{e.declLabel(d), e.text.LineStart(d.Line)}
	}
	return es, e.rev, at, true, true
}

// DeclAtCaret returns the label of the top-level declaration of the
// current text whose lines hold the main caret (none on its doc comment),
// none while a big text's parse runs elsewhere (never another revision's).
func (e *Editor) DeclAtCaret() (string, bool) {
	if !e.goText() {
		return "", false
	}
	d, ok, _ := e.tryDecl(e.caretLine())
	if !ok {
		return "", false
	}
	return e.declLabel(d), true
}

// goText brings the editor to the current text and reports whether it is
// a Go file's that the memo reads.
func (e *Editor) goText() bool {
	if e.inFrame || e.Doc == nil || !IsGo(e.Doc.Path) {
		return false
	}
	e.sync()
	return e.snap != nil && e.snap.Rev() == e.rev && e.text.Len() <= godecl.MaxBytes
}

// tryDecl asks the memo for the declaration holding line of the current
// text, as the sticky header does: a big text is parsed elsewhere.
func (e *Editor) tryDecl(line int) (godecl.Decl, bool, bool) {
	r := e.snap.Text() // a snapshot's text never changes: a parse elsewhere may read it
	return e.Doc.decls.Try(uint64(e.rev), r.Len(), func() []byte {
		var b bytes.Buffer
		b.Grow(r.Len())
		r.WriteTo(&b)
		return b.Bytes()
	}, line, e.parseElsewhere)
}

func (e *Editor) caretLine() int { return e.text.OffsetToPoint(e.sel.Main().Head).Line }

func (e *Editor) textBytes() []byte {
	var b bytes.Buffer
	b.Grow(e.text.Len())
	e.text.WriteTo(&b)
	return b.Bytes()
}

// declLabel names d as the outline shows it: a method with its receiver's
// type, read from the func line ("…" when it is not all there).
func (e *Editor) declLabel(d godecl.Decl) string {
	switch d.Kind {
	case "type", "var", "const":
		return strings.TrimSpace(d.Kind + " " + d.Name)
	case "method":
		return "func (" + recvType(e.text.Line(d.Line).String()) + ") " + d.Name
	}
	return "func " + d.Name
}

// recvType is the receiver's type name on a method's func line, without
// its star or type parameters: "Box" for "func (b *Box[K]) Width()".
func recvType(line string) string {
	_, rest, _ := strings.Cut(line, "func")
	rest = strings.TrimLeft(rest, " \t")
	if !strings.HasPrefix(rest, "(") {
		return "…"
	}
	inner, ok := "", false
	depth := 0
	for i, c := range rest {
		switch c {
		case '(', '[':
			depth++
		case ')', ']':
			if depth--; depth == 0 {
				inner, ok = rest[1:i], true
			}
		}
		if ok {
			break
		}
	}
	inner, _, _ = strings.Cut(inner, "[")
	fs := strings.Fields(strings.ReplaceAll(inner, "*", " "))
	if !ok || len(fs) == 0 {
		return "…"
	}
	t := fs[len(fs)-1]
	for _, c := range t {
		if c != '_' && !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			return "…"
		}
	}
	return t
}
