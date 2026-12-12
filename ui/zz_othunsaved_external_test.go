package ui

// Review (other-unsaved, Opus): a question asked inside a file another
// editor holds unsaved marks every hit, External ones too (finish.go: an
// External place of a name read in other text is Stale, Fed -1). gopls read
// the other editor's text at the click, so the library place may be the
// definition of another name in that text (same spelling, another type's
// method). An External hit carries no Disk hash (externalHit never stamps
// one), and the editor's Fed check runs only for a hit with a known Disk
// (sameText), so the mark is never read: the library file opens as the
// definition. Wanted: refused as changed, like an inside hit with the mark.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZOthUnsavedExternalMarkedHitRefused(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "helper.go")
	if err := os.WriteFile(lib, []byte("package io\n\nfunc Helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, moved := range []bool{false, true} {
		_, w, s := newLibNameLoopWorkspace(t, map[string]string{"a.go": defSrc})
		// as finish makes it: no Disk for an External place
		hit := wire.LookupHit{Path: lib, Line: 3, Col: 6, External: true, Lib: "io · go1.99"}
		if moved {
			hit.Stale, hit.Fed = true, -1 // lookup.FedMoved: counted in another editor's text
		}
		w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) {
			return wire.LookupResult{Layer: wire.LayerGopls, Stale: moved, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{hit}}}}, nil
		})
		at := strings.Index(defSrc, "Helper")
		w.FileEditor().SetSelection(at, at)
		if !w.Run(s.h, CmdDefinition) {
			t.Fatal("CmdDefinition returned false")
		}
		s.settle()
		msg := w.Message()
		switch {
		case !moved && w.cur.path != lib:
			t.Fatalf("premise: an unmarked library hit lands (at %s, %q)", w.cur.path, msg)
		case moved && (w.cur.path != "a.go" || msg != "not shown: changed"):
			t.Errorf("a library hit counted in another editor's text: at %s, %q; want a.go, not shown: changed", w.cur.path, msg)
		}
	}
}
