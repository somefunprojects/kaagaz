// Command dropcheck fails when a Go program or a doc snippet drops the error of
// embed.Editor's or fyneembed.Pane's Close or Sleep (R95: they refuse, ErrUnsaved,
// ErrNotAsleep, and close nothing; a host that quits anyway loses the person's text).
//
// The error is followed by type, from the call to what becomes of it. It is dropped when
// the call is a statement of its own (also after go and defer), is assigned to _ (also
// `var _ =` and `_, _ = a, b`), or is assigned to a variable that is then never read, or
// only compared with nil by an if whose body is empty (and has no else). "Read" is any use
// but being assigned to, assigned to _, or that empty check; a copy to another variable
// is followed, and a variable declared outside the function (or a named result) counts as
// read, since what happens to it is out of sight.
//
// The call is found by type, however it is spelled: on the watched type, on a promoted
// method, on an interface or a type parameter the watched type flows into in the same
// package (a value of the watched type assigned, passed, returned or converted to the
// interface type, or a generic function instantiated with it), and through a method value
// (`cl := e.Close; cl()`). That is an over-approximation by interface type, within one
// package; a flow across packages, or by a channel or a composite literal, is not seen.
//
// Every Go module under the root is type-checked with its tests and with the files of the
// other operating systems (scripts/internal/scanload), and so are the whole-file Go blocks
// (```go or ```golang) of every *.md that import a watched package.
//
// Allow-list: a comment on the call's line, `// close error checked elsewhere: WHY`, WHY
// not empty. Test files also have a baseline of tolerated drops, one line per call site
// (file, enclosing function, call), because the old ones are reviewers' tests that are not
// edited. A watched type with no call at all in what was scanned fails the run: it moved
// or was renamed and the scan would pass empty (failure class 7).
//
//	go run ./scripts/dropcheck [-root DIR] [-watch pkg.Type,...] [-tests=false] [-docs=false] [-strict]
//	                           [-baseline FILE] [-write-baseline]
//
// -strict also fails on type errors and unloadable packages (they are listed always).
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/scripts/internal/scanload"
)

const defaultWatch = "github.com/somefunprojects/kaagaz/embed.Editor,github.com/somefunprojects/kaagaz/embed/fyne.Pane"

var allowRe = regexp.MustCompile(`//\s*close error checked elsewhere:\s*\S`)

type finding struct {
	pos  string // file:line:col
	file string // relative to the root when under it
	fn   string // enclosing top-level function, "-" outside one
	call string // embed.Editor.Close, with ~iface, ~generic or ~methodvalue when found that way
}

func (f finding) key() string { return f.file + " " + f.fn + " " + f.call }

type scanner struct {
	watch    map[string]bool // "pkgpath.Type"
	seen     map[string]int  // calls seen per watched type, dropped or not
	findings map[string]finding
	allowed  int
	root     string
	out      io.Writer
}

func main() { os.Exit(run(os.Args[1:], os.Stdout)) }

// run is main with its arguments and output (the tests call it).
func run(args []string, out io.Writer) int {
	fs := flag.NewFlagSet("dropcheck", flag.ContinueOnError)
	fs.SetOutput(out)
	root := fs.String("root", ".", "directory to scan")
	watchF := fs.String("watch", defaultWatch, "comma-separated pkgpath.Type whose Close and Sleep must be checked")
	tests := fs.Bool("tests", true, "scan test files too")
	docs := fs.Bool("docs", true, "scan whole-file Go blocks of *.md")
	strict := fs.Bool("strict", false, "fail on type errors and unloadable packages too")
	baseline := fs.String("baseline", "", "drops tolerated in test files, one line per call site (default ROOT/scripts/check.dropcheck-tests if it exists)")
	writeBaseline := fs.Bool("write-baseline", false, "print the baseline lines for the drops now in test files, and exit 0")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	s := &scanner{watch: map[string]bool{}, seen: map[string]int{}, findings: map[string]finding{}, out: out}
	for _, w := range strings.Split(*watchF, ",") {
		if w = strings.TrimSpace(w); w != "" {
			s.watch[w] = true
		}
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dropcheck:", err)
		return 2
	}
	s.root = abs
	mods := scanload.Modules(abs)
	if len(mods) == 0 {
		fmt.Fprintln(os.Stderr, "dropcheck: no go.mod under", abs)
		return 2
	}
	l := scanload.New(*tests)
	for _, m := range mods {
		l.Module(m, func(pk *scanload.Pkg) { s.scanFiles(pk.Fset, pk.Files, pk.Info, nil) })
	}
	ndocs := 0
	if *docs {
		ndocs = s.scanDocs(abs, l)
	}
	if *baseline == "" {
		if p := filepath.Join(abs, "scripts", "check.dropcheck-tests"); fileExists(p) {
			*baseline = p
		}
	}
	return s.report(len(mods), l, ndocs, *strict, *baseline, *writeBaseline)
}

