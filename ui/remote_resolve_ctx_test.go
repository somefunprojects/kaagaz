package ui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

type cutABlockingReadStore struct {
	filestore.Store
	blockReadSuffix string
	enteredOnce     sync.Once
	entered         chan struct{}
	unblock         chan struct{}
	lastStatPath    string
	mu              sync.Mutex
}

func (s *cutABlockingReadStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	s.mu.Lock()
	s.lastStatPath = name
	s.mu.Unlock()
	if strings.Contains(filepath.ToSlash(name), "/../") {
		return filestore.Identity{}, wire.ErrOutside
	}
	if strings.HasSuffix(filepath.ToSlash(name), s.blockReadSuffix) {
		return filestore.Identity{Exists: true, Kind: filestore.Regular, Size: 12}, nil
	}
	return s.Store.Stat(ctx, name)
}

func (s *cutABlockingReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if strings.HasSuffix(filepath.ToSlash(name), s.blockReadSuffix) {
		s.enteredOnce.Do(func() { close(s.entered) })
		select {
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		case <-s.unblock:
			return nil, filestore.Identity{}, errors.New("test cleanup unblock")
		}
	}
	return s.Store.Read(ctx, name)
}

func TestCutARemoteControlResolveReadCancelAndDotDotPreserved(t *testing.T) {
	virtualRoot := "/remote/ctrl-read-cancel"
	base := newMemStore(map[string]string{
		filepath.Join(virtualRoot, "open.go"): "package main\nfunc main() {}\n",
	})
	st := &cutABlockingReadStore{
		Store:           base,
		blockReadSuffix: "/slowread.go",
		entered:         make(chan struct{}),
		unblock:         make(chan struct{}),
	}
	defer close(st.unblock)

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

	// 1. Resolve cancels promptly when Store.Read blocks.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		_, rerr := ctl.Resolve(ctx, wire.ResolveRequest{
			Refs: []wire.Ref{{Path: "slowread.go"}},
		})
		errCh <- rerr
	}()

	select {
	case <-st.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("Control.Resolve never reached Store.Read")
	}

	select {
	case rerr := <-errCh:
		if !errors.Is(rerr, context.DeadlineExceeded) {
			t.Fatalf("Control.Resolve err = %v, want context.DeadlineExceeded", rerr)
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("Control.Resolve hung in Store.Read after ctx expired")
	}

	// 2. Resolve preserves ".." in store path so remote Store can reject symlink+".." escapes.
	res, err := ctl.Resolve(context.Background(), wire.ResolveRequest{
		Refs: []wire.Ref{{Path: "inner/../secret.txt"}},
	})
	if err != nil {
		t.Fatalf("Resolve(inner/../secret.txt): %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].State != wire.Outside {
		t.Fatalf("Resolve(inner/../secret.txt) = %+v, want wire.Outside", res.Items)
	}
}

func TestCutARemoteControlShowAndCommentSymlinkDotDotReachesRealFile(t *testing.T) {
	virtualRoot := "/remote/ctrl-show-comment-dotdot"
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

	// Pump frames so Control.Show / Control.Comment jobs run.
	stopPump := make(chan struct{})
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stopPump:
				return
			case <-tk.C:
				w.runJobs(nopHost{})
			}
		}
	}()
	defer func() {
		close(stopPump)
		<-pumpDone
	}()

	ctl := NewControl(w, wire.NewHub(nil))

	// 1. Control.Show opens inner/../target.txt and reads sub/target.txt, not root decoy.
	info, err := ctl.Show(context.Background(), wire.ShowRequest{
		Kind: wire.ShowFile,
		Ref:  wire.Ref{Path: "inner/../target.txt", Lines: &wire.LineRange{From: 2, To: 2}},
	})
	if err != nil {
		t.Fatalf("Show(inner/../target.txt): %v", err)
	}
	if info.Path != "inner/../target.txt" {
		t.Fatalf("Show Path = %q, want %q", info.Path, "inner/../target.txt")
	}
	doc := w.DocumentOf(info.Path)
	if doc == nil {
		t.Fatalf("DocumentOf(%q) = nil", info.Path)
	}
	if got := doc.Buf.Snapshot().Text().String(); got != "line1\nline2\nline3\n" {
		t.Fatalf("opened document text = %q, want real sub/target.txt content", got)
	}

	// 2. Control.Comment anchors on sub/target.txt line 2 ("line2"), not the root decoy.
	cinfo, err := ctl.Comment(context.Background(), wire.CommentRequest{
		Ref:  wire.Ref{Path: virtualRoot + "/inner/../target.txt", Lines: &wire.LineRange{From: 2, To: 2}},
		Body: "check line 2",
	})
	if err != nil {
		t.Fatalf("Comment(inner/../target.txt:2): %v", err)
	}
	if cinfo.ID == "" {
		t.Fatalf("Comment returned empty ID")
	}
	v, ok := book.Get(comments.ID(cinfo.ID))
	if !ok || v.Path != "inner/../target.txt" || v.Anchor.Quote != "line2" {
		t.Fatalf("comment = (%+v, %v), want Path=inner/../target.txt Quote=line2", v, ok)
	}

	// 3. sealcheck diskText and confineReplacePath also preserve "..".
	if text, why := w.diskText(context.Background(), "inner/../target.txt"); why != "" || text != "line1\nline2\nline3\n" {
		t.Fatalf("diskText = (%q, %q), want sub/target.txt with empty why", text, why)
	}
	rel, abs, err := w.confineReplacePath("inner/../target.txt")
	if err != nil || rel != "inner/../target.txt" || abs != virtualRoot+"/inner/../target.txt" {
		t.Fatalf("confineReplacePath = (%q, %q, %v), want (%q, %q, nil)", rel, abs, err, "inner/../target.txt", virtualRoot+"/inner/../target.txt")
	}
}
