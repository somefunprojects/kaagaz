package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Neighbour: folder removed and recreated with a file (rule W's reopen),
// driven end-to-end by Local.Watch rather than a manual CheckDisk call.
func TestWatchNeighbourFolderRemovedRuleWReopen(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "one\ntwo\n")

	d, err := OpenDocument(context.Background(), filestore.Local{Poll: 10 * time.Millisecond}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	r39Type(t, d, "one", "MINE ")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	r39Until(t, d, "watch notices removed folder", func() bool { return zzAsking(d) })

	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "one\nTWO\n")
	r39Until(t, d, "watch triggers rule W reopen and clean merge", func() bool {
		return r39Text(d) == "MINE one\nTWO\n" && !d.Busy()
	})
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "MINE one\nTWO\n" {
		st, why := d.Status()
		t.Fatalf("save after watch-driven reopen: file %q, status %d %q", got, st, why)
	}
}