// ---------------------------------------------------------------- finding the calls

// watchedType: the key of a (pointer to a) watched named type, or "".
func (s *scanner) watchedType(t types.Type) string {
	if t == nil {
		return ""
	}
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := t.(*types.Named)
	if !ok || n.Obj().Pkg() == nil {
		return ""
	}
	if k := n.Obj().Pkg().Path() + "." + n.Obj().Name(); s.watch[k] {
		return k
	}
	return ""
}

func isCloser(name string) bool { return name == "Close" || name == "Sleep" }

// pkgState is what one package's first pass learns about flows of a watched type.
type pkgState struct {
	info    *types.Info
	ifaces  map[string]string           // interface type (as a string) -> watched key flowing into it
	tparams map[*types.TypeParam]string // type parameter -> watched key it is instantiated with
	mvars   map[types.Object]string     // variable holding a watched method value -> call name
}

// methodValue: is e (not called) a selector of a watched Close or Sleep? Returns the call name.
func (s *scanner) methodValue(st *pkgState, e ast.Expr) (string, bool) {
	sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
	if !ok || !isCloser(sel.Sel.Name) {
		return "", false
	}
	if _, name, ok := s.watchedSel(st, sel); ok {
		return name, true
	}
	return "", false
}

// watchedSel: is sel (x.Close or x.Sleep) on a watched type, however it is reached?
func (s *scanner) watchedSel(st *pkgState, sel *ast.SelectorExpr) (key, name string, ok bool) {
	if !isCloser(sel.Sel.Name) {
		return
	}
	sl := st.info.Selections[sel]
	if sl == nil {
		return
	}
	fn, isFn := sl.Obj().(*types.Func)
	if !isFn {
		return
	}
	sig, _ := fn.Type().(*types.Signature)
	if sig == nil || sig.Recv() == nil {
		return
	}
	rt := sig.Recv().Type()
	via := ""
	if _, isIface := rt.Underlying().(*types.Interface); isIface {
		// an interface method (or a type parameter's): by what is known to flow into it
		tx := st.info.TypeOf(sel.X)
		if tp, ok := tx.(*types.TypeParam); ok {
			key = st.tparams[tp]
			via = "~generic"
		} else if tx != nil {
			if k := s.watchedType(tx); k != "" {
				key = k
			} else {
				key = st.ifaces[types.TypeString(tx, nil)]
				via = "~iface"
			}
		}
	} else {
		key = s.watchedType(rt)
	}
	if key == "" {
		return
	}
	short := key[strings.LastIndex(key, "/")+1:]
	return key, short + "." + sel.Sel.Name + via, true
}

// watchedCall: is e a call of a watched Close or Sleep?
func (s *scanner) watchedCall(st *pkgState, e ast.Expr) (key, name string, ok bool) {
	call, isCall := ast.Unparen(e).(*ast.CallExpr)
	if !isCall {
		return
	}
	switch f := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		return s.watchedSel(st, f)
	case *ast.Ident:
		if n, ok := st.mvars[st.info.Uses[f]]; ok {
			return n[:strings.LastIndex(n, ".")], n + "~methodvalue", true
		}
	}
	return
}

