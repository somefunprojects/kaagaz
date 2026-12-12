package changeset_test

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// noExecRoots are the packages of the review ledger's production path: what
// the editor's review and `dt review text` are built from.
// None of them, and nothing they import, may be able to start a program.
//
// Not listed, on purpose: review/changeset/changesettest (fixtures for
// tests, which use git as an oracle) and review/mutate (a development tool
// that runs `go test`); this test also checks that nothing here imports
// them. review/reviewdoc is listed since milestone M3 (its ranked reasons),
// and with it review/gounits (Go declarations) and review/wsfacts
// (workspace facts, read without git). review/view and cmd/dtreview left
// the list when they were deleted (2026-11-24, review/DECISIONS.md);
// cmd/dtdiff left when it was tag-archived and deleted (2026-11-27).
var noExecRoots = []string{
	"github.com/somefunprojects/kaagaz/review/reviewdoc",
	"github.com/somefunprojects/kaagaz/review/gounits",
	"github.com/somefunprojects/kaagaz/review/wsfacts",
	"github.com/somefunprojects/kaagaz/review/claim",
	"github.com/somefunprojects/kaagaz/review/gitobj",
	"github.com/somefunprojects/kaagaz/review/gitobj/sha1cd",
	"github.com/somefunprojects/kaagaz/review/bytetext",
	"github.com/somefunprojects/kaagaz/review/diffcore",
	"github.com/somefunprojects/kaagaz/review/changeset",
	"github.com/somefunprojects/kaagaz/review/ledger",
}

// TestNoExec fails if production code of the ledger can reach os/exec
// through its imports, or names one of the system calls that start a
// program. (The test itself runs `go list`; tests may.)
func TestNoExec(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	args := append([]string{"list", "-deps", "-f", "{{.ImportPath}} {{.Dir}} {{.Standard}}"}, noExecRoots...)
	out, err := exec.Command(goTool, args...).Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	var ours []string
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		seen[f[0]] = true
		switch {
		case f[0] == "os/exec":
			t.Errorf("os/exec is reachable from the ledger's production packages")
		case strings.HasSuffix(f[0], "/changesettest"), strings.HasSuffix(f[0], "/review/mutate"):
			t.Errorf("%s is imported by the ledger's production packages", f[0])
		}
		if f[2] == "false" {
			ours = append(ours, f[1]) // every non-standard package: ours and third-party
		}
	}
	for _, root := range noExecRoots {
		if !seen[root] {
			t.Errorf("%s was not listed: the check is not looking at it", root)
		}
	}
	// A direct system call needs no import of os/exec.
	banned := []string{"ForkExec", "StartProcess", "Exec", "PosixSpawn", "posix_spawn", "execve"}
	fset := token.NewFileSet()
	files := 0
	for _, dir := range ours {
		names, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			files++
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			f, err := parser.ParseFile(fset, name, src, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			imports := map[string]bool{}
			for _, im := range f.Imports {
				imports[strings.Trim(im.Path.Value, `"`)] = true
			}
			if imports["os/exec"] {
				t.Errorf("%s imports os/exec", name)
			}
			if !imports["syscall"] && !imports["os"] && !imports["golang.org/x/sys/unix"] {
				continue
			}
			for _, b := range banned {
				for _, pkg := range []string{"syscall.", "unix.", "os."} {
					if strings.Contains(string(src), pkg+b+"(") {
						t.Errorf("%s calls %s%s", name, pkg, b)
					}
				}
			}
		}
	}
	if files < 30 {
		t.Fatalf("only %d files scanned", files)
	}
}
