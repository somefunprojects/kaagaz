package ui

// R109 through the workspace: an edited open document whose folder is
// dropped, recreated, renamed or swapped. cmd-S then asks (the save is
// refused, the text stays, never clean); the next cmd-S is the answer
// "keep mine" and writes to the path as it resolves then. A real git.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func r109Git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func r109Put(t *testing.T, root, name, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func r109Read(root, name string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	return string(b), err == nil
}

// r109Workspace: a workspace on root (made by setup first) over the real
// store, polled.
func r109Workspace(t *testing.T, setup func(root string)) (*Workspace, *surface, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	setup(root)
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{Root: root, Store: filestore.Local{Poll: 20 * time.Millisecond}, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, "zz.txt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	return w, newSurface(t, w), root
}

// r109Repo: branch withdir has dir/a.go "base"; nodir has no dir/; other
// has dir/a.go "theirs". withdir is checked out.
func r109Repo(t *testing.T) func(root string) {
	return func(root string) {
		r109Git(t, root, "init", "-q", "-b", "withdir")
		r109Put(t, root, "zz.txt", "zz\n")
		r109Put(t, root, "dir/a.go", "base\n")
		r109Git(t, root, "add", "-A")
		r109Git(t, root, "commit", "-qm", "withdir")
		r109Git(t, root, "checkout", "-q", "-b", "nodir")
		r109Git(t, root, "rm", "-rq", "dir")
		r109Git(t, root, "commit", "-qm", "nodir")
		r109Git(t, root, "checkout", "-q", "withdir")
		r109Git(t, root, "checkout", "-q", "-b", "other")
		r109Put(t, root, "dir/a.go", "theirs\n")
		r109Git(t, root, "commit", "-qam", "other")
		r109Git(t, root, "checkout", "-q", "withdir")
	}
}

// r109Edit opens name and types text at its start.
func r109Edit(t *testing.T, w *Workspace, s *surface, name, text string) *tab {
	t.Helper()
	s.open(name)
	tb := w.tabs[name]
	if tb == nil {
		t.Fatalf("%s not open", name)
	}
	w.Event(s.h, port.PasteEvent{Text: text})
	s.settle()
	return tb
}

func r109Save(s *surface, tb *tab) {
	tb.doc.Save(false)
	tb.doc.WaitSave()
	s.settle()
}

// r109Asked: the save was refused and the person is asked; the text is
// still in the tab, unsaved; the tab is still open.
func r109Asked(t *testing.T, w *Workspace, tb *tab, name, text string) {
	t.Helper()
	if w.tabs[name] != tb {
		t.Fatalf("the tab of %s vanished", name)
	}
	if !strings.Contains(tb.doc.Buf.Snapshot().Text().String(), text) {
		t.Fatalf("the text %q is gone from the tab: %q", text, tb.doc.Buf.Snapshot().Text().String())
	}
	if !tb.doc.Modified() {
		t.Fatal("marked clean")
	}
	if st, why := tb.doc.Status(); st != view.SaveDiskChanged {
		t.Fatalf("not asked: state %v %q (failure %q)", st, why, tb.doc.SaveFailure())
	}
}

// r109KeepMine: the answer (the next cmd-S) writes the tab's text to the
// path as it resolves now, and the document is clean.
func r109KeepMine(t *testing.T, s *surface, tb *tab, root, name, want string) {
	t.Helper()
	r109Save(s, tb)
	if got, ok := r109Read(root, name); !ok || got != want {
		t.Fatalf("keep mine: %s = %q (exists %v), want %q; failure %q", name, got, ok, want, tb.doc.SaveFailure())
	}
	if tb.doc.Modified() {
		t.Fatalf("keep mine: still unsaved: %q", tb.doc.SaveFailure())
	}
}

// A real git checkout to a branch without dir/ under an edited open
// dir/a.go: cmd-S asks, the tab and its text stay; "keep mine" makes the
// folder again and saves there (review B2(c)).
func TestR109GitCheckoutDropsFolderThenSave(t *testing.T) {
	w, s, root := r109Workspace(t, r109Repo(t))
	tb := r109Edit(t, w, s, "dir/a.go", "MINE ")
	r109Git(t, root, "checkout", "-q", "nodir")
	if _, err := os.Stat(filepath.Join(root, "dir")); err == nil {
		t.Fatal("git left dir/")
	}
	time.Sleep(100 * time.Millisecond) // polls see it
	s.settle()
	r109Save(s, tb)
	r109Asked(t, w, tb, "dir/a.go", "MINE ")
	if _, ok := r109Read(root, "dir/a.go"); ok {
		t.Fatal("the refused save wrote dir/a.go")
	}
	r109KeepMine(t, s, tb, root, "dir/a.go", "MINE base\n")
}

// Review B2(a): the folder renamed (mv dir dir2) under an edited open
// dir/a.go: asked, nothing written in either place; "keep mine" makes
// dir/ again and saves there; dir2/a.go untouched.
func TestR109FolderRenamedThenSave(t *testing.T) {
	w, s, root := r109Workspace(t, func(root string) {
		r109Put(t, root, "zz.txt", "zz\n")
		r109Put(t, root, "dir/a.go", "base\n")
	})
	tb := r109Edit(t, w, s, "dir/a.go", "MINE ")
	if err := os.Rename(filepath.Join(root, "dir"), filepath.Join(root, "dir2")); err != nil {
		t.Fatal(err)
	}
	r109Save(s, tb)
	r109Asked(t, w, tb, "dir/a.go", "MINE ")
	if got, _ := r109Read(root, "dir2/a.go"); got != "base\n" {
		t.Fatalf("the refused save changed dir2/a.go: %q", got)
	}
	r109KeepMine(t, s, tb, root, "dir/a.go", "MINE base\n")
	if got, _ := r109Read(root, "dir2/a.go"); got != "base\n" {
		t.Fatalf("keep mine changed dir2/a.go: %q", got)
	}
}

// Review B3: the folder renamed, the file deleted from it (or never
// there: a new file), and a new dir/ whose a.go holds exactly the tab's
// text. The held folder is alive: not "removed", so never clean by the
// equal bytes; asked.
func TestR109LiveRenamedFolderEqualBytesNotClean(t *testing.T) {
	for _, c := range []struct {
		what, name string
		files      []string
	}{
		{"file deleted in the renamed folder", "dir/a.go", []string{"zz.txt", "dir/a.go"}},
		{"new file never saved", "dir/new.go", []string{"zz.txt", "dir/keep.go"}},
	} {
		t.Run(c.what, func(t *testing.T) {
			w, s, root := r109Workspace(t, func(root string) {
				for _, f := range c.files {
					r109Put(t, root, f, "base\n")
				}
			})
			if c.name == "dir/new.go" {
				if err := w.Open(s.h, c.name, nil); err != nil {
					t.Fatal(err)
				}
				s.settle()
			}
			tb := r109Edit(t, w, s, c.name, "MINE ")
			text := tb.doc.Buf.Snapshot().Text().String()
			if err := os.Rename(filepath.Join(root, "dir"), filepath.Join(root, "dir_orig")); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(filepath.Join(root, "dir_orig", filepath.Base(c.name)))
			r109Put(t, root, c.name, text)
			r109Save(s, tb)
			r109Asked(t, w, tb, c.name, "MINE ")
			if _, ok := r109Read(root, filepath.Join("dir_orig", filepath.Base(c.name))); ok {
				t.Fatal("the refused save wrote into the renamed folder")
			}
		})
	}
}

// The ruling's exception: the folder was replaced (a removed folder,
// R106's ghost) and the file at the path now holds exactly the tab's
// text: the save is done, clean, without asking.
func TestR109GitCheckoutGhostEqualBytesIsClean(t *testing.T) {
	w, s, root := r109Workspace(t, func(root string) {
		r109Repo(t)(root)
		r109Git(t, root, "checkout", "-q", "other")
		r109Put(t, root, "dir/a.go", "MINE base\n")
		r109Git(t, root, "commit", "-qam", "other is mine")
		r109Git(t, root, "checkout", "-q", "withdir")
	})
	tb := r109Edit(t, w, s, "dir/a.go", "MINE ")
	r109Git(t, root, "checkout", "-q", "nodir")
	r109Git(t, root, "checkout", "-q", "other")
	r109Save(s, tb)
	if tb.doc.Modified() {
		t.Fatalf("disk equals the tab after a replaced folder, yet unsaved: %q", tb.doc.SaveFailure())
	}
	if got, _ := r109Read(root, "dir/a.go"); got != "MINE base\n" {
		t.Fatalf("dir/a.go = %q", got)
	}
}

// Review S1: a tab with nothing unsaved follows the path through a
// checkout that drops and recreates its folder: it shows the new content,
// is not asked, and stays open.
func TestR109GitCheckoutCleanTabFollows(t *testing.T) {
	w, s, root := r109Workspace(t, r109Repo(t))
	s.open("dir/a.go")
	tb := w.tabs["dir/a.go"]
	r109Git(t, root, "checkout", "-q", "nodir")
	time.Sleep(100 * time.Millisecond)
	s.settle()
	r109Git(t, root, "checkout", "-q", "other")
	deadline := time.Now().Add(3 * time.Second)
	for tb.doc.Buf.Snapshot().Text().String() != "theirs\n" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		s.settle()
	}
	if w.tabs["dir/a.go"] != tb {
		t.Fatal("the tab vanished")
	}
	if got := tb.doc.Buf.Snapshot().Text().String(); got != "theirs\n" {
		st, why := tb.doc.Status()
		t.Fatalf("clean tab shows %q, want the new content; state %v %q", got, st, why)
	}
	if st, why := tb.doc.Status(); st == view.SaveDiskChanged {
		t.Fatalf("a clean tab was asked: %q", why)
	}
}

