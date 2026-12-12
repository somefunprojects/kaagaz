package view

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// R106: the one step that makes a document's save visible on disk is the
// store's conditional replace, reached only through Document.replaceFile,
// which checks the save's ticket under the document's lock immediately
// before it. This guard type-checks the whole module (go/types, from the
// export data `go list -export` writes) and fails on any reference to a
// store's Replace outside the callers listed with their reasons: a call, a
// method value, a method expression, a parenthesized or promoted one, one
// in a package-level closure or variable. A method counts if its receiver
// implements filestore.Store or its signature is Store.Replace's (an
// interface of one's own with that one method is caught too). What it does
// not see: reflection (reflect.Value.MethodByName), and other modules
// (embed/fyne is one; it calls no store).
var replaceCallers = map[string]string{
	"view/document.go:replaceFile":          "the one step of a document's save (R106)",
	"ui/rename.go:renameLanded":             "a rename's files that are not open as documents (no save, no ticket), under the close gate's hold (R98), each re-checked as not open just before",
	"ui/replace_files.go:replaceFilesApply": "replace across files, the files not open as documents, as rename's",
	"embed/fault.go:Replace":                "the fault-isolating store wrapper (a Store itself)",
	"remote/server/fs.go:handleReplace":     "the remote server's side of the remote store (a Store's implementation)",
}

type listedPkg struct {
	ImportPath string
	Dir        string
	Export     string
	GoFiles    []string
	CgoFiles   []string
	Module     *struct{ Path string }
	Standard   bool
}

func TestOnlyReplaceFileWritesADocument(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "list", "-e", "-export", "-deps", "-json=ImportPath,Dir,Export,GoFiles,CgoFiles,Module,Standard", "./...")
	cmd.Dir = root
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	exports := map[string]string{}
	var ours []listedPkg
	const mod = "github.com/somefunprojects/kaagaz"
	for dec := json.NewDecoder(&out); ; {
		var p listedPkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		exports[p.ImportPath] = p.Export
		if p.Module != nil && p.Module.Path == mod && !p.Standard {
			ours = append(ours, p)
		}
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		f := exports[path]
		if f == "" {
			return nil, errors.New("no export data for " + path)
		}
		return os.Open(f)
	})
	fsPkg, err := imp.Import(mod + "/view/filestore")
	if err != nil {
		t.Fatal(err)
	}
	store := fsPkg.Scope().Lookup("Store").Type().Underlying().(*types.Interface)
	var replaceSig *types.Signature
	for i := range store.NumMethods() {
		if m := store.Method(i); m.Name() == "Replace" {
			replaceSig = m.Type().(*types.Signature)
		}
	}
	if replaceSig == nil {
		t.Fatal("filestore.Store has no Replace")
	}
	isStoreReplace := func(fn *types.Func, recv types.Type) bool {
		if fn.Name() != "Replace" {
			return false
		}
		sig, ok := fn.Type().(*types.Signature)
		if !ok {
			return false
		}
		if types.Identical(types.NewSignatureType(nil, nil, nil, sig.Params(), sig.Results(), sig.Variadic()),
			types.NewSignatureType(nil, nil, nil, replaceSig.Params(), replaceSig.Results(), replaceSig.Variadic())) {
			return true
		}
		return types.Implements(recv, store) || types.Implements(types.NewPointer(recv), store)
	}
	var bad []string
	seen := map[string]bool{}
	checked := 0
	for _, p := range ours {
		var files []*ast.File
		for _, name := range slices.Concat(p.GoFiles, p.CgoFiles) {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}, Uses: map[*ast.Ident]types.Object{}}
		conf := types.Config{Importer: imp, Error: func(error) {}, FakeImportC: true}
		conf.Check(p.ImportPath, fset, files, info) // errors of cgo stand-ins are ignored: the selections are what is read
		checked++
		rel := strings.TrimPrefix(strings.TrimPrefix(p.ImportPath, mod), "/")
		where := func(pos token.Pos) string {
			file := fset.Position(pos).Filename
			fn := "<package level>"
			for _, f := range files {
				if fset.Position(f.Pos()).Filename != file {
					continue
				}
				for _, d := range f.Decls {
					if fd, ok := d.(*ast.FuncDecl); ok && fd.Pos() <= pos && pos < fd.End() {
						fn = fd.Name.Name
					}
				}
			}
			return filepath.ToSlash(filepath.Join(rel, filepath.Base(file))) + ":" + fn
		}
		report := func(pos token.Pos) {
			w := where(pos)
			if _, ok := replaceCallers[w]; ok {
				seen[w] = true
				return
			}
			bad = append(bad, fset.Position(pos).String()+" ("+w+")")
		}
		for sel, s := range info.Selections {
			fn, ok := s.Obj().(*types.Func)
			if !ok || !isStoreReplace(fn, s.Recv()) {
				continue
			}
			report(sel.Sel.Pos())
		}
		for id, obj := range info.Uses { // a method expression through an interface type, should Selections not carry it
			fn, ok := obj.(*types.Func)
			if !ok || fn.Name() != "Replace" {
				continue
			}
			if recv := fn.Type().(*types.Signature).Recv(); recv != nil && isStoreReplace(fn, recv.Type()) {
				if _, isSel := findSel(info, id); !isSel {
					report(id.Pos())
				}
			}
		}
	}
	if checked < 20 {
		t.Fatalf("only %d packages of the module were checked: the guard sees too little", checked)
	}
	slices.Sort(bad)
	bad = slices.Compact(bad)
	for _, b := range bad {
		t.Errorf("%s reaches a store's Replace: a document's file is written only through Document.replaceFile (R106), or the place is listed with its reason", b)
	}
	for k, why := range replaceCallers {
		if !seen[k] {
			t.Errorf("%s (%s) no longer reaches Replace: take it off the list", k, why)
		}
	}
}

// findSel reports whether id is the Sel of a selector expression that
// Selections already covers.
func findSel(info *types.Info, id *ast.Ident) (*types.Selection, bool) {
	for sel, s := range info.Selections {
		if sel.Sel == id {
			return s, true
		}
	}
	return nil, false
}
