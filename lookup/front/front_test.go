package front

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

const srcA = "package a\n\nfunc Hello() int { return 1 }\n\nvar X = Hello()\n"

// atCall is Hello in "var X = Hello()" (1-based line 5, byte col 9).
func atCall(root string) lookup.Loc {
	return lookup.Loc{Path: filepath.Join(root, "a.go"), Line: 5, Col: 9}
}

func realTemp(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRepo is a worktree with a .git directory, a module and a.go.
func newRepo(t *testing.T) string {
	root := realTemp(t)
	write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(root, "go.mod"), "module example.com/a\n\ngo 1.21\n")
	write(t, filepath.Join(root, "a.go"), srcA)
	return root
}

// linkedWorktree adds a linked worktree of main (its .git is a gitdir file).
func linkedWorktree(t *testing.T, main string) string {
	root := realTemp(t)
	gd := filepath.Join(main, ".git", "worktrees", "wt")
	write(t, filepath.Join(gd, "HEAD"), "ref: refs/heads/wt\n")
	write(t, filepath.Join(gd, "commondir"), "../..\n")
	write(t, filepath.Join(gd, "gitdir"), filepath.Join(root, ".git")+"\n")
	write(t, filepath.Join(root, ".git"), "gitdir: "+gd+"\n")
	write(t, filepath.Join(root, "go.mod"), "module example.com/a\n\ngo 1.21\n")
	write(t, filepath.Join(root, "a.go"), srcA)
	return root
}

// hasFolder: r, a didChangeWorkspaceFolders record, lists root under key
// ("added" or "removed"), compared by whole URI. Never by a substring of
// the params: the test roots are .../TestName<random digits>/001, 002 …,
// so one root's base name ("003") can sit in another's parent's digits;
// TestH4IdleFolderDrop and TestH4TwoEditorsOneRepo failed about 1 run in
// 100 on that, with main's removal read as wt's (zz_folderuri_test.go).
func hasFolder(r rec, key, root string) bool {
	var p struct {
		Event map[string][]struct {
			URI string `json:"uri"`
		} `json:"event"`
	}
	want, err := goplsclient.PathToURI(root)
	if err != nil || json.Unmarshal(r.Params, &p) != nil {
		return false
	}
	return slices.ContainsFunc(p.Event[key], func(f struct {
		URI string `json:"uri"`
	}) bool {
		return f.URI == want
	})
}

// hooked is a Front whose stop events arrive on a channel; it is shut
// down at cleanup.
type hooked struct {
	*Front
	stop chan string
}

func newHooked(t *testing.T, o Options) *hooked {
	h := &hooked{Front: New(o), stop: make(chan string, 4096)}
	h.onStop = func(_, reason string) {
		select { // never block the reap: a test that reads no stops would hold Shutdown (rev2 under load: 75 stops, 64 buffered)
		case h.stop <- reason:
		default:
		}
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := h.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
	})
	return h
}

func wait(t *testing.T, ch chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("event %q, want %q", got, want)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("no %q event in 30 s", want)
	}
}

