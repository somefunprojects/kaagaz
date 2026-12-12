package reviewdoc

// R77, promise 10: every reason the code can emit has plain, short words.

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// everySignal reads the signals out of the source of the rules.
func everySignal(t *testing.T) map[string]bool {
	t.Helper()
	consts := map[string]string{}
	var value func(ast.Expr) (string, bool)
	value = func(e ast.Expr) (string, bool) {
		switch e := e.(type) {
		case *ast.BasicLit:
			s, err := strconv.Unquote(e.Value)
			return s, err == nil && e.Kind == gotoken.STRING
		case *ast.Ident:
			s, ok := consts[e.Name]
			return s, ok
		case *ast.SelectorExpr:
			return value(e.Sel)
		case *ast.BinaryExpr:
			a, ok := value(e.X)
			b, ok2 := value(e.Y)
			return a + b, ok && ok2
		}
		return "", false
	}
	var files []*ast.File
	for _, dir := range []string{"../gounits", "."} {
		names, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			if strings.HasSuffix(n, "_test.go") || strings.HasPrefix(filepath.Base(n), "check") {
				continue
			}
			f, err := parser.ParseFile(gotoken.NewFileSet(), n, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
	}
	for range 3 { // constants made of constants
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				if v, ok := n.(*ast.ValueSpec); ok && len(v.Values) == len(v.Names) {
					for i, name := range v.Names {
						if s, ok := value(v.Values[i]); ok {
							consts[name.Name] = s
						}
					}
				}
				return true
			})
		}
	}
	out := map[string]bool{}
	for name, s := range consts {
		if strings.HasPrefix(name, "Sig") && s != "" || strings.HasPrefix(name, "signal") {
			out[s] = true
		}
	}
	for _, r := range pathRules {
		out[r.signal] = true
	}
	for _, r := range textRules {
		out[r.signal] = true
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.KeyValueExpr:
				if k, ok := n.Key.(*ast.Ident); ok && k.Name == "Signal" {
					if s, ok := value(n.Value); ok {
						out[s] = true
					}
				}
			case *ast.CallExpr:
				if f, ok := n.Fun.(*ast.Ident); ok && (f.Name == "suspect" || f.Name == "aboutFile") {
					arg := n.Args[0]
					if id, ok := arg.(*ast.Ident); ok && id.Name == "it" {
						arg = n.Args[1]
					}
					if s, ok := value(arg); ok {
						out[s] = true
					}
				}
			}
			return true
		})
	}
	return out
}

var notPlain = regexp.MustCompile(`(?i)atom|demot|token|hunk|session base|worktree|hostile|prov|complete|mechanical|only|:|;`)

func TestR77EveryReasonHasPlainWords(t *testing.T) {
	all := everySignal(t)
	if len(all) < 50 {
		t.Fatalf("premise: only %d signals read from the source", len(all))
	}
	for sig := range all {
		for _, lane := range []Lane{0, Decisions} {
			for _, points := range []int{5, 40} {
				word := Reason{Signal: sig, Lane: lane, Points: points, Evidence: "type T"}.Plain()
				if _, ok := plainWords[sig]; !ok && sig != signalSize {
					t.Errorf("%q has no plain words", sig)
				}
				if word == "" || len(word) > 34 || notPlain.MatchString(word) {
					t.Errorf("%q reads %q", sig, word)
				}
			}
		}
	}
	for sig, word := range plainWords {
		if !all[sig] {
			t.Errorf("no rule emits %q (%q)", sig, word)
		}
	}
	for _, c := range []struct {
		r    Reason
		want string
	}{
		{Reason{Signal: gounits.SigRemoved, Lane: Decisions, Evidence: "func Dist"}, "function removed"},
		{Reason{Signal: gounits.SigRemoved, Lane: Decisions, Evidence: "func (T) größe"}, "function removed"},
		{Reason{Signal: gounits.SigRemoved, Lane: Decisions, Evidence: "type T"}, "declaration removed"},
		{Reason{Signal: signalSize, Points: 10}, "small change"},
		{Reason{Signal: signalSize, Points: 11}, "changed"},
		{Reason{Signal: "a rule not known yet: token stream, demoted"}, "changed"},
		{Reason{Signal: "a rule not known yet", Lane: Decisions}, "flagged"},
	} {
		if got := c.r.Plain(); got != c.want {
			t.Errorf("%q: %q, want %q", c.r.Signal, got, c.want)
		}
	}
}

func TestR77OneReasonBesideTheSuspicions(t *testing.T) {
	size := Reason{Signal: signalSize, Points: 8}
	general := Reason{Signal: signalGeneral}
	eol := Reason{Signal: signalEOL}
	amber := Reason{Signal: "file deleted", Lane: Decisions}
	flow := Reason{Signal: gounits.SigControl, Points: 3}
	for _, c := range []struct {
		rs   []Reason
		want string
	}{
		{nil, ""},
		{[]Reason{general}, "changed"},
		{[]Reason{size, general}, "small change"},
		{[]Reason{size, flow, general}, "control flow changed"},
		{[]Reason{size, flow, eol, general}, "control flow changed"},
		{[]Reason{size, eol, general}, "line endings changed"},
		{[]Reason{amber, size, flow}, ""},
		{[]Reason{amber, size, eol}, ""},
	} {
		r, ok := (&Item{Reasons: c.rs}).MainReason()
		got := ""
		if ok {
			got = r.Plain()
		}
		if got != c.want {
			t.Errorf("%v: %q, want %q", c.rs, got, c.want)
		}
	}
}
