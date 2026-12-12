package wire

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Import rules of the control channel (DECISIONS 6):
//   - wire/ imports no UI toolkit and nothing of the editor's window or
//     views: it is the channel, usable by any host on any platform;
//   - this module imports no Fyne at all: Fyne lives in modules of their
//     own (embed/fyne, cmd/miniharness, testrig/resizelag/host), which the walk
//     skips; and nothing here imports the mini harness.
func TestImportRules(t *testing.T) {
	const mod = "github.com/somefunprojects/kaagaz/"
	fset := token.NewFileSet()
	n := 0
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != ".." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "refs") {
			return filepath.SkipDir
		}
		if d.IsDir() && p != ".." {
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir // a module of its own (embed/fyne, cmd/miniharness): not this module's code
			}
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		n++
		rel := filepath.ToSlash(strings.TrimPrefix(p, "../"))
		inWire := strings.HasPrefix(rel, "wire/")
		inRemote := strings.HasPrefix(rel, "remote/")
		inRemoteServer := strings.HasPrefix(rel, "remote/server/")
		inMH := strings.HasPrefix(rel, "cmd/miniharness/")
		for _, im := range f.Imports {
			path, _ := strconv.Unquote(im.Path.Value)
			fyne := strings.HasPrefix(path, "fyne.io/") || strings.HasPrefix(path, "github.com/fyne-io/")
			isViewNonStore := path == mod+"view" || (strings.HasPrefix(path, mod+"view/") && !strings.HasPrefix(path, mod+"view/filestore"))
			switch {
			case fyne && !inMH:
				t.Errorf("%s imports %s: Fyne belongs in a module of its own (embed/fyne)", rel, path)
			case strings.HasPrefix(path, mod+"cmd/miniharness") && !inMH:
				t.Errorf("%s imports the mini harness (a test rig)", rel)
			case inWire && (strings.HasPrefix(path, "gioui.org") || fyne ||
				strings.HasPrefix(path, mod+"ui") || strings.HasPrefix(path, mod+"view") ||
				strings.HasPrefix(path, mod+"backend") || strings.HasPrefix(path, mod+"port")):
				t.Errorf("%s imports %s: the control channel knows no window, view or toolkit", rel, path)
			case inWire && strings.HasPrefix(path, mod+"index"):
				t.Errorf("%s imports %s: lookups cross as wire types; index/lookup/lookupwire converts", rel, path)
			case inRemote && !inRemoteServer && !strings.HasSuffix(rel, "_test.go") && (strings.HasPrefix(path, mod+"index") || strings.HasPrefix(path, mod+"lookup")):
				t.Errorf("%s imports %s: remote client must not import index/ or lookup/", rel, path)
			case inRemote && !strings.HasSuffix(rel, "_test.go") && (strings.HasPrefix(path, "gioui.org") || fyne ||
				strings.HasPrefix(path, mod+"ui") || isViewNonStore ||
				strings.HasPrefix(path, mod+"backend") || strings.HasPrefix(path, mod+"port")):
				t.Errorf("%s imports %s: remote packages may only import view/filestore, never ui, view, or a toolkit", rel, path)
			case inRemoteServer && (strings.HasPrefix(path, "gioui.org") || fyne ||
				strings.HasPrefix(path, mod+"ui") || isViewNonStore ||
				strings.HasPrefix(path, mod+"backend") || strings.HasPrefix(path, mod+"port")):
				t.Errorf("%s imports %s: remote/server may only import view/filestore, never ui, view, or a toolkit", rel, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 100 {
		t.Fatalf("only %d files looked at: is the test running in wire/?", n)
	}
}
