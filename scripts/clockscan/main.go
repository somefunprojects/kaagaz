// Command clockscan fails when a test that is not listed in scripts/check.serial asserts on
// wall-clock time: it compares a time that came from a clock read to a budget, or uses
// internal/loadbudget, or waits on a short deadline. A budget in real time breaks on a
// loaded machine, not in the code; scripts/check fast runs the tests of check.serial alone,
// after everything else, so a test like that belongs there (fasttests, 2026-11-24; front
// ruling 2026-11-26).
//
// It type-checks every Go module under the root with its tests (scripts/internal/scanload)
// and follows times by type, not by spelling:
//
//   - an instant is a value read from the clock (time.Now, a function that returns one, a
//     variable or struct field assigned one, UnixNano of one);
//   - an elapsed time is time.Since or time.Until, a Sub or a subtraction involving an
//     instant, a testing.Benchmark result's NsPerOp or T, testing.B.Elapsed, a function
//     (a declared one or a func literal in a variable) that returns one, a variable or field
//     assigned one, and arithmetic, conversions and Duration methods of one (a Duration, an
//     int64 of nanoseconds, a float64 of milliseconds);
//   - a function whose parameter is compared makes a call with an elapsed argument an
//     assertion;
//   - an assertion is a comparison (<, <=, >, >=, ==, !=) with an elapsed time on either side,
//     a call into internal/loadbudget, or time.After, time.NewTimer, time.AfterFunc,
//     context.WithTimeout or WithDeadline with a constant under 500 ms (a hang guard of
//     seconds is not an assertion; a short one is a budget);
//   - a function that contains an assertion, in any package and not only in a _test.go file,
//     makes every test that calls it assert too. Functions are matched by package, receiver
//     and name as the type checker resolves them, not by bare name.
//
// Tests that existed when the scan was written and are neither serial nor converted are in
// scripts/check.clockbaseline (a ratchet: lines are only removed). A new one fails.
//
// With -add, a new one does not fail: its "PKG TEST" line is appended to the serial file and
// named on the output. scripts/land runs it on the rebased branch before the check and commits
// the lines, so a new wall-clock test without its check.serial line no longer costs a land try
// (16 of 89 failed tries, 2026-12-03 to 12-05, were exactly that).
//
//	go run ./scripts/clockscan [-root DIR] [-serial FILE] [-baseline FILE] [-write-baseline | -add]
package main

import (
	"bufio"
	"flag"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/scripts/internal/scanload"
)

// shortDeadline: a timer or timeout under this is a budget in real time.
const shortDeadline = 500 * time.Millisecond

func main() { os.Exit(run(os.Args[1:], os.Stdout)) }

type hit struct{ pkg, test, pos string }

// fnRes is what a function (a top-level one, with the func literals inside it) is known to be.
type fnRes struct {
	asserts   bool
	pos       string
	retEl     bool
	retInst   bool
	cmpParams map[int]bool
}

type analysis struct {
	root string
	// by scanload.FuncKey, across packages (dependencies are visited first)
	fns  map[string]*fnRes
	hits map[string]hit
	// per package
	info      *types.Info
	fset      *token.FileSet
	instant   map[types.Object]bool
	elapsed   map[types.Object]bool
	litOf     map[types.Object]*ast.FuncLit
	litRes    map[*ast.FuncLit]*fnRes
	changed   bool
	pkgs      int
	testFuncs int
}