// gather is the first pass: which interfaces and type parameters a watched value flows into,
// and which variables hold a watched method value.
func (s *scanner) gather(files []*ast.File, info *types.Info) *pkgState {
	st := &pkgState{info: info, ifaces: map[string]string{}, tparams: map[*types.TypeParam]string{}, mvars: map[types.Object]string{}}
	flow := func(src ast.Expr, dst types.Type) {
		if dst == nil || src == nil {
			return
		}
		if _, ok := dst.(*types.TypeParam); ok {
			return
		}
		if _, ok := dst.Underlying().(*types.Interface); !ok {
			return
		}
		if k := s.watchedType(info.TypeOf(src)); k != "" {
			st.ifaces[types.TypeString(dst, nil)] = k
		}
	}
	for _, f := range files {
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			switch n := n.(type) {
			case *ast.AssignStmt:
				if len(n.Lhs) == len(n.Rhs) {
					for i := range n.Lhs {
						if id, ok := n.Lhs[i].(*ast.Ident); ok && id.Name != "_" {
							if nm, ok := s.methodValue(st, n.Rhs[i]); ok {
								st.mvars[info.ObjectOf(id)] = nm
							}
						}
						flow(n.Rhs[i], info.TypeOf(n.Lhs[i]))
					}
				}
			case *ast.ValueSpec:
				var dt types.Type
				if n.Type != nil {
					dt = info.TypeOf(n.Type)
				}
				if len(n.Names) == len(n.Values) {
					for i := range n.Names {
						if n.Names[i].Name != "_" {
							if nm, ok := s.methodValue(st, n.Values[i]); ok {
								st.mvars[info.ObjectOf(n.Names[i])] = nm
							}
						}
						flow(n.Values[i], dt)
					}
				}
			case *ast.CallExpr:
				if tv, ok := info.Types[n.Fun]; ok && tv.IsType() {
					if len(n.Args) == 1 {
						flow(n.Args[0], tv.Type) // a conversion
					}
				} else if ft := info.TypeOf(n.Fun); ft != nil {
					if sig, ok := ft.Underlying().(*types.Signature); ok {
						for i, a := range n.Args {
							var pt types.Type
							switch {
							case sig.Variadic() && i >= sig.Params().Len()-1:
								if sl, ok := sig.Params().At(sig.Params().Len() - 1).Type().(*types.Slice); ok {
									pt = sl.Elem()
								}
							case i < sig.Params().Len():
								pt = sig.Params().At(i).Type()
							}
							flow(a, pt)
						}
					}
				}
				// a generic function instantiated with a watched type
				var id *ast.Ident
				switch fn := ast.Unparen(n.Fun).(type) {
				case *ast.Ident:
					id = fn
				case *ast.SelectorExpr:
					id = fn.Sel
				case *ast.IndexExpr:
					if i, ok := fn.X.(*ast.Ident); ok {
						id = i
					}
				}
				if id != nil {
					if inst, ok := info.Instances[id]; ok {
						if gf, ok := info.Uses[id].(*types.Func); ok {
							if sig, ok := gf.Type().(*types.Signature); ok && sig.TypeParams() != nil {
								for i := 0; i < inst.TypeArgs.Len() && i < sig.TypeParams().Len(); i++ {
									if k := s.watchedType(inst.TypeArgs.At(i)); k != "" {
										st.tparams[sig.TypeParams().At(i)] = k
									}
								}
							}
						}
					}
				}
			case *ast.ReturnStmt:
				var sig *types.Signature
			find:
				for i := len(stack) - 1; i >= 0; i-- {
					switch fn := stack[i].(type) {
					case *ast.FuncDecl:
						if o, ok := info.Defs[fn.Name].(*types.Func); ok {
							sig, _ = o.Type().(*types.Signature)
						}
						break find
					case *ast.FuncLit:
						sig, _ = info.TypeOf(fn).(*types.Signature)
						break find
					}
				}
				if sig != nil && sig.Results().Len() == len(n.Results) {
					for i, r := range n.Results {
						flow(r, sig.Results().At(i).Type())
					}
				}
			}
			return true
		})
	}
	return st
}

// ------------------------------------------------------------ what becomes of the error

func isBlank(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "_"
}

