package ui

// Review (other-unsaved): when editor B clicks a name inside a file x.go that
// editor A has unsaved in gopls, index/lookup/finish.go marks External hits
// (GOROOT / GOMODCACHE) with Stale: true, Fed: lookup.FedMoved (-1) and leaves
// Disk as the zero hash (external files are not in snap.Files).
//
// In ui/definition.go:sameText, the hit.Fed != rev check is guarded by
// `if known && d.fed(hit)` where `known := hit.Disk != [32]byte{}`. Because
// Disk is zero for External hits, known is false, FedMoved is ignored, and
// editor B jumps unmarked into the wrong stdlib/module file instead of seeing
// "not shown: changed".

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZOthUnsavedExternalHitFedMovedRefusedAsChanged(t *testing.T) {
	extDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	libPath := filepath.Join(extDir, "reader.go")
	const libSrc = "package bytes\n\nfunc Helper() {}\n"
	if err := os.WriteFile(libPath, []byte(libSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, open := range []bool{false, true} {
		name := "unopened"
		if open {
			name = "open"
		}
		t.Run(name, func(t *testing.T) {
			_, w, s := newLibNameLoopWorkspace(t, lineFiles())
			r := &defRig{surface: s, asked: make(chan *defAsked, 8)}
			end := make(chan struct{})
			t.Cleanup(func() { close(end) })
			w.SetDef(func(_ context.Context, q DefRequest) (wire.LookupResult, error) {
				a := &defAsked{name: q.Name, answer: make(chan wire.LookupResult, 1), err: make(chan error, 1)}
				r.asked <- a
				select {
				case v := <-a.answer:
					return v, nil
				case err := <-a.err:
					return wire.LookupResult{}, err
				case <-end:
					return wire.LookupResult{}, context.Canceled
				}
			})
			w.Event(s.h, port.FocusEvent{Focused: true})
			if err := w.Open(s.h, "a.go", nil); err != nil {
				t.Fatal(err)
			}
			s.settle()
			if open {
				if !w.addLib(libPath, "bytes · go1.25.1") {
					t.Fatal("premise: addLib refused")
				}
				if err := w.Open(s.h, libPath, nil); err != nil {
					t.Fatal(err)
				}
				s.settle()
				if err := w.Open(s.h, "a.go", nil); err != nil {
					t.Fatal(err)
				}
				s.settle()
			}
			// Exact shape finish.go emits for mixed && hits[i].External:
			// External: true, Lib: non-empty, Stale: true, Fed: -1 (FedMoved), Disk: zero.
			hit := wire.LookupHit{
				Path:     libPath,
				Line:     3,
				Col:      6,
				Text:     "func Helper() {}",
				External: true,
				Lib:      "bytes · go1.25.1",
				Stale:    true,
				Fed:      -1,
			}
			a := r.click("Helper")
			a.answer <- wire.LookupResult{
				Layer:  wire.LayerGopls,
				Stale:  true,
				Groups: []wire.HitGroup{{Hits: []wire.LookupHit{hit}}},
			}
			s.settle()
			if w.cur.path != "a.go" || w.Message() != "not shown: changed" {
				t.Errorf("open=%v: External hit with FedMoved (-1) and zero Disk landed at %q with msg %q; want stay at a.go with %q",
					open, w.cur.path, w.Message(), "not shown: changed")
			}
		})
	}
}