// snapOf is the index snapshot of the worktree holding p, as the Service
// takes it before asking.
func snapOf(t *testing.T, p string) *workspace.Snapshot {
	t.Helper()
	ws, err := workspace.Open(context.Background(), filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	s, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// def asks Definition at at with a fresh snapshot.
func (h *hooked) def(ctx context.Context, t *testing.T, at lookup.Loc) (lookup.Answer, error) {
	t.Helper()
	return h.Definition(ctx, at, snapOf(t, at.Path))
}

// answer is def that must answer.
func (h *hooked) answer(t *testing.T, at lookup.Loc) lookup.Answer {
	t.Helper()
	ans, err := h.def(context.Background(), t, at)
	if err != nil {
		t.Fatalf("Definition: %v", err)
	}
	return ans
}

func defJSON(root string, line, char int) string {
	uri, _ := goplsclient.PathToURI(filepath.Join(root, "a.go"))
	b, _ := json.Marshal([]any{map[string]any{"uri": uri, "range": map[string]any{
		"start": map[string]int{"line": line, "character": char},
		"end":   map[string]int{"line": line, "character": char + 5}}}})
	return string(b)
}

func TestOffWithoutBinary(t *testing.T) {
	root := newRepo(t)
	for _, o := range []Options{{Binary: filepath.Join(realTemp(t), "no-gopls")}, {Off: true, Binary: os.Args[0]}} {
		fr := New(o)
		if _, err := fr.Definition(context.Background(), atCall(root), snapOf(t, root+"/a.go")); !errors.Is(err, lookup.ErrOff) {
			t.Fatalf("%+v: Definition = %v, want ErrOff", o, err)
		}
		if len(fr.repos) != 0 {
			t.Fatalf("%+v: repo records made", o)
		}
		_ = fr.Shutdown(context.Background())
	}
}

// The first query starts gopls and waits for it within its context; one
// cut by its deadline fails with the context's error (the Service says
// "gopls slow"). No warm-up: gopls itself waits for its load (DECISIONS).
func TestLazyStartWaitsWithinContext(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fk.set("hold", "")
	fk.set("def.json", defJSON(root, 2, 5))
	h := newHooked(t, fk.options())
	if got := fk.log(); len(got) != 0 {
		t.Fatalf("gopls started before any query: %v", got)
	}
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_, err := h.def(ctx, t, atCall(root))
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Definition while gopls holds = %v, want DeadlineExceeded", err)
		}
	}
	fk.unset("hold")
	ans := h.answer(t, atCall(root))
	want := lookup.Loc{Path: filepath.Join(root, "a.go"), Line: 3, Col: 6}
	if len(ans.Locs) != 1 || ans.Locs[0] != want {
		t.Fatalf("Locs = %+v, want %+v", ans.Locs, want)
	}
	if !strings.Contains(ans.Build, "/") || ans.Unfed != 0 {
		t.Fatalf("Build = %q, Unfed = %d", ans.Build, ans.Unfed)
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d gopls starts, want 1", n)
	}
	adds := fk.methods("workspace/didChangeWorkspaceFolders")
	if len(adds) != 1 || !hasFolder(adds[0], "added", root) {
		t.Fatalf("folder adds = %v", adds)
	}
}

// Each query forwards the Go-relevant files whose hash changed in its
// snapshot since the last query, as one batch; nothing when none did.
func TestChangesForwarded(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	h := newHooked(t, fk.options())
	a := filepath.Join(root, "a.go")
	h.answer(t, atCall(root))
	write(t, filepath.Join(root, "README.md"), "# not Go\n")
	h.answer(t, atCall(root))
	if b := fk.methods("workspace/didChangeWatchedFiles"); len(b) != 0 {
		t.Fatalf("a .md write was forwarded: %v", b)
	}
	write(t, a, srcA+"\nvar Y = 2\n")
	write(t, filepath.Join(root, "sub", "b.go"), "package sub\n")
	h.answer(t, atCall(root))
	h.answer(t, atCall(root)) // no change: no batch
	// The fake logs in arrival order, so the answers prove the batches logged.
	b := fk.methods("workspace/didChangeWatchedFiles")
	if len(b) != 1 {
		t.Fatalf("batches = %v", b)
	}
	if got := changes(t, b[0]); got != "a.go:2 b.go:1" {
		t.Fatalf("batch = %s", got)
	}
	if err := os.Remove(filepath.Join(root, "sub", "b.go")); err != nil {
		t.Fatal(err)
	}
	h.answer(t, atCall(root))
	if b := fk.methods("workspace/didChangeWatchedFiles"); len(b) != 2 || changes(t, b[1]) != "b.go:3" {
		t.Fatalf("deletion: %v", b)
	}
}