// handled: is the error assigned to v at stack[len(stack)-1] read afterwards? stack holds the
// nodes from the file down to that assignment (a ValueSpec's stack ends at the spec).
func handled(info *types.Info, v types.Object, stack []ast.Node, depth int) bool {
	if depth > 4 {
		return true
	}
	stmt := stack[len(stack)-1]
	// the innermost function: a variable that lives outside it, or is a named result, is read
	// somewhere we do not see
	for i := len(stack) - 1; i >= 0; i-- {
		var from, to token.Pos
		switch fn := stack[i].(type) {
		case *ast.FuncDecl:
			from, to = fn.Body.Pos(), fn.Body.End()
		case *ast.FuncLit:
			from, to = fn.Body.Pos(), fn.Body.End()
		default:
			continue
		}
		if v.Pos() < from || v.Pos() > to {
			return true
		}
		break
	}
	if len(stack) < 2 {
		return true
	}
	parent := stack[len(stack)-2]
	var region []ast.Node
	switch p := parent.(type) {
	case *ast.BlockStmt:
		region = after(p.List, stmt, v, info)
	case *ast.CaseClause:
		region = after(p.Body, stmt, v, info)
	case *ast.CommClause:
		region = after(p.Body, stmt, v, info)
	case *ast.IfStmt:
		region = nonNil(p.Cond, p.Body, p.Else)
	case *ast.ForStmt:
		region = nonNil(p.Cond, p.Post, p.Body)
	case *ast.SwitchStmt:
		region = nonNil(p.Tag, p.Body)
	case *ast.TypeSwitchStmt:
		region = nonNil(p.Assign, p.Body)
	case *ast.GenDecl: // a ValueSpec in a var declaration: the rest of the enclosing block
		if len(stack) >= 3 {
			if ds, ok := stack[len(stack)-3].(*ast.DeclStmt); ok && len(stack) >= 4 {
				switch b := stack[len(stack)-4].(type) {
				case *ast.BlockStmt:
					region = after(b.List, ds, v, info)
				case *ast.CaseClause:
					region = after(b.Body, ds, v, info)
				default:
					return true
				}
			} else {
				return true // a package-level var: read anywhere
			}
		}
	default:
		return true
	}
	for _, r := range region {
		if meaningful(info, v, r, stack[:len(stack)-1], depth) {
			return true
		}
	}
	return false
}

func nonNil(ns ...ast.Node) []ast.Node {
	var out []ast.Node
	for _, n := range ns {
		if n != nil {
			out = append(out, n)
		}
	}
	return out
}

// after: the statements after stmt in list, up to and including the next one that assigns v.
func after(list []ast.Stmt, stmt ast.Node, v types.Object, info *types.Info) []ast.Node {
	var out []ast.Node
	seen := false
	for _, s := range list {
		if !seen {
			if s == stmt {
				seen = true
			}
			continue
		}
		out = append(out, s)
		if as, ok := s.(*ast.AssignStmt); ok {
			for _, l := range as.Lhs {
				if id, ok := l.(*ast.Ident); ok && info.ObjectOf(id) == v {
					return out
				}
			}
		}
	}
	return out
}

// meaningful: does r (a node after the assignment) read v?
func meaningful(info *types.Info, v types.Object, r ast.Node, prefix []ast.Node, depth int) bool {
	found := false
	stack := append([]ast.Node{}, prefix...)
	ast.Inspect(r, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		id, ok := n.(*ast.Ident)
		if !ok || found || info.Uses[id] != v {
			return !found
		}
		p := stack[len(stack)-2]
		switch p := p.(type) {
		case *ast.AssignStmt:
			for _, l := range p.Lhs {
				if l == ast.Expr(id) {
					return true // assigned to: not a read
				}
			}
			for k, rr := range p.Rhs {
				if rr != ast.Expr(id) {
					continue
				}
				if len(p.Lhs) != len(p.Rhs) {
					found = true
					return false
				}
				if isBlank(p.Lhs[k]) {
					return true
				}
				if w, ok := p.Lhs[k].(*ast.Ident); ok {
					// a copy: it is read when the copy is
					if wo := info.ObjectOf(w); wo != nil {
						if handled(info, wo, append([]ast.Node{}, stack[:len(stack)-1]...), depth+1) {
							found = true
						}
						return !found
					}
				}
				found = true
				return false
			}
			found = true
		case *ast.ValueSpec:
			for k, vv := range p.Values {
				if vv == ast.Expr(id) && k < len(p.Names) && p.Names[k].Name == "_" {
					return true
				}
			}
			found = true
		case *ast.BinaryExpr:
			if (p.Op == token.EQL || p.Op == token.NEQ) && (isNil(info, p.X) || isNil(info, p.Y)) {
				if checkedByEmptyIf(stack[:len(stack)-1]) {
					return true // compared, and nothing done about it
				}
			}
			found = true
		default:
			found = true
		}
		return !found
	})
	return found
}

