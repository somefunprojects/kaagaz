package view

// Review 10 of the save, found by an independent reviewer,
// re-run and kept. Unchanged but for the names.

// R39 (5), promise (A): across a kill of the editor and a restart, the
// journal recovery of a killed save must not put its older text over text
// the person typed and saved after the restart. `recover` retries a
// leftover that was too young to judge at open (document.go: recoverAgain,
// five times). Its guard is `!d.Modified()`, but a successful save makes
// Modified false: the delayed retry then replaces the person's newer text.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Changed (R43): there is no recovery; the promise stands (nothing the
// killed save left comes over the person's saved text). The test no longer
// sets the retry interval or the leftover age, which are gone.
func TestZZRev10DSLateRecoveryDoesNotClobberTextSavedAfterRestart(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(p, []byte("file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The complete temporary file of a save the editor was killed in, just
	// before this restart: too young to judge for LeftoverAge, so recover
	// schedules another listing.
	l := filestore.Local{Poll: time.Hour}
	_, id, err := l.Read(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := id.Expect()
	if !ok {
		t.Fatal("no hash for the file")
	}
	oldText := "text of the killed save\n"
	nk, nh := sha256.Sum256([]byte("f.txt")), sha256.Sum256([]byte(oldText))
	tmp := fmt.Sprintf(".dtsave-%x-%x-%x-%08x-w", nk[:8], e.Hash[:16], nh[:16], 7)
	if err := os.WriteFile(filepath.Join(dir, tmp), []byte(oldText), 0o600); err != nil {
		t.Fatal(err)
	}

	d, err := OpenDocument(context.Background(), l, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// The person types and saves straight after the restart.
	r39Type(t, d, "file", "mine ")
	d.Save(false)
	d.WaitSave()
	want := "mine file\n"
	if got := r39Text(d); got != want {
		t.Fatalf("after the person's save the buffer is %q, want %q", got, want)
	}
	if got := readFile(t, p); got != want {
		t.Fatalf("after the person's save the file is %q, want %q", got, want)
	}

	// The retry of the recovery must leave the person's newer text alone.
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
		if got := r39Text(d); got != want {
			t.Fatalf("the delayed recovery of the older save replaced the person's text with %q (file still %q, note %q)",
				got, readFile(t, p), d.MergeNote())
		}
	}
}
