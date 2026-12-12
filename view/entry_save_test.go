package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The file a save writes is the document's directory entry, from when it
// was opened (or reloaded), carried by the save's record (ruling
// after TestZZNeon2R102IDLinkToReplacedDirRetargetWritesWrongFile).
// Here the folder link is retargeted to a file of identical content under
// an edited tab, and a look meanwhile finds it; the save still refuses to
// write it, plainly (R109's prompt), and the file is untouched. (A clean
// tab follows the path on a look instead: R109, review S1.)
// A reload then takes the file the name points to now, and saves there.
func TestSaveWritesOnlyTheDocumentsEntry(t *testing.T) {
	top := t.TempDir()
	const same = "same content\n"
	for _, d := range []string{"other", "third"} {
		if err := os.Mkdir(filepath.Join(top, d), 0o755); err != nil {
			t.Fatal(err)
		}
		writeAside(t, filepath.Join(top, d, "a.go"), same)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}
	d, err := OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, filepath.Join(top, "dir", "a.go"), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := os.Remove(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("third", filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	r39Type(t, d, "same", "edited ")
	d.CheckDisk() // the path leads to another folder's file: asked, never adopted
	if !d.Save(false) {
		t.Fatal("premise: no save")
	}
	d.WaitSave()
	if got := readFile(t, filepath.Join(top, "third", "a.go")); got != same {
		t.Fatalf("the save wrote third/a.go, which the name now points to: %q", got)
	}
	if got := readFile(t, filepath.Join(top, "other", "a.go")); got != same {
		t.Fatalf("other/a.go changed: %q", got)
	}
	st, why := d.Status()
	if st != SaveDiskChanged || !strings.Contains(why, "now leads to another file") {
		t.Fatalf("status %v %q: the refusal is not said plainly", st, why)
	}
	if !d.Modified() || d.SaveFailure() == "" {
		t.Fatal("the refused save's text is not unsaved, or its failure not owed")
	}
	// The person reloads: the document is the file the name points to now.
	if !d.Reload() {
		t.Fatal("premise: no reload")
	}
	d.WaitSave()
	r39Type(t, d, "same", "again ")
	if !d.Save(false) {
		t.Fatal("premise: no save after the reload")
	}
	d.WaitSave()
	if got := readFile(t, filepath.Join(top, "third", "a.go")); got != "again same content\n" {
		t.Fatalf("after a reload, the save did not write the file the name points to: %q", got)
	}
	if st, why := d.Status(); st != SaveSaved {
		t.Fatalf("after the reload's save: %v %q", st, why)
	}
}