func isNil(info *types.Info, e ast.Expr) bool {
	tv, ok := info.Types[e]
	return ok && tv.IsNil()
}

// checkedByEmptyIf: the nil comparison (the top of stack) is, through && || ! and parentheses,
// the condition of an if whose body is empty and which has no else.
func checkedByEmptyIf(stack []ast.Node) bool {
	child := stack[len(stack)-1]
	for i := len(stack) - 2; i >= 0; i-- {
		switch p := stack[i].(type) {
		case *ast.ParenExpr:
		case *ast.UnaryExpr:
			if p.Op != token.NOT {
				return false
			}
		case *ast.BinaryExpr:
			if p.Op != token.LAND && p.Op != token.LOR {
				return false
			}
		case *ast.IfStmt:
			return p.Cond == child.(ast.Expr) && len(p.Body.List) == 0 && p.Else == nil
		default:
			return false
		}
		child = stack[i]
	}
	return false
}

// -------------------------------------------------------------------- scanning files

// scanFiles runs both passes over the files of one package. posOf maps a position to its report
// (doc snippets); file is the position's file otherwise.
func (s *scanner) scanFiles(fset *token.FileSet, files []*ast.File, info *types.Info, posOf func(token.Position) (file, pos string)) {
	st := s.gather(files, info)
	for _, f := range files {
		allowedLines := map[int]bool{}
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				if allowRe.MatchString(c.Text) {
					allowedLines[fset.Position(c.Pos()).Line] = true
				}
			}
		}
		drop := func(stmt ast.Node, e ast.Expr, fn string) {
			_, name, ok := s.watchedCall(st, e)
			if !ok {
				return
			}
			from, to := fset.Position(stmt.Pos()).Line, fset.Position(stmt.End()).Line
			for l := from; l <= to; l++ {
				if allowedLines[l] {
					s.allowed++
					return
				}
			}
			p := fset.Position(e.Pos())
			file, pos := s.rel(p.Filename), fmt.Sprintf("%s:%d:%d", p.Filename, p.Line, p.Column)
			if posOf != nil {
				file, pos = posOf(p)
			}
			s.findings[pos] = finding{pos: pos, file: file, fn: fn, call: name}
		}
		var stack []ast.Node
		fn := "-"
		var fnStack []string
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				if _, ok := stack[len(stack)-1].(*ast.FuncDecl); ok {
					fnStack = fnStack[:len(fnStack)-1]
					fn = "-"
					if len(fnStack) > 0 {
						fn = fnStack[len(fnStack)-1]
					}
				}
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			if d, ok := n.(*ast.FuncDecl); ok {
				fn = d.Name.Name
				fnStack = append(fnStack, fn)
			}
			switch n := n.(type) {
			case *ast.ExprStmt:
				drop(n, n.X, fn)
			case *ast.GoStmt:
				drop(n, n.Call, fn)
			case *ast.DeferStmt:
				drop(n, n.Call, fn)
			case *ast.AssignStmt:
				if len(n.Lhs) == len(n.Rhs) {
					for i := range n.Lhs {
						if _, _, ok := s.watchedCall(st, n.Rhs[i]); !ok {
							continue
						}
						if isBlank(n.Lhs[i]) {
							drop(n, n.Rhs[i], fn)
						} else if id, ok := n.Lhs[i].(*ast.Ident); ok {
							if v := info.ObjectOf(id); v != nil && !handled(info, v, append([]ast.Node{}, stack...), 0) {
								drop(n, n.Rhs[i], fn)
							}
						}
					}
				}
			case *ast.ValueSpec:
				if len(n.Names) == len(n.Values) {
					for i := range n.Names {
						if _, _, ok := s.watchedCall(st, n.Values[i]); !ok {
							continue
						}
						if n.Names[i].Name == "_" {
							drop(n, n.Values[i], fn)
						} else if v := info.ObjectOf(n.Names[i]); v != nil && !handled(info, v, append([]ast.Node{}, stack...), 0) {
							drop(n, n.Values[i], fn)
						}
					}
				}
			case *ast.CallExpr:
				if key, _, ok := s.watchedCall(st, n); ok {
					s.seen[key]++ // every call, dropped or not: the rename guard
				}
			}
			return true
		})
	}
}

