package serve

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// SMALL (regression from editor c808c3258): End-to-end cold cmd-B on a symbol
// with two unmoved definitions while gopls is not running. On editor,
// index/lookup emitted "by name · gopls not running", which ui/definition.go:751
// stripped to "2 by name: Helper · gopls not running (+2 notes)" ("by name" once).
// On fc2584f57, index/lookup emits plain Fallback "by name" with Notes
// ["by name", "definitions from Go files only (go/parser), matched by name"],
// so ui/definition.go:751 fails to match " · by name · " and the strip and
// results header duplicate "by name": "2 by name: Helper · by name (+1 notes)".
func TestZZWalkWordSmallNeonMultiHitByNameStripDuplicatesByName(t *testing.T) {
	files := map[string]string{
		"go.mod": afMod,
		"a.go":   "package p\n\nvar _ = Helper\n",
		"b.go":   "package p\n\nfunc Helper() {}\n",
		"c.go":   "package p\n\nfunc Helper() {}\n",
	}
	r := revmapWindow(t, "a.go", files)
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	ls := &warmLS{top: r.top, load: make(chan struct{}), entered: make(chan struct{}, 8)}
	life, stop := context.WithCancel(context.Background())
	t.Cleanup(func() {
		stop()
		close(ls.load)
	})
	f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: &fakeOv{}, root: r.top}
	lk := lookupwire.New(lookup.New(ws, ls), f.sync).(lookupwire.Fast)
	r.l.W.SetDefFast(defFastFunc(lk, life))

	r.ask("Helper")
	r.until("by-name results strip", func() bool {
		return !r.l.W.Busy() && strings.Contains(r.l.W.Message(), "by name")
	})
	msg := r.l.W.Message()
	if strings.Count(msg, "by name") != 1 {
		t.Fatalf("unmoved multi-hit by-name strip duplicated %q: %q", "by name", msg)
	}
}
