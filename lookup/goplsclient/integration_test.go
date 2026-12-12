package goplsclient

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func findGopls(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("gopls"); err == nil {
		return p
	}
	home := os.Getenv("HOME")
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	if home != "" {
		candidate := filepath.Join(home, "go", "bin", "gopls")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	t.Skip("gopls not installed")
	return ""
}

func evalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("EvalSymlinks(%q): %v", dir, err)
	}
	return resolved
}

type fixtureMod struct {
	root  string
	fileA string
	srcA  string
	fileB string
	srcB  string
}

func createFixtureModule(t *testing.T) fixtureMod {
	t.Helper()
	root := evalTempDir(t)
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/fixture\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "pkga"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "pkgb"), 0o755); err != nil {
		t.Fatal(err)
	}

	srcA := "package pkga\n\n/* café 日本語 😀 */ func Greet() string { return \"hi\" }\n\nfunc Farewell() string { return \"bye\" }\n"
	srcB := "package pkgb\n\nimport \"example.com/fixture/pkga\"\n\nfunc Run() string {\n\t/* café 日本語 😀 */ return pkga.Greet()\n}\n"

	fileA := filepath.Join(root, "pkga", "a.go")
	fileB := filepath.Join(root, "pkgb", "b.go")
	if err := os.WriteFile(fileA, []byte(srcA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte(srcB), 0o644); err != nil {
		t.Fatal(err)
	}

	return fixtureMod{
		root:  root,
		fileA: fileA,
		srcA:  srcA,
		fileB: fileB,
		srcB:  srcB,
	}
}

func startRealGopls(t *testing.T, folders ...string) (*Client, int) {
	t.Helper()
	bin := findGopls(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	c, err := Start(ctx, Options{
		Binary:          bin,
		Folders:         folders,
		ShutdownTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start gopls: %v", err)
	}
	pid := c.PID()
	if pid <= 0 {
		t.Fatalf("expected positive gopls PID, got %d", pid)
	}
	t.Cleanup(func() {
		_ = c.Close()
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Errorf("gopls pid %d still alive during cleanup (Kill(0)=%v)", pid, err)
		}
		assertNoGoroutineLeaks(t)
	})
	return c, pid
}

func mustLineCol(t *testing.T, src string, line int, needle string) int {
	t.Helper()
	l, ok := lineAt(src, line)
	if !ok {
		t.Fatalf("line %d missing", line)
	}
	col := strings.Index(l, needle)
	if col < 0 {
		t.Fatalf("needle %q missing on line %d (%q)", needle, line, l)
	}
	return col
}

func TestIntegrationDefinitionReferences(t *testing.T) {
	fx := createFixtureModule(t)
	c, _ := startRealGopls(t, fx.root)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	callLine, _ := lineAt(fx.srcB, 5)
	callCol := mustLineCol(t, fx.srcB, 5, "Greet")
	defLine, _ := lineAt(fx.srcA, 2)
	defCol := mustLineCol(t, fx.srcA, 2, "Greet")

	// Definition across packages on lines with non-ASCII before the symbol.
	defs, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: callCol})
	if err != nil {
		t.Fatalf("Definition: %v", err)
	}
	if len(defs) != 1 {
		t.Fatalf("expected 1 definition location, got %+v", defs)
	}
	gotDef := defs[0]
	if gotDef.Path != fx.fileA || gotDef.Line != 2 {
		t.Fatalf("Definition target mismatch: got %+v, want %s:2", gotDef, fx.fileA)
	}
	if gotDef.Col != defCol || gotDef.EndCol != defCol+len("Greet") {
		t.Fatalf("Definition byte columns mismatch: got [%d:%d], want [%d:%d]", gotDef.Col, gotDef.EndCol, defCol, defCol+len("Greet"))
	}
	if defLine[gotDef.Col:gotDef.EndCol] != "Greet" {
		t.Fatalf("slice at Definition cols is %q, want Greet", defLine[gotDef.Col:gotDef.EndCol])
	}
	if gotDef.Col == byteOffsetToUTF16(defLine, gotDef.Col) {
		t.Fatal("expected byte col to differ from UTF-16 offset on non-ASCII line")
	}

	// References with declaration included.
	refsAll, err := c.References(ctx, Position{Path: fx.fileA, Line: 2, Col: defCol}, true)
	if err != nil {
		t.Fatalf("References(includeDeclaration=true): %v", err)
	}
	var sawDecl, sawCall bool
	for _, r := range refsAll {
		if r.Path == fx.fileA && r.Line == 2 && defLine[r.Col:r.EndCol] == "Greet" {
			sawDecl = true
		}
		if r.Path == fx.fileB && r.Line == 5 && callLine[r.Col:r.EndCol] == "Greet" {
			sawCall = true
		}
	}
	if !sawDecl || !sawCall {
		t.Fatalf("References(includeDeclaration=true) missing decl(%v) or call(%v): %+v", sawDecl, sawCall, refsAll)
	}

	// References excluding declaration.
	refsNoDecl, err := c.References(ctx, Position{Path: fx.fileA, Line: 2, Col: defCol}, false)
	if err != nil {
		t.Fatalf("References(includeDeclaration=false): %v", err)
	}
	sawDecl = false
	sawCall = false
	for _, r := range refsNoDecl {
		if r.Path == fx.fileA && r.Line == 2 {
			sawDecl = true
		}
		if r.Path == fx.fileB && r.Line == 5 && callLine[r.Col:r.EndCol] == "Greet" {
			sawCall = true
		}
	}
	if sawDecl || !sawCall {
		t.Fatalf("References(includeDeclaration=false) unexpected decl=%v call=%v: %+v", sawDecl, sawCall, refsNoDecl)
	}

}