// A new file in a folder that does not exist yet has no identity at open;
// once the folder is made, its first save holds the folder it wrote in, and later saves go through it:
// the folder renamed after that first save is refused and asked, never
// written by the path into a new folder of that name.
func TestR109NewFolderFirstSaveBinds(t *testing.T) {
	w, s, root := r109Workspace(t, func(root string) { r109Put(t, root, "zz.txt", "zz\n") })
	if err := w.Open(s.h, "dir/new.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	tb := r109Edit(t, w, s, "dir/new.go", "one\n")
	if tb.doc.HeldAt().Valid() {
		t.Fatal("an identity with no folder")
	}
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o755); err != nil { // made by another tool (a plain save makes no folder)
		t.Fatal(err)
	}
	r109Save(s, tb)
	if got, _ := r109Read(root, "dir/new.go"); got != "one\n" || tb.doc.Modified() {
		t.Fatalf("first save: %q, modified %v, %q", got, tb.doc.Modified(), tb.doc.SaveFailure())
	}
	if !tb.doc.HeldAt().Valid() {
		t.Fatal("the first save held no folder")
	}
	// The tab is dirty before the folder moves: a clean tab would follow
	// the path silently (review S1) if a look ran between the move and
	// the edit, which is not what this test is about.
	w.Event(s.h, port.PasteEvent{Text: "two\n"})
	s.settle()
	if !tb.doc.Modified() {
		t.Fatal("premise: the tab is dirty before the folder moves")
	}
	if err := os.Rename(filepath.Join(root, "dir"), filepath.Join(root, "dir2")); err != nil {
		t.Fatal(err)
	}
	r109Put(t, root, "dir/new.go", "one\n")
	r109Save(s, tb)
	r109Asked(t, w, tb, "dir/new.go", "two\n")
	if got, _ := r109Read(root, "dir/new.go"); got != "one\n" {
		t.Fatalf("the refused save wrote by the path: %q", got)
	}
}

