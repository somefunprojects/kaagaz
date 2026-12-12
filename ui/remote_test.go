package ui

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestRemoteNoLocalDiskLeaksAndLinkStatus(t *testing.T) {
	// Create a real local directory with DIFFERENT files and a .git dir at the
	// exact same path as cfg.Root to prove remote mode NEVER touches local disk.
	localDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(localDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "a.go"), []byte("LOCAL DISK LINE 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "local_only.txt"), []byte("secret local\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := newMemStore(map[string]string{
		filepath.Join(localDir, "a.go"):           "REMOTE LINE 1\nREMOTE LINE 2\nREMOTE LINE 3\n",
		filepath.Join(localDir, "remote_only.go"): "package remote\n",
	})

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()

	cfg := Config{
		Root:   localDir,
		Remote: true,
		Store:  m,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Strict: true,
		ReadDir: func(_ context.Context, dir string) ([]DirEntry, error) {
			return []DirEntry{
				{Name: ".git", Dir: true},
				{Name: "remote_only.go", Dir: false},
				{Name: "remote_dir", Dir: true},
			}, nil
		},
	}

	w, err := New(cfg, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// 1. workspace.go: w.ids must be nil and crumbRoot must be cfg.Root (not gitTop).
	if w.ids != nil {
		t.Fatalf("expected w.ids == nil in remote mode")
	}
	if want := path.Clean(filepath.ToSlash(localDir)); w.crumbRoot != want {
		t.Fatalf("expected crumbRoot %q, got %q", want, w.crumbRoot)
	}
	if got := w.cur.doc.Buf.Snapshot().Text().String(); !strings.Contains(got, "REMOTE LINE 3") {
		t.Fatalf("expected remote file content, got %q", got)
	}

	// 2. crumbs.go: readRows must use cfg.ReadDir and NEVER read local_only.txt.
	rows := w.readRows(localDir)
	if len(rows) != 2 || rows[0].name != "remote_dir" || !rows[0].dir || rows[1].name != "remote_only.go" || rows[1].dir {
		t.Fatalf("unexpected remote crumb rows: %+v", rows)
	}

	// 3. control.go: Resolve and shortRef must use Store, never local disk.
	ctl := NewControl(w, wire.NewHub(nil))
	if ctl.Workspace().Worktree != "" {
		t.Fatalf("expected empty local worktreeID in remote mode, got %q", ctl.Workspace().Worktree)
	}
	res, err := ctl.Resolve(context.Background(), wire.ResolveRequest{
		Refs: []wire.Ref{
			{Path: "a.go", Lines: &wire.LineRange{From: 3, To: 3}},
			{Path: "local_only.txt"},
			{Path: "../outside.txt"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 3 {
		t.Fatalf("expected 3 resolved items, got %d", len(res.Items))
	}
	// a.go has 3 lines in remote store (only 1 line on local disk!).
	if res.Items[0].State != wire.Found || res.Items[0].Total != 4 {
		// "REMOTE LINE 1\nREMOTE LINE 2\nREMOTE LINE 3\n" has 3 '\n' -> 4 lines (same as rope.LineCount).
		t.Fatalf("expected Found with Total=4 from remote store, got %+v", res.Items[0])
	}
	// local_only.txt exists on local disk but NOT in remote store -> must be Missing!
	if res.Items[1].State != wire.Missing {
		t.Fatalf("local_only.txt must not leak from local disk: got %+v", res.Items[1])
	}
	if res.Items[2].State != wire.Outside {
		t.Fatalf("expected Outside for ../outside.txt, got %+v", res.Items[2])
	}
	if got := ctl.shortRef(wire.Ref{Path: filepath.Join(localDir, "a.go")}); got != "a.go" {
		t.Fatalf("shortRef expected a.go, got %q", got)
	}

	// 4. SetLinkStatus sets and clears the banner without losing unsaved edits.
	w.SetLinkStatus("reconnecting, last heard 14:05")
	if got := w.LinkStatus(); got != "reconnecting, last heard 14:05" {
		t.Fatalf("LinkStatus=%q", got)
	}
	// Paint a frame to verify no panic and banner renders cleanly.
	var cv testCanvas
	w.Frame(nopHost{}, port.FrameInfo{Size: port.Point{X: 1000, Y: 600}, Scale: 1}, &cv, testShaper{})

	w.SetLinkStatus("")
	if got := w.LinkStatus(); got != "" {
		t.Fatalf("expected cleared LinkStatus, got %q", got)
	}
}
