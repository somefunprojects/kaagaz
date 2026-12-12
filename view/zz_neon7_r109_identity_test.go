// R109: a document's write identity is (handle on the parent directory taken at
// open, base name); before reporting a save done, the held directory is
// compared with what the path names now; a racing check fails as a prompt
// (never a wrong-file write, never a clean mark); a refused save never marks
// clean; every save/read/look holds its own ref and handles are ref-counted.
package view

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type zzNeon7HookStore struct {
	filestore.Store
	mu           sync.Mutex
	beforeRead   func(ctx context.Context, name string)
	beforeRepl   func(ctx context.Context, name string)
	afterReplace func(ctx context.Context, name string, res filestore.Result, err error)
}

func (h *zzNeon7HookStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	h.mu.Lock()
	fn := h.beforeRead
	h.mu.Unlock()
	if fn != nil {
		fn(ctx, name)
	}
	return h.Store.Read(ctx, name)
}

func (h *zzNeon7HookStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	h.mu.Lock()
	bf := h.beforeRepl
	af := h.afterReplace
	h.mu.Unlock()
	if bf != nil {
		bf(ctx, name)
	}
	res, err := h.Store.Replace(ctx, name, expect, newHash, content, opt)
	if af != nil {
		af(ctx, name, res, err)
	}
	return res, err
}