func TestIntegrationUnsavedBuffers(t *testing.T) {
	fx := createFixtureModule(t)
	c, _ := startRealGopls(t, fx.root)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Unsaved edit v1: point call to pkga.Farewell instead of pkga.Greet without touching disk.
	unsavedV1 := "package pkgb\n\nimport \"example.com/fixture/pkga\"\n\nfunc Run() string {\n\t/* café 日本語 😀 */ return pkga.Farewell()\n}\n"
	if err := c.DidOpen(ctx, fx.fileB, 1, unsavedV1); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}

	colFarewell := mustLineCol(t, unsavedV1, 5, "Farewell")
	defs, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: colFarewell})
	if err != nil {
		t.Fatalf("Definition on DidOpen v1: %v", err)
	}
	if len(defs) != 1 || defs[0].Path != fx.fileA || defs[0].Line != 4 {
		t.Fatalf("DidOpen v1 Definition mismatch: got %+v, want %s:4", defs, fx.fileA)
	}

	// Unsaved edit v2: call a newly added local function not present on disk.
	unsavedV2 := "package pkgb\n\nimport \"example.com/fixture/pkga\"\n\nfunc Run() string {\n\t_ = pkga.Greet()\n\t/* café 😀 */ return helperLocal()\n}\n\nfunc helperLocal() string { return \"local\" }\n"
	if err := c.DidChange(ctx, fx.fileB, 2, unsavedV2); err != nil {
		t.Fatalf("DidChange: %v", err)
	}

	colLocalCall := mustLineCol(t, unsavedV2, 6, "helperLocal")
	defs, err = c.Definition(ctx, Position{Path: fx.fileB, Line: 6, Col: colLocalCall})
	if err != nil {
		t.Fatalf("Definition on DidChange v2: %v", err)
	}
	wantLocalCol := mustLineCol(t, unsavedV2, 9, "helperLocal")
	if len(defs) != 1 || defs[0].Path != fx.fileB || defs[0].Line != 9 || defs[0].Col != wantLocalCol {
		t.Fatalf("DidChange v2 Definition mismatch: got %+v, want %s:9:%d", defs, fx.fileB, wantLocalCol)
	}

	// Close unsaved buffer and confirm queries revert to disk state.
	if err := c.DidClose(ctx, fx.fileB); err != nil {
		t.Fatalf("DidClose: %v", err)
	}
	diskBytes, err := os.ReadFile(fx.fileB)
	if err != nil {
		t.Fatal(err)
	}
	if string(diskBytes) != fx.srcB {
		t.Fatal("disk file changed unexpectedly")
	}

	colGreet := mustLineCol(t, fx.srcB, 5, "Greet")
	defs, err = c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: colGreet})
	if err != nil {
		t.Fatalf("Definition after DidClose: %v", err)
	}
	if len(defs) != 1 || defs[0].Path != fx.fileA || defs[0].Line != 2 {
		t.Fatalf("Definition after DidClose mismatch: got %+v, want %s:2", defs, fx.fileA)
	}
}