// Case renames under an edited open document (a volume that folds case,
// as macOS's default): the folder or the file re-cased by another tool is
// the same entry; cmd-S saves into it, clean, and no second file appears.
func TestR109CaseRenameThenSave(t *testing.T) {
	for _, c := range []struct{ what, from, to, file string }{
		{"file re-cased", "dir/a.go", "dir/A.go", "dir/A.go"},
		{"folder re-cased", "dir", "Dir", "Dir/a.go"},
	} {
		t.Run(c.what, func(t *testing.T) {
			w, s, root := r109Workspace(t, func(root string) {
				r109Put(t, root, "zz.txt", "zz\n")
				r109Put(t, root, "dir/a.go", "base\n")
			})
			if _, err := os.Stat(filepath.Join(root, "DIR")); err != nil {
				t.Skip("the volume does not fold case")
			}
			tb := r109Edit(t, w, s, "dir/a.go", "MINE ")
			if err := os.Rename(filepath.Join(root, filepath.FromSlash(c.from)), filepath.Join(root, filepath.FromSlash(c.to))); err != nil {
				t.Fatal(err)
			}
			r109Save(s, tb)
			if tb.doc.Modified() {
				t.Fatalf("not saved after a case rename: %q", tb.doc.SaveFailure())
			}
			if got, _ := r109Read(root, c.file); got != "MINE base\n" {
				t.Fatalf("%s = %q", c.file, got)
			}
			names, err := os.ReadDir(filepath.Dir(filepath.Join(root, filepath.FromSlash(c.file))))
			if err != nil {
				t.Fatal(err)
			}
			if len(names) != 1 {
				t.Fatalf("a second file appeared: %v", names)
			}
		})
	}
}
