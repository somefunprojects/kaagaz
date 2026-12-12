package view

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Last review of rule W. By the rule's words ("base is where the
// buffer's text was last read from or written to"; "with no base, the save
// writes only by an exclusive create; anything at the path asks") a tab
// opened on a name that holds no file has read nothing. As built, baseOf
// gives it a base whenever the folder exists (the entry is the folder's
// and the name), so the ordinary new-file tab is not under the no-base
// clause: its first save is a plain create, and a file that appears at
// the name in the meantime is overwritten by R39's retry, unasked. Only a
// tab whose folder was also missing at open is asked.
//
// The same on editor (R39 lets the person's text win over a file they had
// open); here the tab never read the file it writes over.
func TestZZRWFNewFileTabWritesOverAFileItNeverRead(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "a.go") // the folder exists, the file does not
	st := &nbStore{Local: filestore.Local{Poll: time.Hour}, held: make(chan struct{}), release: make(chan struct{})}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "", "mine\n")

	// The first cmd-S is held at the store; another program makes the file.
	st.mu.Lock()
	st.at = func() { writeAside(t, p, "THEIRS, never read by this tab\n") }
	st.mu.Unlock()
	d.Save(false)
	s3fWait(t, st.held, "the save's store call")
	close(st.release)
	d.WaitSave()

	if got := readFile(t, p); got != "THEIRS, never read by this tab\n" {
		sv, why := d.Status()
		t.Fatalf("a tab that read no file wrote over one that appeared at its name: %q (base.ok=%v; %v %q; note %q)", got, nbBase(d).ok, sv, why, d.SavedNote())
	}
	if !zzAsking(d) {
		sv, why := d.Status()
		t.Fatalf("not asked: %v %q", sv, why)
	}
}
