package giosurface

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// The rule of the architecture: nothing but this package imports a UI
// toolkit. Every Go file of the module is parsed (imports only), whatever
// its build tags, so a file for another platform cannot slip through.
func TestOnlyThisPackageImportsGio(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatal("module root not found: ", err)
	}
	allowed := filepath.Join(root, "backend", "giosurface")
	files := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			switch {
			case path == root:
			case strings.HasPrefix(name, "."), name == "refs", name == "testdata", name == "vendor":
				return filepath.SkipDir // reference clones and data, not our code
			default:
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir // another module (the prototype)
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || filepath.Dir(path) == allowed {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		files++
		for _, im := range f.Imports {
			p := strings.Trim(im.Path.Value, `"`)
			if p == "gioui.org" || strings.HasPrefix(p, "gioui.org/") {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s imports %s: only backend/giosurface may import Gio", rel, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 50 {
		t.Errorf("only %d files checked: is the walk looking at the module?", files)
	}
}

func TestClickCounter(t *testing.T) {
	var c clickCounter
	ms := time.Millisecond
	p := port.Point{X: 10, Y: 10}
	for i, tc := range []struct {
		at   time.Duration
		pos  port.Point
		want int
	}{
		{0, p, 1}, {200 * ms, p, 2}, {390 * ms, port.Point{X: 12, Y: 11}, 3}, {500 * ms, p, 4},
		{1000 * ms, p, 1},                        // too late
		{1100 * ms, port.Point{X: 40, Y: 10}, 1}, // too far
		{1200 * ms, port.Point{X: 40, Y: 10}, 2},
	} {
		if got := c.press(tc.at, tc.pos); got != tc.want {
			t.Errorf("press %d: %d clicks, want %d", i, got, tc.want)
		}
	}
}