func run(args []string, out io.Writer) int {
	flags := flag.NewFlagSet("clockscan", flag.ContinueOnError)
	flags.SetOutput(out)
	root := flags.String("root", ".", "directory to scan")
	serialF := flags.String("serial", "", "the serial list (default ROOT/scripts/check.serial)")
	baseF := flags.String("baseline", "", "tests tolerated until converted (default ROOT/scripts/check.clockbaseline)")
	write := flags.Bool("write-baseline", false, "print the baseline for the tests that assert and are not serial, and exit 0")
	add := flags.Bool("add", false, "append the line of each new test to the serial file instead of failing")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		fmt.Fprintln(out, "clockscan:", err)
		return 2
	}
	if *serialF == "" {
		*serialF = filepath.Join(abs, "scripts", "check.serial")
	}
	if *baseF == "" {
		*baseF = filepath.Join(abs, "scripts", "check.clockbaseline")
	}
	serial, err := readList(*serialF, true)
	if err != nil {
		fmt.Fprintln(out, "clockscan:", err)
		return 2
	}
	baseline, err := readList(*baseF, false)
	if err != nil {
		fmt.Fprintln(out, "clockscan:", err)
		return 2
	}

	mods := scanload.Modules(abs)
	if len(mods) == 0 {
		fmt.Fprintln(out, "clockscan: no go.mod under", abs)
		return 2
	}
	a := &analysis{root: abs, fns: map[string]*fnRes{}, hits: map[string]hit{}}
	l := scanload.New(true)
	for _, m := range mods {
		l.Module(m, a.visit)
	}

	if os.Getenv("CLOCKSCAN_DEBUG") != "" {
		var ks []string
		for k, r := range a.fns {
			if r.asserts {
				ks = append(ks, k+" "+r.pos)
			}
		}
		sort.Strings(ks)
		for _, k := range ks {
			fmt.Fprintln(out, "assert:", k)
		}
	}
	var hits []hit
	for _, h := range a.hits {
		hits = append(hits, h)
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].pkg != hits[j].pkg {
			return hits[i].pkg < hits[j].pkg
		}
		return hits[i].test < hits[j].test
	})

	if *write {
		fmt.Fprintln(out, "# scripts/clockscan: tests that assert on wall-clock time and are not in scripts/check.serial yet (PKG TEST).")
		fmt.Fprintln(out, "# A ratchet: remove a line when its test moves to check.serial or stops asserting; never add one.")
		for _, h := range hits {
			if !serial[h.pkg+" "+h.test] {
				fmt.Fprintf(out, "%s %s\n", h.pkg, h.test)
			}
		}
		return 0
	}

	fail := false
	nserial, nbase, nnew := 0, 0, 0
	found := map[string]bool{}
	var added []string
	for _, h := range hits {
		key := h.pkg + " " + h.test
		found[key] = true
		switch {
		case serial[key]:
			nserial++
		case baseline[key]:
			nbase++
		case *add:
			nnew++
			added = append(added, key)
			fmt.Fprintf(out, "%s: %s in %s asserts on wall-clock time: added `%s` to %s\n", h.pos, h.test, h.pkg, key, *serialF)
		default:
			nnew++
			fail = true
			fmt.Fprintf(out, "%s: %s in %s asserts on wall-clock time, and is not in scripts/check.serial: add the line `%s` there (and take its budget from internal/loadbudget), so check fast runs it alone, after the rest\n", h.pos, h.test, h.pkg, key)
		}
	}
	if len(added) > 0 {
		if err := appendLines(*serialF, added); err != nil {
			fmt.Fprintln(out, "clockscan:", err)
			return 2
		}
	}
	var stale []string
	for k := range baseline {
		if !found[k] || serial[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	for _, k := range stale {
		fmt.Fprintf(out, "clockscan: baseline line can go (the test no longer asserts on time, is serial now, or is gone): %s\n", k)
	}
	for _, p := range l.Problems {
		fmt.Fprintf(out, "clockscan: unchecked: %s\n", p)
	}
	status := "ok"
	if fail {
		status = "FAIL"
	}
	fmt.Fprintf(out, "clockscan %s: %d packages, %d tests assert on wall-clock time: %d in check.serial, %d in the baseline, %d new; %d unchecked\n",
		status, l.Packages, len(hits), nserial, nbase, nnew, len(l.Problems))
	if len(added) > 0 {
		fmt.Fprintf(out, "clockscan: %d line(s) added to %s\n", len(added), *serialF)
	}
	if fail {
		return 1
	}
	return 0
}

// appendLines appends lines to path, after a newline if the file does not end in one.
func appendLines(path string, lines []string) error {
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var b strings.Builder
	if len(old) > 0 && old[len(old)-1] != '\n' {
		b.WriteByte('\n')
	}
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// readList reads "PKG TEST" lines. A missing file is an error when must is set.
func readList(path string, must bool) (map[string]bool, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) && !must {
			return map[string]bool{}, nil
		}
		return nil, err
	}
	defer f.Close()
	out := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		fs := strings.Fields(l)
		if len(fs) >= 2 {
			out[fs[0]+" "+fs[1]] = true
		}
	}
	return out, sc.Err()
}

