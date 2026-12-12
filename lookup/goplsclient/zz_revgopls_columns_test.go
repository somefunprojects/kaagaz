package goplsclient

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Reviewer rev-gopls (fix round dee1fcb..d416e5b). The client trusts a disk file's text for
// UTF-16 -> byte conversion when the file's mtime is not after the "sync time" (Start, the
// last didChangeWatchedFiles for it, or the last folder add above it). These tests use a fake
// gopls that answers in the coordinates of the text it actually holds ("old"), and show the
// client converting those against different text without setting ColumnsUnconverted.
//
// The rule every test checks: a Location either has ColumnsUnconverted, or its byte columns
// are the columns of the answer in the text gopls answered against.

const (
	rgOldA = "package a\nfunc Greet() {}\n" // Greet at UTF-16 5..10 == bytes 5..10
	rgNewA = "package a\n😀 Greet() {}\n"    // same byte size as rgOldA; Greet at UTF-16 3..8, bytes 5..10
	rgB    = "package a\nvar X = Greet()\n"
)

func init() {
	if len(rgOldA) != len(rgNewA) {
		panic("rev-gopls fixture: old and new text must have the same size")
	}
}

// rgFakeGopls answers initialize/shutdown, runs hook when a definition request arrives (to
// model a disk change between request and response), then answers with Greet in a.go at
// the given UTF-16 columns.
func rgFakeGopls(t *testing.T, folders []string, aPath string, startU16, endU16 int, hook func()) *Client {
	t.Helper()
	aURI, err := PathToURI(aPath)
	if err != nil {
		t.Fatal(err)
	}
	return startMockPipeClient(t, folders, func(r *bufio.Reader, w io.Writer) {
		for {
			m, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			switch m.Method {
			case "initialize", "shutdown":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
			case "textDocument/definition":
				if hook != nil {
					hook()
				}
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": []any{
					map[string]any{"uri": aURI, "range": map[string]any{
						"start": map[string]any{"line": 1, "character": startU16},
						"end":   map[string]any{"line": 1, "character": endU16},
					}},
				}})
			case "exit":
				return
			}
		}
	})
}