func (s *scanner) rel(file string) string {
	if rel, err := filepath.Rel(s.root, file); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return file
}

// scanDocs checks the whole-file Go blocks of every *.md under root that import a watched
// package, against export data of the modules scanned. Returns the number of blocks checked.
func (s *scanner) scanDocs(root string, l *scanload.Loader) int {
	pkgs := map[string]bool{}
	for w := range s.watch {
		pkgs[w[:strings.LastIndex(w, ".")]] = true
	}
	n := 0
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && scanload.SkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".md") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		for _, b := range goBlocks(p) {
			uses := false
			for pkg := range pkgs {
				if strings.Contains(b.src, `"`+pkg+`"`) {
					uses = true
				}
			}
			if !uses {
				continue
			}
			n++
			fset := token.NewFileSet()
			af, err := parser.ParseFile(fset, rel, b.src, parser.ParseComments)
			if err != nil {
				l.Problems = append(l.Problems, fmt.Sprintf("%s:%d: doc snippet does not parse: %v", rel, b.at, err))
				continue
			}
			imp := &scanload.ExportImporter{Fset: fset, Lookup: func(path string) (string, bool) {
				e, ok := l.Exports[path]
				return e, ok && e != ""
			}}
			info, _, errs := scanload.Check("docsnippet", fset, []*ast.File{af}, imp)
			if len(errs) > 0 {
				l.Problems = append(l.Problems, fmt.Sprintf("%s:%d: %d type error(s), first: %s", rel, b.at, len(errs), errs[0]))
			}
			at, extra := b.at, b.extra
			s.scanFiles(fset, []*ast.File{af}, info, func(pos token.Position) (string, string) {
				return rel, fmt.Sprintf("%s:%d:%d", rel, at+pos.Line-extra, pos.Column)
			})
		}
		return nil
	})
	return n
}

type block struct {
	at    int // line of the opening fence
	src   string
	extra int // lines added before the block's first line
}

// goBlocks returns the whole-file Go blocks of a markdown file (a ```go or ```golang fence):
// those that start with "package", or with "import" and declare a func.
func goBlocks(path string) []block {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []block
	var cur []string
	in, at := false, 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	funcRe := regexp.MustCompile(`(?m)^func `)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		switch {
		case !in && isGoFence(line):
			in, at, cur = true, n, nil
		case in && line == "```":
			in = false
			src := strings.Join(cur, "\n") + "\n"
			first := strings.TrimSpace(src)
			switch {
			case strings.HasPrefix(first, "package "):
				out = append(out, block{at: at, src: src, extra: 0})
			case strings.HasPrefix(first, "import") && funcRe.MatchString(src):
				out = append(out, block{at: at, src: "package snippet\n\n" + src, extra: 2})
			}
		case in:
			cur = append(cur, sc.Text())
		}
	}
	return out
}

