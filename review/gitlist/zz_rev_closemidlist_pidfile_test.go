package gitlist

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Review finding (BIG): Lister.diff runs diffBoth (parse.go), which starts TWO
// concurrent `git diff` processes (--diff-filter=d and --diff-filter=D). Both
// match TestCloseMidList's `*" diff "*)` pattern and concurrently run
// `echo $$ > "$pidf"` against the same single pidfile.
//
// Once diff #1 writes "<pid1>\n", TestCloseMidList's wait loop breaks (without
// saving pid1) and calls l.Close(). If diff #2 has just performed the shell
// redirection `> "$pidf"` (open with O_TRUNC, truncating pidf to 0 bytes) and
// is SIGKILLed by l.Close() before `echo $$` writes, pidf stays permanently
// empty; line 193 re-reads pidf, strconv.Atoi("") returns 0, and the test
// fails with "diff's git 0 still there" in ~0.3 s — without the premise wait
// ever timing out (recorded in notes/streams/audit-manager-2-state.md:1000 as
// 0.32 s). The same single-file race can also overwrite a longer PID's prefix
// with a shorter PID ("999\n5\n" -> Atoi 0) and only ever verifies gone() on
// one of the two diff processes.
func TestZZRevCloseMidListSharedPidfileRace(t *testing.T) {
	// Part 1: prove at runtime that List launches two git diff calls that both
	// match TestCloseMidList's `*" diff "*)` wildcard.
	isolate(t)
	top := t.TempDir()
	logf := filepath.Join(top, "diff.log")
	g := fakeGit(t, answers(top, "2.50.0")+`
case "$*" in
*"rev-parse --verify"*) echo 0123456789012345678901234567890123456789; exit 0;;
*" diff "*) echo "$$ $*" >> "`+logf+`"; exit 0;;
esac
exit 0`)
	var mu sync.Mutex
	var diffPids []int
	l, err := New(context.Background(), top, Options{
		Git: g,
		started: func(what string, pid int) {
			if what == "git diff" {
				mu.Lock()
				diffPids = append(diffPids, pid)
				mu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := l.List(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(logf)
	if err != nil {
		t.Fatalf("read diff log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || len(diffPids) != 2 {
		t.Fatalf("premise: expected 2 concurrent git diff calls matching *\" diff \"*, got %d log lines and %d started pids:\n%s",
			len(lines), len(diffPids), string(b))
	}

	// Part 2: check TestCloseMidList in fixround_test.go does not have both
	// git diff processes truncate-writing (`>`) a single shared pidfile path.
	fn := zzRevFindFunc(t, "fixround_test.go", "TestCloseMidList")
	script := zzRevFakeGitScript(fn)
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, `*" diff "*)`) {
			continue
		}
		if zzRevHasSharedTruncRedirect(trimmed) {
			t.Fatalf("TestCloseMidList matches all %d concurrent git diff calls with *\" diff \"*) and truncates a single shared pidfile with `>`: %s",
				len(lines), trimmed)
		}
	}
}

func zzRevFindFunc(t *testing.T, file, name string) *ast.FuncDecl {
	t.Helper()
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	for _, decl := range af.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == name {
			return fn
		}
	}
	t.Fatalf("%s not found in %s", name, file)
	return nil
}

// zzRevFakeGitScript flattens the body argument passed to fakeGit(t, body) in
// fn, replacing Go expressions (e.g. pidf) with "@VAR@" so shell redirects can
// be inspected without depending on variable names.
func zzRevFakeGitScript(fn *ast.FuncDecl) string {
	var out string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok || len(c.Args) < 2 {
			return true
		}
		if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "fakeGit" {
			out = zzRevFlattenString(c.Args[1])
			return false
		}
		return true
	})
	return out
}

func zzRevFlattenString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			if s, err := strconv.Unquote(x.Value); err == nil {
				return s
			}
		}
		return "@LIT@"
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			return zzRevFlattenString(x.X) + zzRevFlattenString(x.Y)
		}
	case *ast.ParenExpr:
		return zzRevFlattenString(x.X)
	}
	return "@VAR@"
}

// zzRevHasSharedTruncRedirect reports whether a shell case arm contains a
// single `>` redirection (not `>>` and not `>&`) whose target contains no
// shell variable expansion (`$`), meaning concurrent invocations truncate the
// same file path.
func zzRevHasSharedTruncRedirect(arm string) bool {
	for i := 0; i < len(arm); i++ {
		if arm[i] != '>' {
			continue
		}
		if i+1 < len(arm) && (arm[i+1] == '>' || arm[i+1] == '&') {
			i++
			continue
		}
		rest := strings.TrimSpace(arm[i+1:])
		end := strings.IndexAny(rest, ";|&\n")
		if end >= 0 {
			rest = strings.TrimSpace(rest[:end])
		}
		if rest != "" && !strings.Contains(rest, "$") {
			return true
		}
	}
	return false
}
