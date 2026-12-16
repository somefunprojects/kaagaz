package serve

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/wire"
)

// Opening a .go file excluded by GOFLAGS=-tags gets "no package metadata" from real gopls and leaves the folder stuck at "loading" with hover silent forever.
func TestZZRevOpenStartsFindingRealGoplsBuildTagsStuckLoading(t *testing.T) {
	bin := realOpenGopls(t)
	top := gwr3Repo(t, map[string]string{
		"go.mod": afMod,
		"a.go":   "package p\n\nfunc A() int { return 1 }\n",
		"t.go":   "//go:build !mytag\n\npackage p\n\nfunc T() {}\n",
	})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin, Env: append(os.Environ(), "GOFLAGS=-tags=mytag")})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
	t.Cleanup(h.Release)
	lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, nil)
	spy := &defSpy{Lookups: lk, ended: make(chan error, 4)}
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	open := openFunc(spy, h, top, life)

	// Open the tag-excluded file: build.Default.MatchFile says true, real gopls
	// answers "no package metadata for file", leaving status "loading".
	open(filepath.Join(top, "t.go"))
	select {
	case <-spy.ended:
	case <-time.After(15 * time.Second):
		t.Fatal("open warm did not finish")
	}
	// Opening a valid file next asks nothing because status is already "loading".
	open(filepath.Join(top, "a.go"))
	time.Sleep(300 * time.Millisecond)

	if st := h.Status(); st == front.StatusLoading || st == front.StatusStarting {
		t.Fatalf("stuck at status %q (HoverReady=%q) after opening GOFLAGS-excluded file then a.go", st, h.HoverReady())
	}
	if hr := h.HoverReady(); hr == "gopls loading" {
		t.Fatalf("HoverReady stuck at %q after opening GOFLAGS-excluded file then a.go", hr)
	}
}

// Opening a cgo file (import "C") under CGO_ENABLED=0 gets "no package metadata" from real gopls and leaves the folder stuck at "loading" with hover silent forever.
func TestZZRevOpenStartsFindingRealGoplsCgoOffStuckLoading(t *testing.T) {
	bin := realOpenGopls(t)
	top := gwr3Repo(t, map[string]string{
		"go.mod": afMod,
		"a.go":   "package p\n\nfunc A() int { return 1 }\n",
		"c.go":   "package p\n\nimport \"C\"\n\nfunc CF() {}\n",
	})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin, Env: append(os.Environ(), "CGO_ENABLED=0")})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
	t.Cleanup(h.Release)
	lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, nil)
	spy := &defSpy{Lookups: lk, ended: make(chan error, 4)}
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	open := openFunc(spy, h, top, life)

	open(filepath.Join(top, "c.go"))
	select {
	case <-spy.ended:
	case <-time.After(15 * time.Second):
		t.Fatal("open warm did not finish")
	}
	open(filepath.Join(top, "a.go"))
	time.Sleep(300 * time.Millisecond)

	if st := h.Status(); st == front.StatusLoading || st == front.StatusStarting {
		t.Fatalf("stuck at status %q (HoverReady=%q) after opening cgo file with CGO_ENABLED=0 then a.go", st, h.HoverReady())
	}
	if hr := h.HoverReady(); hr == "gopls loading" {
		t.Fatalf("HoverReady stuck at %q after opening cgo file with CGO_ENABLED=0 then a.go", hr)
	}
}

// gateDefSpy pauses openFunc's DefAt until release is closed (simulating the
// window inside MatchFile or before open's goroutine enters DefAt).
type gateDefSpy struct {
	lookupwire.Lookups
	entered chan struct{}
	release chan struct{}
	ended   chan error
}

func (g *gateDefSpy) DefAt(ctx context.Context, path string, line, col int, name string) (wire.LookupResult, error) {
	close(g.entered)
	<-g.release
	v, err := g.Lookups.DefAt(ctx, path, line, col, name)
	g.ended <- err
	return v, err
}
