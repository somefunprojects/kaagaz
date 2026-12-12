package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// cmd-S in a file that cannot be edited is no failed save: the close says
// nothing of it and the file is not kept open for it.
func TestAReadOnlyFilesSaveIsNoFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	writeFile(t, path, "bad \xff byte\n", 0o600)
	x := openFile(t, filestore.Local{}, path)
	x.do("file.save")
	x.doc.WaitSave()
	if why := x.doc.SaveFailure(); why != "" || x.doc.SaveOwed() {
		t.Errorf("nothing to save is said as a failed save: %q", why)
	}
}

// A save that lands ends the failure.
func TestALandedSaveEndsTheFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write a read-only file")
	}
	path := filepath.Join(t.TempDir(), "f")
	writeFile(t, path, "old\n", 0o400)
	x := openFile(t, filestore.Local{}, path)
	x.typ("x")
	x.do("file.save")
	x.doc.WaitSave()
	if x.doc.SaveFailure() == "" {
		t.Fatal("the rig's save did not fail")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	x.do("file.save")
	x.doc.WaitSave()
	if why := x.doc.SaveFailure(); why != "" {
		t.Errorf("the save landed and the close still says %q", why)
	}
}
