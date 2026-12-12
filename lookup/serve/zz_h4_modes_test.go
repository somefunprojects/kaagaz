package serve

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/wire"
)

// Promise 6 through the service: ModeOff answers nothing (said); ModeIndex
// answers by name from the index, labelled with the index's own words and
// gopls's ErrOff sentence, and never starts gopls; the status says off.
func TestH4ModesThroughTheService(t *testing.T) {
	top := t.TempDir()
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	os.WriteFile(filepath.Join(top, "go.mod"), []byte("module example.com/x\n\ngo 1.21\n"), 0o644)
	os.WriteFile(filepath.Join(top, "a.go"), []byte("package x\n\nfunc Two() int { return 2 }\n\nvar _ = Two()\n"), 0o644)
	t.Setenv("PATH", t.TempDir()) // no gopls, should anything try
	t.Setenv("GOPATH", t.TempDir())
	var mu sync.Mutex
	var got []front.Status
	l, _, h, err := lookups(top, "", nil, Options{Mode: front.ModeOff, Status: func(s front.Status) {
		mu.Lock()
		got = append(got, s)
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	ctx := context.Background()
	res, err := l.Def(ctx, wire.SymbolRequest{Name: "Two"})
	if err != nil || res.Fallback != lookup.NoteLookupsOff || hits(res) != 0 || res.Layer != "" {
		t.Fatalf("off: %+v %v", res, err)
	}
	if res, _ := l.DefAt(ctx, "a.go", 5, 9, "Two"); res.Fallback != lookup.NoteLookupsOff {
		t.Fatalf("off, cmd-click: %+v", res)
	}
	h.SetMode(front.ModeIndex)
	res, err = l.DefAt(ctx, "a.go", 5, 9, "Two")
	if err != nil || res.Layer != "" || res.Fallback != lookup.ErrIndexOnly.Error() || hits(res) != 0 { // gopls-wait: search only
		t.Fatalf("index: %+v %v", res, err)
	}
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != front.StatusOff {
		t.Fatalf("statuses %q, want [off]", got)
	}
}