// BIG: When a document is opened before its parent directory exists, it has no
// At (!at.Valid()). On its first save, Local.Replace binds the folder it wrote
// into via Binder, and Document.write calls d.adoptAt(bind, err), which updates
// d.at but leaves local variable `at` invalid. Step 7 (`if ... && at.Valid()`)
// is therefore skipped completely! If the directory is swapped during that
// first save, Document.write marks the document CLEAN, and the immediately
// following d.look(afterSaved) -> placeForLook sees !d.Modified(), silently
// rebinds to the new directory, and merges the other file's text over the
// user's buffer, losing the user's text with no prompt.
func TestZZNeon7R109FirstSaveOfNewFolderSkipsPostWriteCheck(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	p := filepath.Join(dir, "new.go")

	hs := &zzNeon7HookStore{Store: filestore.Local{}}
	// Open before dir exists: no identity yet.
	d, err := OpenDocument(context.Background(), hs, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.HeldAt().Valid() {
		t.Fatal("premise: expected no identity when parent folder does not exist at open")
	}

	r39Type(t, d, "", "MY_NEW_TEXT\n")

	// Another tool creates dir/ so plain first save can write there.
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Right after Local.Replace commits into dir/new.go (before Document.write
	// runs step 7), swap dir -> dir_old and recreate dir/new.go with different text.
	var once sync.Once
	hs.mu.Lock()
	hs.afterReplace = func(_ context.Context, _ string, _ filestore.Result, rerr error) {
		if rerr != nil {
			return
		}
		once.Do(func() {
			_ = os.Rename(dir, filepath.Join(top, "dir_old"))
			_ = os.Mkdir(dir, 0o755)
			_ = os.WriteFile(p, []byte("SWAPPED_THEIRS\n"), 0o644)
		})
	}
	hs.mu.Unlock()

	d.Save(false)
	d.WaitSave()

	bufText := d.Buf.Snapshot().Text().String()
	st, why := d.Status()
	if bufText != "MY_NEW_TEXT\n" {
		t.Fatalf("first save racing swap lost user text in buffer: got %q, want %q (Modified=%v Status=%v %q)",
			bufText, "MY_NEW_TEXT\n", d.Modified(), st, why)
	}
	if !d.Modified() || d.SaveFailure() == "" || !d.DiskConflict() {
		t.Fatalf("first save racing swap skipped post-write Where check and marked clean: Modified=%v SaveFailure=%q DiskConflict=%v Status=(%v, %q)",
			d.Modified(), d.SaveFailure(), d.DiskConflict(), st, why)
	}
}

// BIG: A racing ghost check must fail as a prompt, never a wrong-file write or
// clean mark. When the parent directory was removed and replaced with a new dir
// whose file briefly matches the buffer's bytes, ghostSame rebinds d.at to the
// new dir before Replace. If another writer changes that replacement file
// between ghostSame and Replace, Replace returns ErrChanged and Document.write's
// R39 retry loop silently overwrites the other writer's file and marks clean
// without ever asking the user.
func TestZZNeon7R109GhostRaceOverwritesDifferentFileWithoutPrompt(t *testing.T) {
	t.Skip("manager ruling 2026-11-27: known-open in R109 (Neon round 7, race window / follower) — a write between the ghost's equal-bytes check and the replace is overwritten by the R39 retry")
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	if err := os.WriteFile(p, []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	hs := &zzNeon7HookStore{Store: filestore.Local{}}
	d, err := OpenDocument(context.Background(), hs, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	r39Type(t, d, "", "MINE ")

	// Remove original dir and recreate dir/a.go holding the buffer's bytes so
	// ghostSame matches.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("MINE base\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Simulate another writer changing the replacement dir/a.go right after
	// ghostSame's reads and before Store.Replace runs.
	var once sync.Once
	hs.mu.Lock()
	hs.beforeRepl = func(_ context.Context, _ string) {
		once.Do(func() {
			_ = os.WriteFile(p, []byte("OTHER_WRITER\n"), 0o644)
		})
	}
	hs.mu.Unlock()

	d.Save(false)
	d.WaitSave()

	gotDisk, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotDisk) != "OTHER_WRITER\n" {
		t.Fatalf("racing ghost check overwrote replacement dir/a.go: disk=%q, want %q (Modified=%v SaveFailure=%q)",
			gotDisk, "OTHER_WRITER\n", d.Modified(), d.SaveFailure())
	}
	if !d.Modified() || !d.DiskConflict() {
		t.Fatalf("racing ghost check did not fail as prompt: Modified=%v DiskConflict=%v SaveFailure=%q",
			d.Modified(), d.DiskConflict(), d.SaveFailure())
	}
}

// BIG: Document.Close does not wait for look(onEvent) (CheckDisk / Watch), so
// Close can release d.at while placeForLook is inside d.rebind(ctx):
//   - If rebind fails (e.g. dir replaced by a regular file -> ENOTDIR), line 234
//     calls d.held() (returning zero At{Dir: nil}) and line 235 calls a.Where(),
//     which panics with a nil pointer dereference.
//   - If rebind succeeds (e.g. dir replaced by a new dir), d.rebind does not
//     check d.closed and installs a new DirHandle on the closed document,
//     leaking the fd/DirHandle permanently.
func TestZZNeon7R109CloseDuringLookRebindPanicsOrLeaksDirHandle(t *testing.T) {
	t.Run("rebind fails panics on nil DirHandle", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(top, "dir")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte("base\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		hs := &zzNeon7HookStore{Store: filestore.Local{}}
		d, err := OpenDocument(context.Background(), hs, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}

		// Replace dir/ with a regular file so rebind fails with ENOTDIR.
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir, []byte("i am a file\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		hs.mu.Lock()
		hs.beforeRead = func(_ context.Context, _ string) {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		hs.mu.Unlock()

		panicCh := make(chan any, 1)
		go func() {
			defer func() {
				panicCh <- recover()
			}()
			d.CheckDisk()
		}()

		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("premise: CheckDisk never entered rebind Read")
		}
		d.Close()
		close(release)

		if r := <-panicCh; r != nil {
			t.Fatalf("CheckDisk panicked when Close ran during rebind: %v", r)
		}
	})

	t.Run("rebind succeeds leaks DirHandle on closed document", func(t *testing.T) {
		before := filestore.HeldDirs()
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(top, "dir")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte("base\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		hs := &zzNeon7HookStore{Store: filestore.Local{}}
		d, err := OpenDocument(context.Background(), hs, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}

		// Replace dir/ with a new dir/a.go so rebind succeeds.
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("new\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		hs.mu.Lock()
		hs.beforeRead = func(_ context.Context, _ string) {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		hs.mu.Unlock()

		done := make(chan struct{})
		go func() {
			defer close(done)
			d.CheckDisk()
		}()

		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("premise: CheckDisk never entered rebind Read")
		}
		d.Close()
		close(release)
		<-done

		if after := filestore.HeldDirs(); after != before {
			t.Fatalf("DirHandle leaked on closed document after concurrent rebind: HeldDirs before=%d after=%d", before, after)
		}
	})
}

// BIG: Reload (and Discard) does not clear d.awayArmed. After a refused save
// on a removed/replaced folder arms awayArmed, calling Reload reads ENOENT
// through the dead directory handle, replaces the buffer with empty "", and
// leaves awayArmed=true. The next cmd-S then treats the stale arming as "keep
// mine" and silently overwrites the replacement directory's file with ""
// without asking.
func TestZZNeon7R109ReloadAfterRefusedSaveKeepsAwayArmedAndWipesReplacementFile(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	if err := os.WriteFile(p, []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	d, err := OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	r39Type(t, d, "", "MINE ")

	// Simulate branch switch dropping and recreating dir/ with different content.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("THEIRS_IMPORTANT\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Refused save arms awayArmed.
	d.Save(false)
	d.WaitSave()
	if !d.DiskConflict() || d.SaveFailure() == "" {
		t.Fatalf("premise: expected refused save prompt, got DiskConflict=%v SaveFailure=%q", d.DiskConflict(), d.SaveFailure())
	}

	// User chooses Reload (discarding their unsaved edit rather than keeping it).
	d.Reload()
	d.WaitSave()

	// Next Save must NOT use the stale awayArmed from before Reload to overwrite
	// dir/a.go ("THEIRS_IMPORTANT\n") with empty "".
	d.Save(false)
	d.WaitSave()

	gotDisk, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotDisk) != "THEIRS_IMPORTANT\n" {
		t.Fatalf("Save after Reload used stale awayArmed and overwrote replacement dir/a.go with %q (want %q)", gotDisk, "THEIRS_IMPORTANT\n")
	}
}
