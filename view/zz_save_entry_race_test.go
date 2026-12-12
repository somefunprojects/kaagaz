package view

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Probes for the failure TestSaveWritesOnlyTheDocumentsEntry showed once in
// check fast (editor de896e76f): "the save wrote third/a.go, which the
// name now points to". Every order here is forced (no poll, seams, a read
// held open), so each runs the same way every time.

// seStore is the local disk with no watch (nothing polls: every look is
// the test's) and a hook run once, after the next read.
type seStore struct {
	filestore.Local
	mu     sync.Mutex
	onRead func()
}

func (s *seStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return func() {}, nil
}

func (s *seStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	data, id, err := s.Local.Read(ctx, name)
	s.mu.Lock()
	f := s.onRead
	s.onRead = nil
	s.mu.Unlock()
	if f != nil {
		f()
	}
	return data, id, err
}

func (s *seStore) hook(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onRead = f
}

const seSame = "same content\n"

// seSetup: top/other/a.go and top/third/a.go (holding third), top/dir a
// link to other, and the document opened at top/dir/a.go.
func seSetup(t *testing.T, third string) (string, *Document, *seStore) {
	t.Helper()
	return seSetupWith(t, seSame, third)
}

func seSetupWith(t *testing.T, other, third string) (string, *Document, *seStore) {
	t.Helper()
	top := t.TempDir()
	for d, text := range map[string]string{"other": other, "third": third} {
		if err := os.Mkdir(filepath.Join(top, d), 0o755); err != nil {
			t.Fatal(err)
		}
		writeAside(t, filepath.Join(top, d, "a.go"), text)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}
	s := &seStore{}
	d, err := OpenDocument(context.Background(), s, filepath.Join(top, "dir", "a.go"), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return top, d, s
}

func seSwap(t *testing.T, top string) {
	t.Helper()
	if err := os.Remove(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("third", filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
}

func seBase(d *Document) string {
	var p string
	d.locked(func() { p = d.base.entry.Path })
	return p
}

// seUntouched: neither file was written.
func seUntouched(t *testing.T, top, third string) {
	t.Helper()
	if got := readFile(t, filepath.Join(top, "third", "a.go")); got != third {
		t.Fatalf("the save wrote third/a.go, which the name now points to: %q", got)
	}
	if got := readFile(t, filepath.Join(top, "other", "a.go")); got != seSame {
		t.Fatalf("other/a.go changed: %q", got)
	}
}

// The manager's deterministic check: TestSaveWritesOnlyTheDocumentsEntry
// with a look right after the swap, while the tab is clean. The tab follows
// the path (R109: nothing unsaved), and that read becomes the base (rule
// W), so the save writes third/a.go every run. It asserts the old test's
// premise, which is false here: run with KAAGAZ_PROBE=1 to watch it fail.
func TestZZSaveEntryProbeOriginalOrderWithLook(t *testing.T) {
	if os.Getenv("KAAGAZ_PROBE") == "" {
		t.Skip("a probe that fails by design: KAAGAZ_PROBE=1")
	}
	top := t.TempDir()
	for _, d := range []string{"other", "third"} {
		if err := os.Mkdir(filepath.Join(top, d), 0o755); err != nil {
			t.Fatal(err)
		}
		writeAside(t, filepath.Join(top, d, "a.go"), seSame)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}
	d := r39Open(t, filepath.Join(top, "dir", "a.go"))
	seSwap(t, top)
	d.CheckDisk() // the poll's look, forced: the tab is clean
	r39Type(t, d, "same", "edited ")
	d.CheckDisk()
	if !d.Save(false) {
		t.Fatal("premise: no save")
	}
	d.WaitSave()
	seUntouched(t, top, seSame)
}

// The same order, asserting what R109 and rule W rule: the clean tab
// followed, its base is third/a.go, and the save writes it.
func TestZZSaveEntryCleanTabFollowsThenWrites(t *testing.T) {
	top, d, _ := seSetup(t, seSame)
	seSwap(t, top)
	d.CheckDisk()
	if b := seBase(d); b == "" || filepath.Base(filepath.Dir(b)) != "third" {
		t.Fatalf("base %q: the clean tab did not follow the path", b)
	}
	r39Type(t, d, "same", "edited ")
	if !d.Save(false) {
		t.Fatal("premise: no save")
	}
	d.WaitSave()
	if got := readFile(t, filepath.Join(top, "third", "a.go")); got != "edited same content\n" {
		t.Fatalf("third/a.go %q", got)
	}
}

// An edited tab (typed before the swap), a look before the save and the
// person's answer after: nothing written, identical or differing bytes.
func TestZZSaveEntryEditedTabLookBeforeSave(t *testing.T) {
	for _, third := range []string{seSame, "third's own\n"} {
		t.Run(third, func(t *testing.T) {
			top, d, _ := seSetup(t, third)
			r39Type(t, d, "same", "edited ")
			seSwap(t, top)
			d.CheckDisk()
			for range 2 { // the save, then cmd-S again: the answer
				d.Save(false)
				d.WaitSave()
				d.CheckDisk()
				seUntouched(t, top, third)
			}
			if st, _ := d.Status(); st != SaveDiskChanged || !d.Modified() {
				t.Fatalf("status %v, modified %v", st, d.Modified())
			}
		})
	}
}

// An edited tab, a look whose read through the folder held is still open
// across the swap and the save (let go before the save, or after it ends).
func TestZZSaveEntryEditedTabLookStraddlesSave(t *testing.T) {
	for _, third := range []string{seSame, "third's own\n"} {
		for _, late := range []bool{false, true} {
			t.Run(map[bool]string{false: "look ends before the save", true: "look ends after the save"}[late]+"/"+third, func(t *testing.T) {
				top, d, s := seSetup(t, third)
				r39Type(t, d, "same", "edited ")
				in, release := make(chan struct{}), make(chan struct{})
				s.hook(func() { close(in); <-release })
				done := make(chan struct{})
				go func() { defer close(done); d.CheckDisk() }()
				<-in
				seSwap(t, top)
				if !late {
					close(release)
					<-done
				}
				d.Save(false)
				d.WaitSave()
				if late {
					close(release)
					<-done
				}
				for range 2 {
					d.CheckDisk()
					d.Save(false)
					d.WaitSave()
					seUntouched(t, top, third)
				}
			})
		}
	}
}

// A keystroke between placeForLook's snapshot (saveidentity.go:646) and its
// "nothing unsaved" decision made from that snapshot. The tab is edited by
// the time the look would rebind, so it does not follow the path: it is
// asked, nothing is written, even when third holds exactly the buffer's
// text (before the re-check under d.mu, that file became the base and the
// save wrote it). Third holds the same bytes
// as other, other bytes, or exactly the buffer's text after the keystroke.
func TestZZSaveEntryKeystrokeInsideLook(t *testing.T) {
	const typed = "edited same content\n"
	for _, third := range []string{seSame, "third's own\n", typed} {
		t.Run(third, func(t *testing.T) {
			top, d, _ := seSetup(t, third)
			seSwap(t, top)
			var once sync.Once
			lookAfterSnap = func(x *Document) {
				if x == d {
					once.Do(func() { r39Type(t, d, "same", "edited ") })
				}
			}
			d.CheckDisk()
			lookAfterSnap = nil
			if r39Text(d) != typed {
				t.Fatalf("premise: the keystroke did not land: %q", r39Text(d))
			}
			st, why := d.Status()
			t.Logf("after the look: held %s, base %s, modified %v, status %v %q", shortDir(d.HeldAt()), seBase(d), d.Modified(), st, why)
			if d.MergeDisk(Agent) {
				d.WaitSave()
			}
			t.Logf("after a merge: buffer %q, base %s", r39Text(d), seBase(d))
			r39Type(t, d, "edited", "again ")
			for range 2 { // the save, then cmd-S again: the answer
				d.Save(false)
				d.WaitSave()
				d.CheckDisk()
				st, why = d.Status()
				t.Logf("after a save: status %v %q", st, why)
				seUntouched(t, top, third)
			}
		})
	}
}

// The keystroke inside a look again, with other/a.go and third/a.go on
// different lines and the edit on a line third does not touch: a merge
// after that look never brings third's lines into the tab (it is not the
// file the tab read), and no save writes either file.
func TestZZSaveEntryKeystrokeInsideLookNoForeignMerge(t *testing.T) {
	const other = "one\ntwo\nthree\nfour\nfive\n"
	const third = "one\ntwo\nthree\nfour\nFIVE from third\n"
	top, d, _ := seSetupWith(t, other, third)
	seSwap(t, top)
	var once sync.Once
	lookAfterSnap = func(x *Document) {
		if x == d {
			once.Do(func() { r39Type(t, d, "one", "edited ") })
		}
	}
	d.CheckDisk()
	lookAfterSnap = nil
	const typed = "edited one\ntwo\nthree\nfour\nfive\n"
	if got := r39Text(d); got != typed {
		t.Fatalf("premise: the keystroke did not land: %q", got)
	}
	for range 3 { // a host merges each frame while it can
		if d.MergeDisk(Agent) {
			d.WaitSave()
		}
		d.CheckDisk()
	}
	if got := r39Text(d); got != typed {
		t.Fatalf("third/a.go's lines were merged into the tab: %q", got)
	}
	for range 2 { // the save, then cmd-S again: the answer
		d.Save(false)
		d.WaitSave()
		d.CheckDisk()
	}
	if got := readFile(t, filepath.Join(top, "third", "a.go")); got != third {
		t.Fatalf("third/a.go written: %q", got)
	}
	if got := readFile(t, filepath.Join(top, "other", "a.go")); got != other {
		t.Fatalf("other/a.go written: %q", got)
	}
}
