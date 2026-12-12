package mbuf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// SMALL (ui/mbuf/mbuf.go:238-248): File.Refresh calls f.Doc.DiskText() without
// checking Snapshot.BadBytes(). When a Fixed document starts with valid UTF-8
// (so Builder.read accepts it with f.Err == nil) and then reloads on disk to
// undecodable bytes (roFixed|roBytes via Document.TryReload -> ReloadReadOnly)
// before Refresh runs (e.g., during a stepped reviewcomp build at
// ui/reviewcomp/project.go:3520), Refresh leaves f.Err == nil and exposes the
// U+FFFD snapshot in f.Now/f.Disk as if its text were the file's bytes.
func TestZZDC2Rev3RefreshFixedReloadedBadBytes(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "a.go")
	if err := os.WriteFile(p, []byte("good\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := view.OpenDocument(context.Background(), &filestore.Local{Poll: time.Hour}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(doc.Close)
	doc.SetFixed("outside file")

	d := newDisk(map[string]string{"a.go": "good\n"})
	d.docs["a.go"] = doc

	b := NewBuilder[*Excerpt](d)
	t.Cleanup(b.Close)
	b.Begin(8)

	f := b.File("a.go")
	if f.Err != nil || f.Now == nil || f.Now.BadBytes() || f.Disk != "good\n" {
		t.Fatalf("premise: valid Fixed doc read = (err=%v, now=%v, disk=%q)", f.Err, f.Now, f.Disk)
	}

	if err := os.WriteFile(p, []byte("bad \xff\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doc.TryReload(); err != nil {
		t.Fatalf("TryReload: %v", err)
	}
	doc.WaitSave()
	if s := doc.Buf.Snapshot(); !s.Fixed() || !s.BadBytes() {
		t.Fatalf("premise: after TryReload(bad) fixed=%v badBytes=%v", s.Fixed(), s.BadBytes())
	}

	if !f.Refresh() {
		t.Fatalf("Refresh() = false after rev advanced, want true")
	}
	if f.Err == nil || !strings.Contains(f.Err.Error(), "not valid UTF-8") {
		t.Fatalf("Refresh() after Fixed doc reloaded bad bytes: Err=%v (Now=%v Disk=%q), want bad-bytes error", f.Err, f.Now, f.Disk)
	}
	if f.Now != nil {
		t.Fatalf("Refresh() exposed BadBytes snapshot in f.Now (text=%q)", f.Now.Text().String())
	}
}
