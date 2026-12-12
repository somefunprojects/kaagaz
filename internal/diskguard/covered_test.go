package diskguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// forbidden is the os and path/filepath functions that reach the file
// system: in a Covered package they go through this package instead, so
// that the guard sees them.
var forbidden = map[string]map[string]bool{
	"os": {"Stat": true, "Lstat": true, "ReadDir": true, "Open": true, "OpenFile": true, "ReadFile": true,
		"WriteFile": true, "Create": true, "CreateTemp": true, "MkdirTemp": true, "Rename": true, "Remove": true,
		"RemoveAll": true, "Mkdir": true, "MkdirAll": true, "Readlink": true, "Getwd": true, "Chdir": true,
		"Chtimes": true, "Chmod": true, "Chown": true, "Lchown": true, "Symlink": true, "Link": true,
		"Truncate": true, "DirFS": true, "SameFile": false},
	"path/filepath": {"EvalSymlinks": true, "Abs": true, "Glob": true, "Walk": true, "WalkDir": true},
	"io/ioutil":     {"ReadFile": true, "WriteFile": true, "ReadDir": true, "TempFile": true, "TempDir": true},
}

// TestCoveredPackagesCallTheDiskThroughTheGuard: a direct os.Stat (or any
// other call in forbidden) in a Covered package is a call the guard does
// not see. Test files are exempt (they make the fixtures).
func TestCoveredPackagesCallTheDiskThroughTheGuard(t *testing.T) {
	root := moduleRoot(t)
	for _, pkg := range Covered {
		dir := filepath.Join(root, filepath.FromSlash(pkg))
		ents, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("%s: %v", pkg, err)
		}
		for _, e := range ents {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			local := map[string]string{} // the file's name for an import -> its path
			for _, im := range f.Imports {
				p, _ := strconv.Unquote(im.Path.Value)
				if forbidden[p] == nil {
					continue
				}
				n := p[strings.LastIndex(p, "/")+1:]
				if im.Name != nil {
					n = im.Name.Name
				}
				local[n] = p
			}
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				x, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				if p, ok := local[x.Name]; ok && forbidden[p][sel.Sel.Name] {
					t.Errorf("%s: %s.%s reaches the file system without the guard: use diskguard.%s (R102)",
						fset.Position(sel.Pos()), x.Name, sel.Sel.Name, sel.Sel.Name)
				}
				return true
			})
		}
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	d, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			t.Fatal("no go.mod above the test")
		}
		d = up
	}
}

// TestTouchOnAMarkedGoroutineIsAHit: the guard itself.
func TestTouchOnAMarkedGoroutineIsAHit(t *testing.T) {
	Arm(nil)
	Take()
	Touch("stat", "/off") // not marked
	done := UI("Frame")
	Touch("stat", "/on")
	Allow(func() { Touch("stat", "/allowed") })
	inner := UI("Event")
	Touch("lstat", "/inner")
	inner()
	ch := make(chan struct{})
	go func() { Touch("stat", "/other goroutine"); close(ch) }()
	<-ch
	done()
	Touch("stat", "/after")
	h := Take()
	if len(h) != 3 || h[0].Path != "/on" || h[0].In != "Frame" || h[0].Allowed ||
		h[1].Path != "/allowed" || !h[1].Allowed || h[2].Path != "/inner" || h[2].In != "Event" || h[2].Allowed {
		t.Fatalf("hits = %+v", h)
	}
	if !strings.Contains(h[0].Stack, "TestTouchOnAMarkedGoroutineIsAHit") {
		t.Errorf("a hit's stack names the caller: %s", h[0].Stack)
	}
}

// TestAHelperTheUIWaitsForIsTheUI: a goroutine started and waited for
// under a UI mark (gitobj.GuardValue's) carries the mark: its calls are
// the UI thread's; an allowed caller's helper is allowed too.
func TestAHelperTheUIWaitsForIsTheUI(t *testing.T) {
	Arm(nil)
	Take()
	run := func() {
		c := Carry()
		ch := make(chan struct{})
		go func() {
			defer close(ch)
			defer c.As()()
			Touch("open", "/helper")
		}()
		<-ch
	}
	run() // no mark: nothing
	done := UI("Event")
	run()
	Allow(run)
	done()
	Touch("stat", "/after") // the helper's marks went with it
	h := Take()
	if len(h) != 2 || h[0].Path != "/helper" || h[0].In != "Event" || h[0].Allowed || !h[1].Allowed {
		t.Fatalf("hits = %+v", h)
	}
}
