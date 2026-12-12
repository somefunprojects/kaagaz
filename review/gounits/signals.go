package gounits

import (
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// Signal is one thing a unit does (note 02 B4, tier 1). Suspect signals
// promote the unit to the first lane; the others only add points.
type Signal struct {
	Signal   string
	Suspect  bool
	Points   int
	Evidence string
}

// The signals, by name. review/reviewdoc shows them as reasons and its
// checker re-derives them with its own token scan.
const (
	SigAPI         = "exported API change"
	SigNewExported = "new exported symbol"
	SigRemoved     = "declaration removed (deletion of behaviour)"
	SigUnexported  = "unexported signature or declaration changed"
	// SigErrHandling: a statement of an error path of a declaration changed
	// or is gone, or an error is newly assigned to blank (errpath.go). One
	// rule for the class (ruling R36); SigErrRemoved is its earlier name,
	// kept for callers. SigErrAdded: statements gained, none lost.
	SigErrHandling  = "error handling changed"
	SigErrRemoved   = SigErrHandling
	SigErrAdded     = "error handling added"
	SigPanic        = "panic or recover changed"
	SigControl      = "control flow changed"
	SigConcurrency  = "concurrency changed"
	SigTestWeakened = "test weakened: assertions removed"
	SigToolComment  = "comment read by a tool changed (directive, build constraint, cgo, linter, export)"
)

// Unit is what one review unit of a Go file is and does.
type Unit struct {
	// Decls are the keys of the declarations the unit's hunks touch, base
	// side first, each once ("func (T) Parse", "type Config", "package").
	Decls []string
	// Names are the names those declarations declare (for a name index).
	Names   []string
	Signals []Signal
}

// UnitHead is the signature line of a unit's declaration when decls names one
// ungrouped declaration (new side, or base side when deleted), else "".
func (a *Analysis) UnitHead(decls []string) string {
	if a == nil || a.Problem != "" || len(decls) != 1 {
		return ""
	}
	if nd := a.New.byKey(decls[0]); nd != nil {
		return nd.Head
	}
	if od := a.Old.byKey(decls[0]); od != nil {
		return od.Head
	}
	return ""
}

// Unit analyses the unit made of hunks (its changes' hunks, of this file).
// test says the file is a test file.
func (a *Analysis) Unit(hunks []diffcore.Hunk, test bool) Unit {
	var u Unit
	if a == nil || a.Problem != "" {
		return u
	}
	// keys and names in order of first occurrence; the sets only answer
	// "seen", so a unit of n keys costs n, not n².
	var keys []string
	seenKey := map[string]bool{}
	add := func(s *Side, r func(diffcore.Hunk) (int, int)) {
		if s == nil {
			return
		}
		for _, h := range hunks {
			st, en := r(h)
			for _, sg := range s.segs(bytetext.LineRange{Start: st, End: en}) {
				if !seenKey[sg.key] {
					seenKey[sg.key] = true
					keys = append(keys, sg.key)
				}
			}
		}
	}
	add(a.Old, func(h diffcore.Hunk) (int, int) { return h.Base.Start, h.Base.End })
	add(a.New, func(h diffcore.Hunk) (int, int) { return h.Target.Start, h.Target.End })
	u.Decls = keys
	var oldNodes, newNodes []ast.Node
	seenName := map[string]bool{}
	for _, k := range keys {
		od, nd := a.Old.byKey(k), a.New.byKey(k)
		for _, d := range []*Decl{od, nd} {
			if d != nil {
				for _, n := range d.Names {
					if !seenName[n] {
						seenName[n] = true
						u.Names = append(u.Names, n)
					}
				}
			}
		}
		if od != nil && od.node != nil {
			oldNodes = append(oldNodes, od.node)
		}
		if nd != nil && nd.node != nil {
			newNodes = append(newNodes, nd.node)
		}
		switch {
		case od != nil && nd != nil:
			if od.Sig == nd.Sig || od.Kind == "import" || od.Kind == "package" {
				break
			}
			if (od.Exported || nd.Exported) && !test {
				u.Signals = append(u.Signals, Signal{SigAPI, true, 80, k + ": its interface changed"})
			} else {
				u.Signals = append(u.Signals, Signal{SigUnexported, false, 30, k})
			}
		case od != nil && od.Kind != "import" && od.Kind != "package":
			u.Signals = append(u.Signals, Signal{SigRemoved, true, 60, k})
			if od.Exported && !test {
				u.Signals = append(u.Signals, Signal{SigAPI, true, 80, k + " removed"})
			}
		case nd != nil && nd.Exported && !test && nd.Kind != "import" && nd.Kind != "package":
			u.Signals = append(u.Signals, Signal{SigNewExported, true, 40, k})
		}
	}
	oc, nc := countNodes(oldNodes), countNodes(newNodes)
	// Error handling, as a class (ruling R36): the tokens of the error
	// paths of each declaration the unit changes, both sides (errpath.go).
	var errSig Signal
	for _, k := range keys {
		od, nd := a.Old.byKey(k), a.New.byKey(k)
		if od == nil || nd == nil || od.node == nil || nd.node == nil || od.Kind == "import" {
			continue // new or removed code: read whole, or said by SigRemoved
		}
		if sig, suspect, ev := errChange(a.Old.region(od), a.New.region(nd)); suspect {
			errSig = Signal{sig, true, 80, k + ": " + ev}
			break
		} else if sig != "" && errSig.Signal == "" {
			errSig = Signal{sig, false, 20, k + ": " + ev}
		}
	}
	if errSig.Signal != "" {
		u.Signals = append(u.Signals, errSig)
	}
	if oc.panics != nc.panics {
		u.Signals = append(u.Signals, Signal{SigPanic, false, 30, fmt.Sprintf("%d → %d calls", oc.panics, nc.panics)})
	}
	if d := diffCounts(oc.control, nc.control); d != "" {
		u.Signals = append(u.Signals, Signal{SigControl, false, 30, d})
	}
	if oc.conc != nc.conc {
		u.Signals = append(u.Signals, Signal{SigConcurrency, false, 40, fmt.Sprintf("%d → %d goroutine, channel, select or sync/atomic uses", oc.conc, nc.conc)})
	}
	if test && oc.asserts > nc.asserts {
		u.Signals = append(u.Signals, Signal{SigTestWeakened, true, 80, fmt.Sprintf("%d → %d calls of Error, Errorf, Fatal, Fatalf, Fail, FailNow on a testing.T, B, F or TB parameter", oc.asserts, nc.asserts)})
	}
	// Comments a tool is known to read, on either side (toolcomments.go): a
	// change to one is a suspicion. The list is coarse and only promotes; no
	// demotion rests on it (see below).
	if tool := a.toolCommentChange(keys); tool != "" {
		u.Signals = append(u.Signals, Signal{SigToolComment, true, 70, tool})
	}
	return u
}

// counts are what a set of declarations holds, by AST.
type counts struct {
	panics, conc, asserts int
	control               map[string]int
}

// ErrLike reports whether an identifier names an error by convention: err,
// errs, Err, error, errors (the type and the package), err or Err followed
// by an upper-case letter, a digit or "_" (errFoo, err2, ErrFoo), and a
// name ending in Err or Errs after something (fooErr). A word that merely
// starts with err (errand, errata, erroneous) is no error.
func ErrLike(name string) bool {
	switch name {
	case "err", "errs", "Err", "error", "errors":
		return true
	}
	if rest, ok := strings.CutPrefix(name, "err"); ok || strings.HasPrefix(name, "Err") {
		if !ok {
			rest = name[3:]
		}
		if r := rest[0]; 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || r == '_' {
			return true
		}
	}
	for _, s := range []string{"Err", "Errs"} {
		if len(name) > len(s) && strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// Assertions are the methods of testing.TB whose removal weakens a test.
var Assertions = []string{"Error", "Errorf", "Fatal", "Fatalf", "Fail", "FailNow"}

func countNodes(nodes []ast.Node) counts {
	c := counts{control: map[string]int{}}
	for _, n := range nodes {
		c.asserts += assertCalls(n)
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				switch f := n.Fun.(type) {
				case *ast.Ident:
					if f.Name == "panic" || f.Name == "recover" {
						c.panics++
					}
				}
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok && (x.Name == "sync" || x.Name == "atomic") {
					c.conc++
				}
			case *ast.GoStmt:
				c.conc++
			case *ast.ChanType:
				c.conc++
				if n.Dir != ast.SEND|ast.RECV {
					c.conc++ // the arrow
				}
			case *ast.SendStmt:
				c.conc++
			case *ast.UnaryExpr:
				if n.Op == token.ARROW {
					c.conc++
				}
			case *ast.SelectStmt:
				c.conc++
				c.control["select"]++
			case *ast.IfStmt:
				c.control["if"]++
			case *ast.ForStmt, *ast.RangeStmt:
				c.control["for"]++
			case *ast.SwitchStmt, *ast.TypeSwitchStmt:
				c.control["switch"]++
			case *ast.ReturnStmt:
				c.control["return"]++
			case *ast.DeferStmt:
				c.control["defer"]++
			case *ast.BranchStmt:
				c.control[n.Tok.String()]++
			case *ast.CaseClause:
				if n.List == nil {
					c.control["default"]++
				} else {
					c.control["case"]++
				}
			case *ast.CommClause:
				if n.Comm == nil {
					c.control["default"]++
				} else {
					c.control["case"]++
				}
			}
			return true
		})
	}
	return c
}