// ------------------------------------------------------------------ the analysis

type decl struct {
	fd  *ast.FuncDecl
	key string
	res *fnRes
	// parameters by object, with their index
	params map[types.Object]int
	isTest bool
	// testy: in a _test.go file, or taking a *testing.T, B, F or TB. Only such a function
	// can assert; production code that compares elapsed times (a quiet period, a timeout) is
	// not an assertion and does not make its callers one.
	testy bool
}

func (a *analysis) visit(pk *scanload.Pkg) {
	a.pkgs++
	a.info, a.fset = pk.Info, pk.Fset
	a.instant, a.elapsed = map[types.Object]bool{}, map[types.Object]bool{}
	a.litOf, a.litRes = map[types.Object]*ast.FuncLit{}, map[*ast.FuncLit]*fnRes{}
	rel, err := filepath.Rel(a.root, pk.Dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = pk.Dir
	}
	var decls []*decl
	for _, f := range pk.Files {
		fname := pk.Fset.Position(f.Pos()).Filename
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			obj, _ := pk.Info.Defs[fd.Name].(*types.Func)
			if obj == nil {
				continue
			}
			key := scanload.FuncKey(obj)
			res := a.fns[key]
			if res == nil {
				res = &fnRes{}
				a.fns[key] = res
			}
			inTestFile := strings.HasSuffix(fname, "_test.go")
			dc := &decl{fd: fd, key: key, res: res, params: map[types.Object]int{},
				isTest: inTestFile && fd.Recv == nil && strings.HasPrefix(fd.Name.Name, "Test") && fd.Name.Name != "TestMain",
				testy:  inTestFile || takesTesting(obj)}
			i := 0
			if fd.Type.Params != nil {
				for _, fl := range fd.Type.Params.List {
					for _, n := range fl.Names {
						if o := pk.Info.Defs[n]; o != nil {
							dc.params[o] = i
						}
						i++
					}
					if len(fl.Names) == 0 {
						i++
					}
				}
			}
			decls = append(decls, dc)
		}
	}
	// to a fixpoint: a later assignment or a helper below can make an earlier name a time
	for pass := 0; pass < 8; pass++ {
		a.changed = false
		for _, dc := range decls {
			a.fn(dc)
		}
		if !a.changed {
			break
		}
	}
	for _, dc := range decls {
		if dc.isTest && dc.res.asserts {
			k := rel + " " + dc.fd.Name.Name
			if _, ok := a.hits[k]; !ok {
				a.hits[k] = hit{rel, dc.fd.Name.Name, dc.res.pos}
			}
		}
	}
}

func (a *analysis) posOf(p token.Pos) string {
	pos := a.fset.Position(p)
	rel, err := filepath.Rel(a.root, pos.Filename)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = pos.Filename
	}
	return fmt.Sprintf("%s:%d", rel, pos.Line)
}

func (a *analysis) mark(m map[types.Object]bool, o types.Object) {
	if o != nil && !m[o] {
		m[o] = true
		a.changed = true
	}
}

// unit is a function body or a func literal inside one: where its returns go.
type unit struct {
	res  *fnRes // the literal's or declaration's own summary
	root *decl
}

