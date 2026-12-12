package server

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZXfamR1NonGoSymlinkToGoNotFedEmpty: gatherOverlays strips Text to ""
// (keeping Large=false) for any non-Go path. When the unsaved buffer reaches
// a Go file through a non-Go symlink via a path containing ".." (e.g.
// "sub/../alias.txt", which remote preserves for POSIX confinement per
// remote/DECISIONS.md §2a) or an absolute path, Server.confine returns the
// resolved target path ("a.go") as clean. Then "!front.GoRelevant(clean) &&
// front.GoRelevant(name)" is false: updateWith feeds an empty string "" to
// gopls for a.go, marks dirty["a.go"] with a positive revision, emits no
// NoteUnfed, and lets Rename proceed against an emptied a.go.
func TestZZXfamR1NonGoSymlinkToGoNotFedEmpty(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"a"})
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "a.go"), filepath.Join(repo, "alias.txt")); err != nil {
		t.Fatal(err)
	}

	o := &zzFeedOpener{}
	s := zzFeedServer(t, repo, o)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	rc, err := remote.NewClient(ctx, remote.ClientOptions{
		Root:      "/remote/zzsym",
		Workspace: wire.Workspace{ID: "ws-zz-feed"},
		Dial: func(dctx context.Context) (io.ReadWriteCloser, error) {
			c1, c2 := net.Pipe()
			go func() { _ = s.ServeStream(dctx, c2) }()
			return c1, nil
		},
		PingInterval: -1,
		BackoffMin:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rc.Close() })
	if err := rc.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}

	const unsaved = "package zzfeed\n\n// unsaved edit via alias.txt\nfunc Fooa() {}\n"
	clear := rc.SetUnsaved(func() []remote.DirtyOverlay {
		return []remote.DirtyOverlay{{
			Path: "sub/../alias.txt",
			Rev:  5,
			Text: unsaved,
		}}
	})
	defer clear()

	res, err := rc.Search(ctx, wire.SearchRequest{Pattern: "Fooa"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	o.mu.Lock()
	opened := append([]string(nil), o.opened...)
	o.mu.Unlock()

	if slices.Contains(opened, "a.go\x00") {
		t.Errorf("non-Go symlink alias.txt -> a.go fed EMPTY text \"\" to gopls for a.go (opened=%q, notes=%q)", opened, res.Notes)
	}
	fedReal := slices.Contains(opened, "a.go\x00"+unsaved)
	hasUnfed := slices.ContainsFunc(res.Notes, func(n string) bool { return strings.Contains(n, lookup.NoteUnfed) })
	if !fedReal && !hasUnfed {
		t.Errorf("non-Go symlink alias.txt -> a.go neither fed unsaved text nor emitted NoteUnfed (opened=%q, notes=%q)", opened, res.Notes)
	}

	// If the server did not feed the real unsaved text, Rename must refuse for
	// unfed/unsent edits rather than running gopls against an emptied a.go.
	if !fedReal {
		_, rerr := rc.Rename(ctx, "a.go", 3, 6, "Bar")
		if rerr == nil || !strings.Contains(rerr.Error(), "rename refused") {
			t.Errorf("Rename with unsaved alias.txt -> a.go err = %v; want \"rename refused\" (opened=%q)", rerr, opened)
		}
	}
}
