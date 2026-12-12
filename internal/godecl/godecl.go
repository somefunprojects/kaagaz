// Package godecl finds the top-level declarations of a Go file and the line
// ranges they span, for views that need the structure of the text shown
// (the file pane's sticky function header; an outline next). It parses the
// whole text with go/parser and nothing else: no type checking, no imports
// followed.
//
// A file that does not parse gives the declarations before the first error
// and nothing past it: a declaration the parser recovered after an error
// may be misread, and none is better than a wrong one. With an error, a
// declaration counts only if it ended before the error and the next one
// began no later than it: then the parser closed it at its own end, not at
// a token it gave up on (a missing brace closes a func at the end of the
// file, or a struct at the next func).
//
// Lines are lines of the text, split at '\n': //line directives are not
// followed.
package godecl

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"sort"
	"strings"
	"sync"
)

// MaxBytes is the largest file looked at: a bigger one has no declarations
// here.
const MaxBytes = 8 << 20

// SyncBytes is the largest text Try parses on the caller's goroutine (about
// a millisecond); a bigger one is parsed elsewhere. A var for tests.
var SyncBytes = 48 << 10

// window is not used (the memo parses whole texts). Tests written for an
// earlier, windowed memo set it.
var window = 1 << 10

// Decl is a top-level function, method, type, var or const declaration;
// in a parenthesised group, each spec is one.
type Decl struct {
	Kind string // "func", "method", "type", "var" or "const"
	Name string // the names it declares, ", " between (a func's one)
	// Line is the line of the func, type, var or const keyword (never its
	// doc comment), or of a grouped spec's first token; End its last line;
	// 0-based, lines split at '\n'.
	Line, End int
}

// Parse returns the top-level function, method, type, var and const
// declarations of src (one per spec of a group), in file order.
func Parse(src []byte) []Decl {
	if len(src) > MaxBytes {
		return nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution|parser.AllErrors) // AllErrors: past 10 errors go/parser returns an empty file
	if f == nil || fset.File(f.Pos()) == nil {
		return nil
	}
	tf := fset.File(f.Pos())
	stop := len(src) + 1
	if el, ok := err.(scanner.ErrorList); ok {
		for _, e := range el {
			stop = min(stop, e.Pos.Offset)
		}
	} else if err != nil {
		return nil
	}
	line := func(p token.Pos) int { return tf.PositionFor(p, false).Line - 1 } // not //line's
	var ds []Decl
	for i, d := range f.Decls {
		if err != nil && (i+1 == len(f.Decls) || tf.Offset(f.Decls[i+1].Pos()) > stop || tf.Offset(d.End()) >= stop) {
			break // its end is not known to be its own
		}
		switch d := d.(type) {
		case *ast.FuncDecl:
			k := "func"
			if d.Recv != nil {
				k = "method"
			}
			ds = append(ds, Decl{Kind: k, Name: d.Name.Name, Line: line(d.Type.Func), End: line(d.End())})
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			k := d.Tok.String() // "type", "var" or "const"
			if !d.Lparen.IsValid() {
				if len(d.Specs) == 1 {
					ds = append(ds, Decl{Kind: k, Name: specName(d.Specs[0]), Line: line(d.TokPos), End: line(d.End())})
				}
				continue
			}
			// A group is one declaration per spec, each its own lines: the
			// keyword's line, the closing paren's and lines between specs
			// (blank, comments) are in none.
			for _, sp := range d.Specs {
				ds = append(ds, Decl{Kind: k, Name: specName(sp), Line: line(sp.Pos()), End: line(sp.End())})
			}
		}
	}
	return ds
}

// specName is the names a type, var or const spec declares, ", " between.
func specName(sp ast.Spec) string {
	switch sp := sp.(type) {
	case *ast.TypeSpec:
		return sp.Name.Name
	case *ast.ValueSpec:
		ns := make([]string, len(sp.Names))
		for i, n := range sp.Names {
			ns[i] = n.Name
		}
		return strings.Join(ns, ", ")
	}
	return ""
}

