package ui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// cutASymlinkAwareStore simulates a remote POSIX store where <root>/inner is
// a symlink to <root>/sub/deep, so <root>/inner/../target.txt resolves to
// <root>/sub/target.txt (NOT <root>/target.txt).
type cutASymlinkAwareStore struct {
	filestore.Store
	root string
}

func (s *cutASymlinkAwareStore) rewrite(name string) string {
	sl := filepath.ToSlash(name)
	prefix := filepath.ToSlash(s.root) + "/inner/../"
	if rest, ok := strings.CutPrefix(sl, prefix); ok {
		return filepath.ToSlash(s.root) + "/sub/" + rest
	}
	return name
}

func (s *cutASymlinkAwareStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	return s.Store.Stat(ctx, s.rewrite(name))
}

func (s *cutASymlinkAwareStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	return s.Store.Read(ctx, s.rewrite(name))
}

func TestZZRevCutARemoteControlResolveSymlinkDotDotPathNotLexicallyCollapsed(t *testing.T) {
	virtualRoot := "/remote/ctrl-symlink-dotdot"
	base := newMemStore(map[string]string{
		filepath.Join(virtualRoot, "open.go"):        "package main\nfunc main() {}\n",
		filepath.Join(virtualRoot, "target.txt"):     "decoy at root\n",
		filepath.Join(virtualRoot, "sub/target.txt"): "line1\nline2\nline3\n",
	})
	st := &cutASymlinkAwareStore{Store: base, root: virtualRoot}

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()

	w, err := New(Config{
		Root:   virtualRoot,
		Remote: true,
		Store:  st,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Strict: true,
	}, "open.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	ctl := NewControl(w, wire.NewHub(nil))
	res, err := ctl.Resolve(context.Background(), wire.ResolveRequest{
		Refs: []wire.Ref{{Path: "inner/../target.txt", Lines: &wire.LineRange{From: 2, To: 2}}},
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].State != wire.Found {
		t.Fatalf("Resolve items = %+v, want 1 Found item", res.Items)
	}
	// target.txt at root has only 2 lines ("decoy at root\n"), whereas
	// sub/target.txt has 4 lines ("line1\nline2\nline3\n").
	// Out.Path must NOT be lexically collapsed to "target.txt" (the decoy).
	if res.Items[0].Path == "target.txt" {
		t.Fatalf("Resolve returned wrong lexically-collapsed Path=%q (decoy at root) with Total=%d from sub/target.txt", res.Items[0].Path, res.Items[0].Total)
	}
}
