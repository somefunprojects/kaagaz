package goplsclient

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// BIG 1: an unopened file edited on disk after gopls loaded it. gopls never hears of the
// edit (no didChangeWatchedFiles, no API to send it), answers in its old UTF-16 coordinates,
// and the client converts those against the NEW disk text: the range is neither the old nor
// the new location of Greet.
func TestZZRevDiskEditColumnsGarbage(t *testing.T) {
	root := evalTempDir(t)
	os.MkdirAll(filepath.Join(root, "pkga"), 0o755)
	os.MkdirAll(filepath.Join(root, "pkgb"), 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module ex.com/m\n\ngo 1.21\n"), 0o644)
	a := filepath.Join(root, "pkga", "a.go")
	b := filepath.Join(root, "pkgb", "b.go")
	os.WriteFile(a, []byte("package pkga\n\nfunc Greet() string { return \"\" }\n"), 0o644)
	os.WriteFile(b, []byte("package pkgb\n\nimport \"ex.com/m/pkga\"\n\nvar X = pkga.Greet()\n"), 0o644)
	c, _ := startRealGopls(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.Definition(ctx, Position{Path: b, Line: 4, Col: 13}); err != nil {
		t.Fatal(err)
	}
	newA := "package pkga\n\n/*😀😀*/ func Greet() string { return \"\" }\n"
	os.WriteFile(a, []byte(newA), 0o644)
	time.Sleep(1 * time.Second)
	locs, err := c.Definition(ctx, Position{Path: b, Line: 4, Col: 13})
	if err != nil || len(locs) != 1 {
		t.Fatalf("Definition: %v %v", locs, err)
	}
	l := locs[0]
	line, _ := lineAt(newA, l.Line)
	staleButConsistent := l.Col == 5 && l.EndCol == 10
	fresh := l.EndCol <= len(line) && l.Col <= l.EndCol && line[l.Col:l.EndCol] == "Greet"
	if !staleButConsistent && !fresh {
		t.Fatalf("Definition range %d..%d on %q is neither gopls's old range (5..10) nor Greet in the new text", l.Col, l.EndCol, line)
	}
}

// BIG 2: a result in a DIFFERENT open file is converted against that file's buffer at
// RESPONSE time, not at request time. Definition is sent, the editor sends DidChange for
// the target file, gopls answers in the old coordinates (it received definition first),
// and the client mangles the columns. (Same file works: it is cached at request time.)
func TestZZRevInFlightDidChangeOtherFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "b.go")
	dst := filepath.Join(dir, "a.go")
	os.WriteFile(src, []byte("package a\nvar X = Greet()\n"), 0o644)
	oldA := "package a\nfunc Greet() {}\n"
	newA := "package a\nfunc /*😀😀*/ Greet() {}\n"
	gotDef := make(chan struct{})
	release := make(chan struct{})
	dstURI, _ := PathToURI(dst)
	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		for {
			m, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			switch m.Method {
			case "initialize", "shutdown":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
			case "textDocument/definition":
				close(gotDef)
				id := m.ID
				go func() {
					<-release
					// gopls saw oldA when it received this request: Greet at UTF-16 5..10.
					_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": id, "result": []any{map[string]any{
						"uri": dstURI, "range": map[string]any{"start": map[string]any{"line": 1, "character": 5}, "end": map[string]any{"line": 1, "character": 10}}}}})
				}()
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.DidOpen(ctx, dst, 1, oldA); err != nil {
		t.Fatal(err)
	}
	type res struct {
		l   []Location
		err error
	}
	done := make(chan res, 1)
	go func() {
		l, err := c.Definition(ctx, Position{Path: src, Line: 1, Col: 8})
		done <- res{l, err}
	}()
	<-gotDef
	err := c.DidChange(ctx, dst, 2, newA)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil || len(r.l) != 1 {
		t.Fatalf("Definition: %+v %v", r.l, r.err)
	}
	if r.l[0].Col != 5 || r.l[0].EndCol != 10 {
		t.Fatalf("result in gopls's old coordinates (UTF-16 5..10 on %q) came back as bytes %d..%d, converted against the newer buffer", oldA, r.l[0].Col, r.l[0].EndCol)
	}
}

// SMALL: one location in a file the client cannot read (deleted on disk, gopls stale)
// fails the whole References/Symbols call instead of dropping or degrading that entry.
func TestZZRevOneUnreadableFileFailsWholeCall(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "b.go")
	os.WriteFile(src, []byte("package a\nvar X = Greet()\n"), 0o644)
	srcURI, _ := PathToURI(src)
	goneURI, _ := PathToURI(filepath.Join(dir, "gone.go"))
	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		for {
			m, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			switch m.Method {
			case "initialize", "shutdown":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
			case "textDocument/references":
				rng := map[string]any{"start": map[string]any{"line": 1, "character": 8}, "end": map[string]any{"line": 1, "character": 13}}
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": []any{
					map[string]any{"uri": srcURI, "range": rng}, map[string]any{"uri": goneURI, "range": rng}}})
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	locs, err := c.References(ctx, Position{Path: src, Line: 1, Col: 8}, true)
	if err != nil {
		t.Fatalf("References failed entirely because one file is unreadable: %v (want at least the readable location)", err)
	}
	_ = locs
}

// Test gap: removing the kill in waitProcOrKill is not caught by the package's tests (they
// only get 30s slower). This passes today and fails under that mutation.
func TestZZRevShutdownTimeoutKillsPromptly(t *testing.T) {
	loadbudget.Watch(t)
	c := startHelperClient(t, "hang_shutdown", 300*time.Millisecond)
	start := time.Now()
	_ = c.Close()
	if d := time.Since(start); d > loadbudget.Budget(3*time.Second) {
		t.Fatalf("Close with 300ms ShutdownTimeout took %v", d)
	}
}
