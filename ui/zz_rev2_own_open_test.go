package ui

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Attack 3: an unsaved go.mod or go.work is Go-relevant and fed by
// lookup/serve's feed.update(), so opening a .go file while either is unsaved
// must NOT tell SetOpened (or openFunc would feed it and race clicks / leave
// an overlay open in gopls).
func TestZZRev2OwnOpenGoModUnsavedTellsNothing(t *testing.T) {
	for _, modFile := range []string{"go.mod", "go.work"} {
		t.Run(modFile, func(t *testing.T) {
			files := map[string]string{
				"go.mod": "module example.com/p\n\ngo 1.21\n",
				"a.go":   "package a\n",
				"b.go":   "package a\n",
			}
			paths := []string{"a.go", "b.go", "go.mod"}
			if modFile == "go.work" {
				files["go.work"] = "go 1.21\n\nuse .\n"
				paths = append(paths, "go.work")
			}
			w, _, s := gatedWorkspace(t, files)
			w.SetPaths(func(context.Context, bool) ([]string, error) { return paths, nil })
			ctl := NewControl(w, wire.NewHub(nil))
			var got []string
			ctl.SetOpened(func(p string) { got = append(got, p) })
			s.settle()

			s.open(modFile)
			s.typeText("\n// unsaved\n")
			if !w.tabs[modFile].doc.Modified() {
				t.Fatalf("%s not modified", modFile)
			}
			s.openedQuick("b.go")
			wantTold(t, w, &got, "own open of b.go while "+modFile+" is unsaved")
		})
	}
}