// Enclosing returns the declaration of ds (in file order) whose lines, from
// its keyword's line to its last, hold line; none where two do (one ends on
// the line the next begins on: which one holds a column is not known here).
func Enclosing(ds []Decl, line int) (Decl, bool) {
	i := sort.Search(len(ds), func(i int) bool { return ds[i].End >= line })
	if i < len(ds) && ds[i].Line <= line && (i+1 == len(ds) || ds[i+1].Line > line) {
		return ds[i], true
	}
	return Decl{}, false
}

// Memo holds the declarations of one revision of a document's text. It is
// safe for one asking goroutine and the parse Try runs elsewhere.
type Memo struct {
	mu      sync.Mutex
	rev     uint64 // the revision ds are of, if ok
	ok      bool
	ds      []Decl
	want    uint64        // the newest revision asked of a parse elsewhere
	src     func() []byte // its text
	running bool          // a parse elsewhere is under way
	dropped bool
}

// held is what the memo holds of revision rev. Called with mu.
func (m *Memo) held(rev uint64) ([]Decl, bool) {
	return m.ds, m.ok && m.rev == rev
}

func (m *Memo) set(rev uint64, ds []Decl) {
	m.rev, m.ok, m.ds = rev, true, ds
}

// get is the declarations of revision rev, parsed here if not held.
func (m *Memo) get(rev uint64, src func() []byte) []Decl {
	ds, ok := m.held(rev)
	if !ok {
		ds = Parse(src())
		m.set(rev, ds)
	}
	return ds
}

// Enclosing returns the declaration of revision rev (whose text src gives)
// whose lines hold line, parsing on this goroutine if need be. lineEnd is
// not used.
func (m *Memo) Enclosing(rev uint64, src func() []byte, line, lineEnd int) (Decl, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Enclosing(m.get(rev, src), line)
}

// All returns every declaration of revision rev that parses, parsing on
// this goroutine if need be.
func (m *Memo) All(rev uint64, src func() []byte) []Decl {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.get(rev, src)
}

// Ready reports whether the declarations of revision rev are known: Try
// then answers without parsing.
func (m *Memo) Ready(rev uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.held(rev)
	return ok
}

// Try is Enclosing without a parse of a big text on this goroutine. A text
// of n bytes up to SyncBytes is parsed here; a bigger one by start, which
// runs the function it is given elsewhere (src must be safe to call there)
// and asks for a frame when it returns. Until revision rev is parsed,
// ready is false: no answer (absent, never another revision's). One parse
// runs at a time; it goes on to the newest revision asked, and a result of
// an older one is dropped.
func (m *Memo) Try(rev uint64, n int, src func() []byte, line int, start func(parse func())) (d Decl, ok, ready bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ds, held := m.held(rev); held {
		d, ok = Enclosing(ds, line)
		return d, ok, true
	}
	if n <= SyncBytes {
		d, ok = Enclosing(m.get(rev, src), line)
		return d, ok, true
	}
	if rev > m.want || !m.running {
		m.want, m.src = rev, src
	}
	if !m.running && !m.dropped {
		m.running = true
		start(m.parseNewest)
	}
	return Decl{}, false, false
}

// parseNewest parses the newest revision asked until none newer is.
func (m *Memo) parseNewest() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for !m.dropped {
		rev, src := m.want, m.src
		m.mu.Unlock()
		ds := Parse(src())
		m.mu.Lock()
		if m.dropped || rev != m.want {
			continue // a newer revision was asked meanwhile: this one is not wanted
		}
		m.set(rev, ds)
		break
	}
	m.running, m.src = false, nil
}

// Held reports the revision the memo holds, if any.
func (m *Memo) Held() (rev uint64, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rev, m.ok
}

// Drop forgets what the memo holds; a parse under way ends without keeping
// anything, and no other starts.
func (m *Memo) Drop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ok, m.ds, m.src, m.dropped = false, nil, nil, true
}