// assertCalls counts the calls of an assertion (Assertions) on a
// parameter declared *testing.T, *testing.B, *testing.F or testing.TB, in
// scope at the call (the enclosing functions' such parameters). A call
// is counted once, whatever its arguments hold: err.Error() inside
// t.Fatal's arguments, or anywhere, is the error's method, no assertion.
// It may miss an assertion made through another receiver (a helper's
// field, an aliased import); it never counts what is not one.
func assertCalls(n ast.Node) int {
	isTB := func(e ast.Expr) bool {
		if st, ok := e.(*ast.StarExpr); ok {
			e = st.X
			if sel, ok := e.(*ast.SelectorExpr); ok {
				return isIdent(sel.X, "testing") && (sel.Sel.Name == "T" || sel.Sel.Name == "B" || sel.Sel.Name == "F")
			}
			return false
		}
		sel, ok := e.(*ast.SelectorExpr)
		return ok && isIdent(sel.X, "testing") && sel.Sel.Name == "TB"
	}
	count := 0
	var walk func(n ast.Node, tb map[string]bool)
	walk = func(root ast.Node, tb map[string]bool) {
		ast.Inspect(root, func(n ast.Node) bool {
			var ft *ast.FuncType
			var body *ast.BlockStmt
			switch f := n.(type) {
			case *ast.FuncDecl:
				ft, body = f.Type, f.Body
			case *ast.FuncLit:
				ft, body = f.Type, f.Body
			case *ast.CallExpr:
				if sel, ok := f.Fun.(*ast.SelectorExpr); ok && slices.Contains(Assertions, sel.Sel.Name) {
					if x, ok := sel.X.(*ast.Ident); ok && tb[x.Name] {
						count++
					}
				}
				return true
			default:
				return true
			}
			if body == nil {
				return false
			}
			inner := maps.Clone(tb)
			if inner == nil {
				inner = map[string]bool{}
			}
			if ft.Params != nil {
				for _, p := range ft.Params.List {
					for _, name := range p.Names {
						if isTB(p.Type) {
							inner[name.Name] = true
						} else {
							delete(inner, name.Name)
						}
					}
				}
			}
			walk(body, inner)
			return false
		})
	}
	walk(n, nil)
	return count
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// ControlKeywords are the keywords whose counts make "control flow
// changed".
var ControlKeywords = []string{"if", "for", "switch", "select", "return", "defer", "goto", "break", "continue", "fallthrough", "case", "default"}

func diffCounts(a, b map[string]int) string {
	var parts []string
	for _, k := range ControlKeywords {
		if a[k] != b[k] {
			parts = append(parts, fmt.Sprintf("%s %d → %d", k, a[k], b[k]))
		}
	}
	return strings.Join(parts, ", ")
}