func isGoFence(line string) bool {
	if !strings.HasPrefix(line, "```") {
		return false
	}
	f := strings.Fields(strings.TrimPrefix(line, "```"))
	if len(f) == 0 {
		return false
	}
	lang := strings.ToLower(f[0])
	return lang == "go" || lang == "golang"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ------------------------------------------------------------------------- the report

// readBaseline reads "FILE FUNC CALL COUNT" lines (# comments, blank lines allowed).
func readBaseline(path string) (map[string]int, error) {
	out := map[string]int{}
	if path == "" {
		return out, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for _, l := range strings.Split(string(data), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Fields(l)
		if len(f) != 4 {
			return nil, fmt.Errorf("%s: bad line %q: a baseline line is `FILE FUNC CALL COUNT`, one per call site (the per-file format is gone: it let a new drop hide behind a fixed one; regenerate with -write-baseline)", path, l)
		}
		n, err := strconv.Atoi(f[3])
		if err != nil {
			return nil, fmt.Errorf("%s: bad count in %q", path, l)
		}
		out[f[0]+" "+f[1]+" "+f[2]] = n
	}
	return out, nil
}

// report prints the findings and returns the exit status. A drop in a test file is tolerated up
// to the count the baseline gives for its call site (file, enclosing function, call): the old
// ones are reviewers' tests that are not edited, and a new drop, or a drop in another function
// or of another call, fails even when one was fixed beside it. Drops in any other file and in
// doc snippets have no baseline.
func (s *scanner) report(nmods int, l *scanload.Loader, ndocs int, strict bool, baselinePath string, writeBaseline bool) int {
	base, err := readBaseline(baselinePath)
	if err != nil {
		fmt.Fprintln(s.out, "dropcheck:", err)
		return 1
	}
	var all []finding
	for _, f := range s.findings {
		all = append(all, f)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].pos < all[j].pos })
	perSite := map[string]int{}
	for _, f := range all {
		if strings.HasSuffix(f.file, "_test.go") {
			perSite[f.key()]++
		}
	}
	if writeBaseline {
		var keys []string
		for k := range perSite {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintln(s.out, "# scripts/dropcheck: drops of Close/Sleep errors tolerated in TEST files, one line per call site: FILE FUNC CALL COUNT.")
		fmt.Fprintln(s.out, "# A ratchet: lower a count (or delete the line) when a drop is fixed or annotated; never raise one or add one.")
		fmt.Fprintln(s.out, "# Production files and docs have no baseline.")
		for _, k := range keys {
			fmt.Fprintf(s.out, "%s %d\n", k, perSite[k])
		}
		return 0
	}
	fail := false
	tolerated := 0
	shown := map[string]int{}
	for _, f := range all {
		if strings.HasSuffix(f.file, "_test.go") {
			k := f.key()
			shown[k]++
			if shown[k] <= base[k] {
				tolerated++
				continue
			}
		}
		fmt.Fprintf(s.out, "%s: the error of %s is dropped. R95: Close and Sleep refuse (ErrUnsaved, ErrNotAsleep) and close nothing while a file is not clean; check it, never quit past it (or `// close error checked elsewhere: WHY` on the line)\n", f.pos, f.call)
		fail = true
	}
	var stale []string
	for k, n := range base {
		if perSite[k] < n {
			stale = append(stale, fmt.Sprintf("%s (baseline %d, now %d)", k, n, perSite[k]))
		}
	}
	sort.Strings(stale)
	for _, st := range stale {
		fmt.Fprintf(s.out, "dropcheck: baseline can be lowered: %s\n", st)
	}
	var keys []string
	for k := range s.watch {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if s.seen[k] == 0 {
			fmt.Fprintf(s.out, "dropcheck: no call of Close or Sleep on %s was seen anywhere: the type moved or was renamed, and the scan would pass empty (fix -watch or the scan)\n", k)
			fail = true
		}
	}
	for _, p := range l.Problems {
		fmt.Fprintf(s.out, "dropcheck: unchecked: %s\n", p)
		if strict {
			fail = true
		}
	}
	var cross []string
	for goos, n := range l.CrossProblems {
		cross = append(cross, fmt.Sprintf("%s %d", goos, n))
	}
	sort.Strings(cross)
	if len(cross) > 0 {
		fmt.Fprintf(s.out, "dropcheck: packages with files of another OS that did not type-check with cgo off, so those files are only partly seen: %s\n", strings.Join(cross, ", "))
	}
	calls := 0
	for _, n := range s.seen {
		calls += n
	}
	status := "ok"
	if fail {
		status = "FAIL"
	}
	fmt.Fprintf(s.out, "dropcheck %s: %d modules, %d packages, %d doc snippets; %d new drops, %d old ones in test files tolerated by baseline, %d allowed by comment, %d unchecked; %d calls of Close/Sleep seen\n",
		status, nmods, l.Packages, ndocs, len(all)-tolerated, tolerated, s.allowed, len(l.Problems), calls)
	if fail {
		return 1
	}
	return 0
}