func (a *analysis) fn(dc *decl) {
	u := &unit{res: dc.res, root: dc}
	a.body(dc.fd.Body, u)
}

// takesTesting: does the function have a parameter of type testing.T, B, F, TB or a pointer to one?
func takesTesting(fn *types.Func) bool {
	sig, _ := fn.Type().(*types.Signature)
	if sig == nil {
		return false
	}
	for i := 0; i < sig.Params().Len(); i++ {
		t := sig.Params().At(i).Type()
		if p, ok := t.(*types.Pointer); ok {
			t = p.Elem()
		}
		if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "testing" {
			return true
		}
	}
	return false
}

func (a *analysis) assert(u *unit, p token.Pos) {
	if !u.root.testy {
		return
	}
	if !u.root.res.asserts {
		u.root.res.asserts = true
		u.root.res.pos = a.posOf(p)
		a.changed = true
	}
	if u.res != u.root.res && !u.res.asserts {
		u.res.asserts = true
		u.res.pos = a.posOf(p)
	}
}

func (a *analysis) body(b *ast.BlockStmt, u *unit) {
	ast.Inspect(b, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			res := a.litRes[n]
			if res == nil {
				res = &fnRes{}
				a.litRes[n] = res
			}
			a.body(n.Body, &unit{res: res, root: u.root})
			return false
		case *ast.AssignStmt:
			a.assign(n.Lhs, n.Rhs)
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, len(n.Names))
			for i, id := range n.Names {
				lhs[i] = id
			}
			a.assign(lhs, n.Values)
		case *ast.CompositeLit:
			for _, e := range n.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					if id, ok := kv.Key.(*ast.Ident); ok {
						a.taint(a.info.Uses[id], kv.Value)
					}
				}
			}
		case *ast.ReturnStmt:
			for _, r := range n.Results {
				inst, el := a.cls(r)
				if el && !u.res.retEl {
					u.res.retEl = true
					a.changed = true
				}
				if inst && !u.res.retInst {
					u.res.retInst = true
					a.changed = true
				}
			}
		case *ast.BinaryExpr:
			switch n.Op {
			case token.LSS, token.LEQ, token.GTR, token.GEQ, token.EQL, token.NEQ:
				if _, el := a.cls(n.X); el {
					a.assert(u, n.Pos())
				} else if _, el := a.cls(n.Y); el {
					a.assert(u, n.Pos())
				}
				// a parameter that is compared: callers' elapsed arguments are assertions
				a.paramCompared(u, n.X)
				a.paramCompared(u, n.Y)
			}
		case *ast.CallExpr:
			a.call(n, u)
		}
		return true
	})
}

// taint records that o gets the class of e.
func (a *analysis) taint(o types.Object, e ast.Expr) {
	if o == nil {
		return
	}
	inst, el := a.cls(e)
	if el {
		a.mark(a.elapsed, o)
	} else if inst {
		a.mark(a.instant, o)
	}
}

func (a *analysis) assign(lhs, rhs []ast.Expr) {
	for i, l := range lhs {
		var r ast.Expr
		switch {
		case len(rhs) == len(lhs):
			r = rhs[i]
		case len(rhs) == 1:
			r = rhs[0]
		default:
			continue
		}
		var o types.Object
		if ix, ok := l.(*ast.IndexExpr); ok { // ds[i] = elapsed: the slice holds one
			l = ix.X
		}
		switch l := l.(type) {
		case *ast.Ident:
			o = a.info.ObjectOf(l)
		case *ast.SelectorExpr:
			if s := a.info.Selections[l]; s != nil {
				o = s.Obj()
			}
		}
		if o == nil {
			continue
		}
		if lit, ok := ast.Unparen(r).(*ast.FuncLit); ok {
			a.litOf[o] = lit
			continue
		}
		a.taint(o, r)
	}
}