// changes is a didChangeWatchedFiles record as "base:type ...", sorted.
func changes(t *testing.T, r rec) string {
	var p struct {
		Changes []struct {
			URI  string `json:"uri"`
			Type int    `json:"type"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(r.Params, &p); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range p.Changes {
		out = append(out, fmt.Sprintf("%s:%d", filepath.Base(c.URI), c.Type))
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestOverlaysForwarded(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	a := filepath.Join(root, "a.go")
	h := newHooked(t, fk.options())
	if err := h.Open(a, 3, srcA+"// dirty\n"); err != nil {
		t.Fatal(err)
	}
	if got := fk.log(); len(got) != 0 {
		t.Fatal("Open started gopls")
	}
	h.answer(t, atCall(root))
	if err := h.Open(a, 4, srcA+"// dirtier\n"); err != nil {
		t.Fatal(err)
	}
	h.answer(t, atCall(root))          // gopls has handled the didChange
	if err := h.Close(a); err != nil { // saved: gopls reads disk again
		t.Fatal(err)
	}
	h.answer(t, atCall(root))
	var order []string
	for _, r := range fk.log() {
		switch r.Method {
		case "workspace/didChangeWorkspaceFolders", "textDocument/didOpen", "textDocument/didChange", "textDocument/didClose":
			order = append(order, r.Method)
		}
	}
	want := []string{"workspace/didChangeWorkspaceFolders", "textDocument/didOpen", "textDocument/didChange", "textDocument/didClose"}
	if strings.Join(order, " ") != strings.Join(want, " ") {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

// An overlay closed before gopls runs is dropped: not replayed at the load.
func TestClosedOverlayNotReplayed(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	a := filepath.Join(root, "a.go")
	h := newHooked(t, fk.options())
	if err := h.Open(a, 1, srcA+"// dirty\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(a); err != nil {
		t.Fatal(err)
	}
	h.answer(t, atCall(root))
	if n := len(fk.methods("textDocument/didOpen")) + len(fk.methods("textDocument/didClose")); n != 0 {
		t.Fatalf("%d didOpen/didClose sent for an overlay closed before the load", n)
	}
}

func TestCrashRetryThenRestart(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	a := filepath.Join(root, "a.go")
	h := newHooked(t, fk.options())
	if err := h.Open(a, 7, srcA); err != nil {
		t.Fatal(err)
	}
	h.answer(t, atCall(root))
	fk.set("crash", "")
	_, err := h.def(context.Background(), t, atCall(root))
	var re *lookup.RetryError
	if !errors.As(err, &re) || re.Reason != "crashed" || !errors.Is(err, lookup.ErrRetry) {
		t.Fatalf("Definition on crash = %v, want RetryError crashed", err)
	}
	wait(t, h.stop, "crashed")
	h.answer(t, atCall(root)) // restarts
	starts := fk.methods("start")
	if len(starts) != 2 {
		t.Fatalf("%d starts, want 2", len(starts))
	}
	replayed, added := false, false
	for _, r := range fk.methods("textDocument/didOpen") {
		replayed = replayed || r.PID == starts[1].PID
	}
	for _, r := range fk.methods("workspace/didChangeWorkspaceFolders") {
		added = added || r.PID == starts[1].PID
	}
	if !replayed || !added {
		t.Fatalf("new gopls: folder added %v, overlay replayed %v", added, replayed)
	}
}

func TestNoFolder(t *testing.T) {
	fk := newFake(t)
	h := newHooked(t, fk.options())
	root := realTemp(t)
	write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(root, "x.go"), "package x\n")
	outside := realTemp(t)
	write(t, filepath.Join(outside, "go.mod"), "module m\n")
	write(t, filepath.Join(outside, "y.go"), "package y\n")
	snap := snapOf(t, filepath.Join(root, "x.go"))
	for _, p := range []string{filepath.Join(root, "x.go"), filepath.Join(outside, "y.go")} {
		if _, err := h.Definition(context.Background(), lookup.Loc{Path: p, Line: 1, Col: 9}, snap); !errors.Is(err, lookup.ErrNoFolder) {
			t.Fatalf("%s: %v, want ErrNoFolder", p, err)
		}
	}
	if len(fk.log()) != 0 {
		t.Fatal("gopls started")
	}
}

// A snapshot of another worktree than the file's is refused: its hashes
// say nothing about the file's folder.
func TestSnapshotOfAnotherWorktree(t *testing.T) {
	fk := newFake(t)
	main := newRepo(t)
	wt := linkedWorktree(t, main)
	h := newHooked(t, fk.options())
	if _, err := h.Definition(context.Background(), atCall(main), snapOf(t, filepath.Join(wt, "a.go"))); !errors.Is(err, lookup.ErrBadRequest) {
		t.Fatalf("Definition = %v, want ErrBadRequest", err)
	}
	if _, err := h.Definition(context.Background(), atCall(main), nil); !errors.Is(err, lookup.ErrBadRequest) {
		t.Fatalf("no snapshot: %v, want ErrBadRequest", err)
	}
}

func TestNoIdent(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	h := newHooked(t, fk.options())
	h.answer(t, atCall(root))
	fk.set("def.json", "ERR:no identifier found")
	if _, err := h.def(context.Background(), t, atCall(root)); !errors.Is(err, lookup.ErrNoIdent) {
		t.Fatalf("Definition = %v, want ErrNoIdent", err)
	}
}

func TestReferencesIncludeDeclaration(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fk.set("refs.json", defJSON(root, 4, 8))
	h := newHooked(t, fk.options())
	ans, err := h.References(context.Background(), atCall(root), snapOf(t, root+"/a.go"))
	if err != nil || len(ans.Locs) != 1 || ans.Locs[0].Line != 5 || ans.Locs[0].Col != 9 {
		t.Fatalf("References = %+v, %v", ans, err)
	}
	refs := fk.methods("textDocument/references")
	if len(refs) != 1 || !strings.Contains(string(refs[0].Params), `"includeDeclaration":true`) {
		t.Fatalf("references sent: %v", refs)
	}
}

func TestTwoWorktreesOneGopls(t *testing.T) {
	fk := newFake(t)
	main := newRepo(t)
	wt := linkedWorktree(t, main)
	h := newHooked(t, fk.options())
	h.answer(t, atCall(main))
	h.answer(t, atCall(wt))
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d gopls processes, want 1", n)
	}
	adds := fk.methods("workspace/didChangeWorkspaceFolders")
	if len(adds) != 2 || !hasFolder(adds[1], "added", wt) {
		t.Fatalf("folder adds = %v", adds)
	}
	if len(h.repos) != 1 {
		t.Fatalf("%d repos, want 1", len(h.repos))
	}
}

func TestIdleShutdown(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	o := fk.options()
	o.Idle = 50 * time.Millisecond
	h := newHooked(t, o)
	h.answer(t, atCall(root))
	wait(t, h.stop, "idle")
	if n := len(fk.methods("exit")); n != 1 {
		t.Fatalf("%d exits after idle, want 1", n)
	}
	h.answer(t, atCall(root))
	if n := len(fk.methods("start")); n != 2 {
		t.Fatalf("%d starts, want 2", n)
	}
}

func TestBuildTags(t *testing.T) {
	root := newRepo(t)
	b := goBuild(root, append(os.Environ(), "GOFLAGS=-tags=foo,bar -mod=mod"))
	if !strings.HasSuffix(b, "/"+runtimeArch(t, root)+" tags=foo,bar") {
		t.Fatalf("Build = %q", b)
	}
	if b := goBuild(filepath.Join(root, "missing"), nil); b != "" {
		t.Fatalf("Build in a missing dir = %q, want unknown", b)
	}
}

func runtimeArch(t *testing.T, dir string) string {
	t.Helper()
	b := goBuild(dir, append(os.Environ(), "GOFLAGS="))
	_, arch, ok := strings.Cut(b, "/")
	if !ok {
		t.Fatalf("Build = %q", b)
	}
	return arch
}

// R49b's narrowed promise: Go files gopls may read that the snapshot
// leaves out (gitignored; over the size limit, in the zz test) are counted
// at the load, so the Service can say so; none, none said. A gitignored
// folder is never walked and not counted (manager's ruling, 2026-11-26).
func TestUnfedCounted(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	write(t, filepath.Join(root, ".gitignore"), "gen/\nz.go\n")
	write(t, filepath.Join(root, "gen", "x.go"), "package gen\n")
	write(t, filepath.Join(root, "z.go"), "package a\n")
	write(t, filepath.Join(root, "testdata", "t.go"), "package t\n") // gopls skips it: not counted
	h := newHooked(t, fk.options())
	if ans := h.answer(t, atCall(root)); ans.Unfed != 1 || ans.UnfedDirs != 0 {
		t.Fatalf("Unfed = %d, UnfedDirs = %d, want 1 and 0", ans.Unfed, ans.UnfedDirs)
	}
	// Counted per query, not at the load: a file grown past the limit
	// after it (sparse, so cheap) counts on the next answer.
	big := filepath.Join(root, "big.go")
	write(t, big, "package a\n")
	if err := os.Truncate(big, workspace.MaxFile+1); err != nil {
		t.Fatal(err)
	}
	if ans := h.answer(t, atCall(root)); ans.Unfed != 2 {
		t.Fatalf("after big.go grew: Unfed = %d, want 2", ans.Unfed)
	}
}

// Queries, overlay changes and disk writes race (run with -race).
func TestConcurrentQueries(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	a := filepath.Join(root, "a.go")
	h := newHooked(t, fk.options())
	h.answer(t, atCall(root))
	ctx := context.Background()
	done := make(chan struct{})
	errs := make(chan error, 8)
	go func() { // disk writer and overlay changer
		defer close(done)
		for i := range 40 {
			write(t, filepath.Join(root, "b.go"), "package a\n"+strings.Repeat("\n", i))
			if err := h.Open(a, int64(i+1), srcA); err != nil {
				errs <- err
				return
			}
		}
	}()
	for range 4 {
		go func() {
			for {
				select {
				case <-done:
					errs <- nil
					return
				default:
				}
				if _, err := h.Definition(ctx, atCall(root), snapOf(t, a)); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	for range 4 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	<-done
}

// TestLockElsewhere (R49a): two fronts on one repo and LockDir; flock is
// per open file description, so they exclude each other in one process.
func TestLockElsewhere(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	o := fk.options()
	o.LockDir, o.Owner = realTemp(t), "127.0.0.1:4242"
	one, two := newHooked(t, o), newHooked(t, o)
	one.answer(t, atCall(root))
	locks, _ := filepath.Glob(filepath.Join(o.LockDir, "lookup-*.lock"))
	if len(locks) != 1 {
		t.Fatalf("lock files %v", locks)
	}
	if b, _ := os.ReadFile(locks[0]); string(b) != fmt.Sprintf("%d 127.0.0.1:4242\n", os.Getpid()) {
		t.Fatalf("lock holds %q", b)
	}
	if _, err := two.def(context.Background(), t, atCall(root)); !errors.Is(err, lookup.ErrElsewhere) {
		t.Fatalf("second front = %v, want ErrElsewhere", err)
	}
	if n := len(fk.methods("start")); n != 1 {
		t.Fatalf("%d gopls started, want 1", n)
	}
	if err := one.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	two.answer(t, atCall(root))
	if n := len(fk.methods("start")); n != 2 {
		t.Fatalf("%d gopls started, want 2 (the second front took over)", n)
	}
}

// TestLockReleasedOnIdle: an idle stop releases the lock for others.
func TestLockReleasedOnIdle(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	o := fk.options()
	o.LockDir = realTemp(t)
	o.Idle = 50 * time.Millisecond
	one := newHooked(t, o)
	o.Idle = 0
	two := newHooked(t, o)
	one.answer(t, atCall(root))
	wait(t, one.stop, "idle")
	two.answer(t, atCall(root))
}