func TestIntegrationWorkspaceFolders(t *testing.T) {
	fx := createFixtureModule(t)

	modB := evalTempDir(t)
	if err := os.WriteFile(filepath.Join(modB, "go.mod"), []byte("module example.com/modb\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileModB := filepath.Join(modB, "b.go")
	srcModB := "package modb\n\nfunc OnlyInFolderB() int { return 42 }\n\nfunc UseB() int { return OnlyInFolderB() }\n"
	if err := os.WriteFile(fileModB, []byte(srcModB), 0o644); err != nil {
		t.Fatal(err)
	}

	c, _ := startRealGopls(t, fx.root)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Folder B is added and gopls answers in it (waiting for its load).
	// Symbols, which showed B's symbols appear and go, was deleted with the
	// front's warm-up (R49b); a definition is no probe for "not a folder"
	// (gopls answers a lone file from an ad-hoc view), so only the add and
	// the remove are checked to be accepted.
	if err := c.AddFolders(ctx, modB); err != nil {
		t.Fatalf("AddFolders: %v", err)
	}
	colUse := mustLineCol(t, srcModB, 4, "OnlyInFolderB")
	defs, err := c.Definition(ctx, Position{Path: fileModB, Line: 4, Col: colUse})
	if err != nil {
		t.Fatalf("Definition in added folder: %v", err)
	}
	if len(defs) != 1 || defs[0].Path != fileModB || defs[0].Line != 2 {
		t.Fatalf("Definition in added folder mismatch: %+v", defs)
	}
	if err := c.RemoveFolders(ctx, modB); err != nil {
		t.Fatalf("RemoveFolders: %v", err)
	}
}

func TestIntegrationDidChangeWatchedFiles(t *testing.T) {
	fx := createFixtureModule(t)
	c, _ := startRealGopls(t, fx.root)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	callCol := mustLineCol(t, fx.srcB, 5, "Greet")
	if _, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: callCol}); err != nil {
		t.Fatalf("warmup Definition: %v", err)
	}

	// Edit a.go on disk without notifying gopls first; Definition must report ColumnsUnconverted.
	newA := "package pkga\n\n/*😀😀*/ func Greet() string { return \"hi\" }\n\nfunc Farewell() string { return \"bye\" }\n"
	if err := os.WriteFile(fx.fileA, []byte(newA), 0o644); err != nil {
		t.Fatal(err)
	}
	// Ensure mtime differs from baseSync if filesystem timestamp granularity is coarse.
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(fx.fileA, future, future)

	staleLocs, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: callCol})
	if err != nil || len(staleLocs) != 1 {
		t.Fatalf("stale Definition: %+v %v", staleLocs, err)
	}
	if !staleLocs[0].ColumnsUnconverted {
		t.Fatalf("expected ColumnsUnconverted=true after unnotified disk edit, got %+v", staleLocs[0])
	}

	// Reset mtime to now before notifying gopls via DidChangeWatchedFiles.
	now := time.Now()
	_ = os.Chtimes(fx.fileA, now, now)
	if err := c.DidChangeWatchedFiles(ctx, FileEvent{Path: fx.fileA, Type: FileChanged}); err != nil {
		t.Fatalf("DidChangeWatchedFiles: %v", err)
	}

	// gopls processes watched-file notifications asynchronously; wait briefly for its updated snapshot.
	var freshLocs []Location
	deadline := time.Now().Add(5 * time.Second)
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		freshLocs, err = c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: callCol})
		if err == nil && len(freshLocs) == 1 {
			got := freshLocs[0]
			line, _ := lineAt(newA, got.Line)
			if !got.ColumnsUnconverted && got.EndCol <= len(line) && got.Col <= got.EndCol && line[got.Col:got.EndCol] == "Greet" {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("DidChangeWatchedFiles did not refresh Definition to new Greet location; last=%+v err=%v", freshLocs, err)
		}
		<-ticker.C
	}
}

func TestIntegrationCancelMidRequest(t *testing.T) {
	fx := createFixtureModule(t)
	c, pid := startRealGopls(t, fx.root)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Warm gopls so initial package loading is complete.
	callCol := mustLineCol(t, fx.srcB, 5, "Greet")
	if _, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: callCol}); err != nil {
		t.Fatalf("warmup Definition: %v", err)
	}

	// Pause gopls so the request stays deterministically in-flight until cancelled.
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatalf("SIGSTOP gopls: %v", err)
	}
	resumed := false
	defer func() {
		if !resumed {
			_ = syscall.Kill(pid, syscall.SIGCONT)
		}
	}()

	reqCtx, reqCancel := context.WithCancel(ctx)
	errCh := make(chan error, 1)
	defCol := mustLineCol(t, fx.srcA, 2, "Greet")
	go func() {
		_, err := c.References(reqCtx, Position{Path: fx.fileA, Line: 2, Col: defCol}, true)
		errCh <- err
	}()

	waitPending(t, c)
	reqCancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled References: got %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled References did not return promptly")
	}

	if err := syscall.Kill(pid, syscall.SIGCONT); err != nil {
		t.Fatalf("SIGCONT gopls: %v", err)
	}
	resumed = true

	// Session must remain healthy after cancellation.
	defs, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: callCol})
	if err != nil {
		t.Fatalf("post-cancel Definition: %v", err)
	}
	if len(defs) != 1 || defs[0].Path != fx.fileA {
		t.Fatalf("post-cancel Definition mismatch: %+v", defs)
	}
}

func TestIntegrationKillMidRequest(t *testing.T) {
	fx := createFixtureModule(t)
	c, pid := startRealGopls(t, fx.root)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	callCol := mustLineCol(t, fx.srcB, 5, "Greet")
	if _, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: callCol}); err != nil {
		t.Fatalf("warmup Definition: %v", err)
	}

	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatalf("SIGSTOP gopls: %v", err)
	}

	errCh := make(chan error, 1)
	defCol := mustLineCol(t, fx.srcA, 2, "Greet")
	go func() {
		_, err := c.References(ctx, Position{Path: fx.fileA, Line: 2, Col: defCol}, true)
		errCh <- err
	}()

	waitPending(t, c)

	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatalf("SIGKILL gopls: %v", err)
	}

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrExited) {
			t.Fatalf("in-flight References after kill: got %v, want ErrExited", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight References hung after gopls kill")
	}

	if _, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: callCol}); !errors.Is(err, ErrExited) {
		t.Fatalf("subsequent call after kill: got %v, want ErrExited", err)
	}

	if err := c.Close(); err != nil {
		t.Fatalf("Close after kill: %v", err)
	}
	assertNoGoroutineLeaks(t)
}