// paramCompared notes the parameters of the declaration that appear in a comparison operand.
func (a *analysis) paramCompared(u *unit, e ast.Expr) {
	if !u.root.testy {
		return
	}
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			// a call's result is not the parameter, unless it is a conversion
			if tv, ok := a.info.Types[n.Fun]; !ok || !tv.IsType() {
				return false
			}
		case *ast.Ident:
			if i, ok := u.root.params[a.info.Uses[n]]; ok {
				if u.root.res.cmpParams == nil {
					u.root.res.cmpParams = map[int]bool{}
				}
				if !u.root.res.cmpParams[i] {
					u.root.res.cmpParams[i] = true
					a.changed = true
				}
			}
		}
		return true
	})
}

// callee resolves the function a call names, or the func literal a variable holds.
type callee struct {
	fn      *types.Func
	key     string
	lit     *ast.FuncLit
	conv    bool // a conversion
	builtin bool
}

func (a *analysis) callee(call *ast.CallExpr) callee {
	if tv, ok := a.info.Types[call.Fun]; ok && tv.IsType() {
		return callee{conv: true}
	}
	fun := ast.Unparen(call.Fun)
	if ix, ok := fun.(*ast.IndexExpr); ok {
		fun = ix.X
	}
	if ix, ok := fun.(*ast.IndexListExpr); ok {
		fun = ix.X
	}
	var obj types.Object
	switch f := fun.(type) {
	case *ast.Ident:
		obj = a.info.Uses[f]
	case *ast.SelectorExpr:
		if s := a.info.Selections[f]; s != nil {
			obj = s.Obj()
		} else {
			obj = a.info.Uses[f.Sel]
		}
	case *ast.FuncLit:
		return callee{lit: f}
	}
	switch o := obj.(type) {
	case *types.Func:
		return callee{fn: o, key: scanload.FuncKey(o)}
	case *types.Builtin:
		return callee{builtin: true}
	case *types.Var:
		return callee{lit: a.litOf[o]}
	}
	return callee{}
}

// passThrough: calls whose result carries the class of what goes in (arithmetic and
// conversion in other clothes).
func passThrough(c callee) bool {
	if c.conv || c.builtin {
		return true
	}
	if c.key == "" {
		return false
	}
	return strings.HasPrefix(c.key, "time.Duration.") || strings.HasPrefix(c.key, "time.Time.") || strings.HasPrefix(c.key, "math.")
}

var elapsedSources = map[string]bool{
	"time.Since": true, "time.Until": true,
	"testing.BenchmarkResult.NsPerOp": true, "testing.B.Elapsed": true,
}

func isTimeNow(key string) bool { return key == "time.Now" }

// timeLike: can a value of type t be a time? A Time or Duration, or a number (nanoseconds as an
// int64, milliseconds as a float64). A pointer, a struct, a bool or a string holds none.
func timeLike(t types.Type) bool {
	switch t := t.(type) {
	case nil:
		return false
	case *types.Tuple:
		for i := 0; i < t.Len(); i++ {
			if timeLike(t.At(i).Type()) {
				return true
			}
		}
		return false
	case *types.Named:
		if o := t.Obj(); o.Pkg() != nil && o.Pkg().Path() == "time" && (o.Name() == "Time" || o.Name() == "Duration") {
			return true
		}
		return timeLike(t.Underlying())
	case *types.Basic:
		return t.Info()&(types.IsInteger|types.IsFloat) != 0
	case *types.Slice:
		return timeLike(t.Elem())
	case *types.Array:
		return timeLike(t.Elem())
	}
	return false
}

// cls: is e an instant (a clock reading) or an elapsed time?
func (a *analysis) cls(e ast.Expr) (inst, el bool) {
	inst, el = a.clsRaw(e)
	if (inst || el) && !timeLike(a.info.TypeOf(e)) {
		return false, false
	}
	return inst, el
}