func rgWrite(t *testing.T, path, text string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mtime.IsZero() {
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
}

func rgDefinition(t *testing.T, c *Client, b string) Location {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	locs, err := c.Definition(ctx, Position{Path: b, Line: 1, Col: 8})
	if err != nil || len(locs) != 1 {
		t.Fatalf("Definition: %+v %v", locs, err)
	}
	return locs[0]
}

// rgRequireOldOrFlagged: gopls answered against rgOldA, where Greet is bytes 5..10.
func rgRequireOldOrFlagged(t *testing.T, l Location) {
	t.Helper()
	if l.ColumnsUnconverted {
		return
	}
	if l.Col != 5 || l.EndCol != 10 {
		t.Fatalf("columns reported as converted but wrong: got %d..%d, gopls's answer is Greet at bytes 5..10 of the text it held; "+
			"the client converted against other text (%q) and did not set ColumnsUnconverted", l.Col, l.EndCol, "😀 Greet() {}")
	}
}

// BIG (class: identity is not part of the trust check). Atomic save: a file prepared earlier
// (backup restore, `mv`, `cp -p`, an editor's temp file written before the session) is
// renamed over a.go while the request is in flight. rename(2) keeps the source's old mtime,
// so a.go's mtime is before Start and the client trusts text gopls never read.
func TestZZRevGoplsRenameOverKeepsOldMtime(t *testing.T) {
	dir := t.TempDir()
	a, b, tmp := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go"), filepath.Join(dir, "a.go.tmp")
	rgWrite(t, a, rgOldA, time.Time{})
	rgWrite(t, b, rgB, time.Time{})
	rgWrite(t, tmp, rgNewA, time.Now().Add(-time.Hour))
	c := rgFakeGopls(t, []string{dir}, a, 5, 10, func() {
		if err := os.Rename(tmp, a); err != nil {
			t.Error(err)
		}
	})
	rgRequireOldOrFlagged(t, rgDefinition(t, c, b))
}

// BIG (same class). a.go is a symlink; it is re-pointed at an older file during the request.
// os.Stat follows the link, sees the target's old mtime, and the client trusts it.
func TestZZRevGoplsSymlinkRetarget(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	v1, v2 := filepath.Join(dir, "v1.txt"), filepath.Join(dir, "v2.txt")
	rgWrite(t, v1, rgOldA, time.Time{})
	rgWrite(t, v2, rgNewA, time.Now().Add(-time.Hour))
	rgWrite(t, b, rgB, time.Time{})
	if err := os.Symlink(v1, a); err != nil {
		t.Fatal(err)
	}
	c := rgFakeGopls(t, []string{dir}, a, 5, 10, func() {
		if err := os.Remove(a); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(v2, a); err != nil {
			t.Error(err)
		}
	})
	rgRequireOldOrFlagged(t, rgDefinition(t, c, b))
}

// BIG (class: mtime is not a content version). An in-place edit that keeps size and mtime
// (rsync -t, tar -x, `touch -r`, cp -p onto the file) between request and response.
func TestZZRevGoplsSameSizeSameMtimeEdit(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	rgWrite(t, a, rgOldA, old)
	rgWrite(t, b, rgB, time.Time{})
	c := rgFakeGopls(t, []string{dir}, a, 5, 10, func() { rgWrite(t, a, rgNewA, old) })
	rgRequireOldOrFlagged(t, rgDefinition(t, c, b))
}

// BIG (class: time windows; two edits within mtime granularity). The editor saves a.go and
// sends didChangeWatchedFiles (fileSync = s1); gopls reads that text. A second save lands in
// the same mtime tick (1 s on HFS+/FAT/many network mounts; Linux stamps files from a coarse
// clock that lags time.Now by up to a jiffy), so its mtime is <= s1, and the watcher has not
// reported it yet. The client trusts the second text.
func TestZZRevGoplsSecondSaveWithinMtimeTick(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	rgWrite(t, a, "package a\n", time.Now().Add(-time.Hour))
	rgWrite(t, b, rgB, time.Time{})
	c := rgFakeGopls(t, []string{dir}, a, 5, 10, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rgWrite(t, a, rgOldA, time.Time{}) // save 1; gopls will read this
	if err := c.DidChangeWatchedFiles(ctx, FileEvent{Path: a, Type: FileChanged}); err != nil {
		t.Fatal(err)
	}
	s1 := time.Now()                                // b-cut (R49b): fileSync is gone; the time the event was sent
	rgWrite(t, a, rgNewA, s1.Truncate(time.Second)) // save 2, stamped in the same 1 s tick
	rgRequireOldOrFlagged(t, rgDefinition(t, c, b))
}

// SMALL (class: a folder add is not a promise about any file's text). sub/ is already inside
// the workspace folder dir; sub/a.go is edited on disk without a watched-files event (gopls's
// snapshot still holds the old text). AddFolders(sub) then sets folderSync[sub] = now, which
// launders the unreported edit: the client trusts sub/a.go although nothing told gopls to
// re-read it. (Fake server: models gopls answering from the existing view of dir.)
func TestZZRevGoplsNestedFolderAddLaundersEdit(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(sub, "a.go"), filepath.Join(sub, "b.go")
	rgWrite(t, a, rgOldA, time.Now().Add(-time.Hour))
	rgWrite(t, b, rgB, time.Time{})
	c := rgFakeGopls(t, []string{dir}, a, 5, 10, nil)
	rgWrite(t, a, rgNewA, time.Now()) // unreported edit; correctly untrusted on its own
	if l := rgDefinition(t, c, b); !l.ColumnsUnconverted && (l.Col != 5 || l.EndCol != 10) {
		t.Fatalf("fixture: unreported edit alone should not be trusted: %+v", l)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.AddFolders(ctx, sub); err != nil {
		t.Fatal(err)
	}
	rgRequireOldOrFlagged(t, rgDefinition(t, c, b))
}

// SMALL (needlessly unconverted). a.go has an mtime in the future (clock skew on a network
// mount, a tarball from a machine ahead of ours). The editor reports it with
// didChangeWatchedFiles and gopls answers against exactly the bytes on disk, yet the client
// marks the columns unconverted, and will keep doing so until the wall clock passes the mtime.
func TestZZRevGoplsFutureMtimeNeverConverts(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	rgWrite(t, a, rgNewA, time.Now().Add(time.Hour))
	rgWrite(t, b, rgB, time.Time{})
	c := rgFakeGopls(t, []string{dir}, a, 3, 8, nil) // Greet in rgNewA: UTF-16 3..8
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.DidChangeWatchedFiles(ctx, FileEvent{Path: a, Type: FileChanged}); err != nil {
		t.Fatal(err)
	}
	l := rgDefinition(t, c, b)
	if l.ColumnsUnconverted || l.Col != 5 || l.EndCol != 10 {
		t.Fatalf("file unchanged since it was reported to gopls, want converted bytes 5..10, got %+v", l)
	}
}