func (a *analysis) clsRaw(e ast.Expr) (inst, el bool) {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return a.cls(e.X)
	case *ast.UnaryExpr:
		return a.cls(e.X)
	case *ast.StarExpr:
		return a.cls(e.X)
	case *ast.Ident:
		o := a.info.Uses[e]
		return a.instant[o], a.elapsed[o]
	case *ast.SelectorExpr:
		if s := a.info.Selections[e]; s != nil && s.Kind() == types.FieldVal {
			// the field of a benchmark result that is a duration
			if v, ok := s.Obj().(*types.Var); ok && v.Name() == "T" && strings.HasSuffix(types.TypeString(s.Recv(), nil), "testing.BenchmarkResult") {
				return false, true
			}
			return a.instant[s.Obj()], a.elapsed[s.Obj()]
		}
		if o := a.info.Uses[e.Sel]; o != nil {
			return a.instant[o], a.elapsed[o]
		}
	case *ast.BinaryExpr:
		xi, xe := a.cls(e.X)
		yi, ye := a.cls(e.Y)
		switch e.Op {
		case token.SUB:
			if xi || yi {
				return false, true // the difference of two instants
			}
			return false, xe || ye
		case token.ADD, token.MUL, token.QUO, token.REM:
			return xi || yi, xe || ye
		}
	case *ast.IndexExpr:
		return a.cls(e.X)
	case *ast.CallExpr:
		c := a.callee(e)
		switch {
		case c.key != "" && isTimeNow(c.key):
			return true, false
		case c.key != "" && elapsedSources[c.key]:
			return false, true
		case c.key == "time.Time.Sub":
			var ri bool
			if s, ok := ast.Unparen(e.Fun).(*ast.SelectorExpr); ok {
				ri, _ = a.cls(s.X)
			}
			ai := false
			if len(e.Args) == 1 {
				ai, _ = a.cls(e.Args[0])
			}
			if ri || ai {
				return false, true
			}
			return false, false
		case passThrough(c):
			var xi, xe bool
			if s, ok := ast.Unparen(e.Fun).(*ast.SelectorExpr); ok && c.key != "" {
				if sl := a.info.Selections[s]; sl != nil {
					xi, xe = a.cls(s.X)
				}
			}
			for _, arg := range e.Args {
				i, el := a.cls(arg)
				xi, xe = xi || i, xe || el
			}
			return xi, xe
		case c.key != "":
			if r := a.fns[c.key]; r != nil {
				return r.retInst, r.retEl
			}
		case c.lit != nil:
			if r := a.litRes[c.lit]; r != nil {
				return r.retInst, r.retEl
			}
		}
	}
	return false, false
}

// call notes what a call does to the assertion state: loadbudget, a short deadline, a
// function that asserts, a compared parameter given an elapsed time.
func (a *analysis) call(n *ast.CallExpr, u *unit) {
	c := a.callee(n)
	switch {
	case c.key == "":
		if c.lit != nil {
			if r := a.litRes[c.lit]; r != nil && r.asserts {
				a.assert(u, n.Pos())
			}
		}
		return
	case strings.Contains(c.key, "/internal/loadbudget.") || strings.HasPrefix(c.key, "internal/loadbudget."):
		a.assert(u, n.Pos())
	case c.key == "time.After" || c.key == "time.NewTimer" || c.key == "time.AfterFunc" ||
		c.key == "context.WithTimeout" || c.key == "context.WithDeadline":
		idx := 0
		if c.key == "context.WithTimeout" {
			idx = 1
		}
		if c.key != "context.WithDeadline" && idx < len(n.Args) {
			if tv, ok := a.info.Types[n.Args[idx]]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
				if ns, ok := constant.Int64Val(tv.Value); ok && time.Duration(ns) < shortDeadline {
					a.assert(u, n.Pos())
				}
			}
		}
	}
	if r := a.fns[c.key]; r != nil {
		if r.asserts {
			a.assert(u, n.Pos())
		}
		for i := range r.cmpParams {
			if i < len(n.Args) {
				if _, el := a.cls(n.Args[i]); el {
					a.assert(u, n.Pos())
				}
			}
		}
	}
}
