//go:build darwin

package filestore

// Review 2: attacks on Local on macOS. A failing test states one defect;
// each says what was expected and what happened. Tests that need other
// volumes read REVIEW2_VOLS (a directory with one mounted volume per
// subdirectory: exfat, fat, hfs, apfscs) and skip without it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func r2vol(t *testing.T, name string) string {
	root := os.Getenv("REVIEW2_VOLS")
	if root == "" {
		t.Skip("REVIEW2_VOLS not set")
	}
	d := filepath.Join(root, name)
	if _, err := os.Stat(d); err != nil {
		t.Skip(err)
	}
	sub, err := os.MkdirTemp(d, "t")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(sub) })
	return sub
}

func r2strays(t *testing.T, dir string) []string {
	t.Helper()
	es, _ := os.ReadDir(dir)
	var out []string
	for _, e := range es {
		if strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), ".fseventsd") && e.Name() != ".Trashes" && !strings.HasPrefix(e.Name(), "._") {
			out = append(out, e.Name())
		}
	}
	return out
}

// The temporary name is "." + base + ".<random>.tmp". A file whose own name
// is near the limit (255 bytes) gets a temporary name over it, so an
// existing, writable, ordinary file cannot be saved at all.
// Expected: saved. Actual: "file name too long".
func TestReview2LongFileNameCannotBeSaved(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, strings.Repeat("n", 246)+".txt") // 250 bytes, legal
	if err := os.WriteFile(name, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, seen, _ := Local{}.Read(bg, name)
	_, err := Local{}.Write(bg, name, []byte("new\n"), &seen)
	if err != nil {
		t.Errorf("a file with a 250-byte name cannot be saved: %v", err)
	}
	// the same file, forced
	if _, err := (Local{}).Write(bg, name, []byte("new\n"), nil); err != nil {
		t.Errorf("forced: %v", err)
	}
	// and created
	name2 := filepath.Join(dir, strings.Repeat("m", 246)+".txt")
	_, seen, _ = Local{}.Read(bg, name2)
	if _, err := (Local{}).Write(bg, name2, []byte("new\n"), &seen); err != nil {
		t.Errorf("a new file with a 250-byte name cannot be created: %v", err)
	}
	// and in place (hard link): the journal name is 17 bytes + base
	// Changed expectation (ruling R15): a hard-linked file is refused with
	// the reason, and the explicit overwrite saves it, long name or not.
	os.Link(name, filepath.Join(dir, "other"))
	_, seen, _ = Local{}.Read(bg, name)
	l := Local{} // Changed (R43): no journal directory
	if _, err := l.Write(bg, name, []byte("new2\n"), &seen); !errors.Is(err, ErrNeedsOverwrite) {
		t.Errorf("hard-linked, long name: %v, want ErrNeedsOverwrite", err)
	}
	if _, err := l.write(bg, name, []byte("new2\n"), &seen, Options{Overwrite: true}); err != nil {
		t.Errorf("in place, long name: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "other")); string(got) != "new2\n" {
		t.Errorf("in place, long name: the other link holds %q", got)
	}
}

// An ordinary save (exchange) throws away everything about the file except
// its permission bits: extended attributes (Finder tags, the quarantine
// mark, "where from", any application's own), the ACL, the Finder flags
// (hidden), the group, the creation time. DECISIONS admits attributes and
// ACLs; the group and flags are not mentioned. Losing com.apple.quarantine
// by pressing cmd-S un-quarantines a downloaded script.
// Expected: each survives a save. Actual: each is reported below.
func TestReview2ExchangeDropsMetadata(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "f.sh")
	os.WriteFile(name, []byte("old\n"), 0o755)
	xattrs := map[string]string{
		"com.apple.quarantine":                "0083;00000000;Safari;",
		"com.apple.metadata:_kMDItemUserTags": "bplist-fake",
		"user.mine":                           "value",
		"com.apple.ResourceFork":              "resource fork bytes",
	}
	for k, v := range xattrs {
		if err := unix.Setxattr(name, k, []byte(v), 0); err != nil {
			t.Logf("setxattr %s: %v", k, err)
			delete(xattrs, k)
		}
	}
	var other int = -1
	gs, _ := os.Getgroups()
	for _, g := range gs {
		if g != os.Getegid() && os.Chown(name, -1, g) == nil {
			other = g
			break
		}
	}
	aclOK := exec.Command("chmod", "+a", "everyone allow read", name).Run() == nil
	flagOK := exec.Command("chflags", "hidden", name).Run() == nil
	before, _ := os.Stat(name)
	birth := before.Sys().(*syscall.Stat_t).Birthtimespec
	time.Sleep(20 * time.Millisecond)

	_, seen, _ := Local{}.Read(bg, name)
	if _, err := (Local{}).Write(bg, name, []byte("new\n"), &seen); err != nil {
		t.Fatal(err)
	}
	for k := range xattrs {
		buf := make([]byte, 256)
		if _, err := unix.Getxattr(name, k, buf); err != nil {
			t.Errorf("extended attribute %s lost by a save: %v", k, err)
		}
	}
	after, _ := os.Stat(name)
	st := after.Sys().(*syscall.Stat_t)
	if other >= 0 && int(st.Gid) != other {
		t.Errorf("group changed by a save: was %d, now %d (the mode bits, kept, now grant the group permissions to a different group)", other, st.Gid)
	}
	if aclOK {
		out, _ := exec.Command("ls", "-le", name).CombinedOutput()
		if !strings.Contains(string(out), "allow read") {
			t.Errorf("ACL lost by a save: %s", out)
		}
	}
	if flagOK && st.Flags&unix.UF_HIDDEN == 0 {
		t.Errorf("Finder flag 'hidden' lost by a save")
	}
	if st.Birthtimespec != birth {
		t.Errorf("creation time changed by a save: %v -> %v", birth, st.Birthtimespec)
	}
}

// Read opens whatever the name is. A FIFO blocks forever (the context is
// ignored), a device like /dev/zero is read until memory runs out. Write
// refuses anything that is not a regular file; Read does not.
// Expected: an error. Actual: Read hangs.
func TestReview2ReadOfFIFOHangs(t *testing.T) {
	name := filepath.Join(t.TempDir(), "fifo")
	if err := unix.Mkfifo(name, 0o644); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(bg, 300*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := Local{}.Read(ctx, name)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Errorf("a FIFO was read as a file")
		}
	case <-time.After(2 * time.Second):
		t.Errorf("Read of a FIFO still blocked 1.7 s after its context expired")
		// let the goroutine go
		if w, err := os.OpenFile(name, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			w.Close()
		}
		<-done
	}
}

// Names that differ only in case, or only in Unicode normal form, are one
// file on the default macOS volume. Saving under the other spelling must
// write that file and keep the spelling on disk.
func TestReview2CaseAndNormalForm(t *testing.T) {
	dir := t.TempDir()
	if _, err := os.Stat(strings.ToUpper(dir)); err != nil {
		t.Skip("case-sensitive volume")
	}
	for _, c := range [][2]string{{"Foo.txt", "foo.txt"}, {"café.txt", "café.txt"}} {
		os.WriteFile(filepath.Join(dir, c[0]), []byte("old\n"), 0o644)
		p := filepath.Join(dir, c[1])
		_, seen, err := Local{}.Read(bg, p)
		if err != nil || !seen.Exists {
			t.Fatalf("%q: %v %v", c[1], seen.Exists, err)
		}
		if _, err := (Local{}).Write(bg, p, []byte("new\n"), &seen); err != nil {
			t.Errorf("%q: %v", c[1], err)
		}
		es, _ := os.ReadDir(dir)
		var names []string
		for _, e := range es {
			names = append(names, e.Name())
		}
		found := false
		for _, n := range names {
			if n == c[0] {
				found = true
			}
		}
		if !found {
			t.Errorf("saving as %q renamed the file on disk: directory now %q, was %q", c[1], names, c[0])
		}
		if got, _ := os.ReadFile(filepath.Join(dir, c[0])); string(got) != "new\n" {
			t.Errorf("%q holds %q", c[0], got)
		}
		for _, n := range names {
			os.Remove(filepath.Join(dir, n))
		}
	}
}

// Symbolic links: a loop is an error, not a hang; a link through a linked
// directory, an absolute link and a link to another volume keep the link
// and write the target.
func TestReview2Symlinks(t *testing.T) {
	dir := t.TempDir()
	os.Symlink("b", filepath.Join(dir, "a"))
	os.Symlink("a", filepath.Join(dir, "b"))
	if _, err := (Local{}).Write(bg, filepath.Join(dir, "a"), []byte("x"), nil); err == nil {
		t.Errorf("a symlink loop was written")
	}
	if fi, err := os.Lstat(filepath.Join(dir, "a")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the loop's link was replaced")
	}
	// a link whose target's directory is itself reached through a link
	os.Mkdir(filepath.Join(dir, "real"), 0o755)
	os.Symlink("real", filepath.Join(dir, "dl"))
	os.WriteFile(filepath.Join(dir, "real", "f"), []byte("old"), 0o644)
	os.Symlink(filepath.Join("dl", "f"), filepath.Join(dir, "lf"))
	_, seen, _ := Local{}.Read(bg, filepath.Join(dir, "lf"))
	if _, err := (Local{}).Write(bg, filepath.Join(dir, "lf"), []byte("new"), &seen); err != nil {
		t.Error(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "real", "f")); string(got) != "new" {
		t.Errorf("target holds %q", got)
	}
	if s := r2strays(t, filepath.Join(dir, "real")); len(s) > 0 {
		t.Errorf("left: %v", s)
	}
	// a link to a directory
	os.Symlink("real", filepath.Join(dir, "ld"))
	if _, err := (Local{}).Write(bg, filepath.Join(dir, "ld"), []byte("x"), nil); err == nil {
		t.Errorf("a link to a directory was written")
	}
	if fi, err := os.Stat(filepath.Join(dir, "real")); err != nil || !fi.IsDir() {
		t.Errorf("the directory is gone")
	}
}

// Forced save (seen == nil; the editor's "save anyway") of a name that
// turns into a directory: the name is a file when Write looks, a directory
// when it exchanges. RENAME_SWAP exchanges a file with a directory happily;
// the unconditional path does not look at what came out and then tries to
// remove it. A non-empty directory is left hidden under the temporary name
// (".f.txt.123.tmp"), an empty one is deleted, and Write reports success.
// Expected: an error, the directory still under its name. Actual: see log.
func TestReview2ForcedSaveSwapsADirectoryAway(t *testing.T) {
	if testing.Short() {
		t.Skip("crash and race soak (15-90 s): runs in scripts/check full")
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "f.txt")
	side := filepath.Join(dir, "side")
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // the other program: file -> directory with a child -> file ...
		defer wg.Done()
		for !stop.Load() {
			os.Rename(name, side) // file away
			os.Mkdir(name, 0o755) // directory under the name
			os.WriteFile(filepath.Join(name, "child"), []byte("precious"), 0o644)
			time.Sleep(50 * time.Microsecond)
			os.Remove(filepath.Join(name, "child"))
			os.Remove(name)
			os.Rename(side, name) // file back
			os.WriteFile(name, []byte("file\n"), 0o644)
			time.Sleep(50 * time.Microsecond)
		}
	}()
	os.WriteFile(name, []byte("file\n"), 0o644)
	bad := 0
	deadline := time.Now().Add(15 * time.Second)
	// Changed expectation (ruling R15). "Forced" is now a write conditional
	// on what was just read, so a directory under the name is refused
	// outright; only one that arrives after the last look can be taken out
	// by the exchange. Then the save is NOT an error and the directory is
	// NOT put back (no completed step is undone): it is kept, with its
	// child, under a findable name, and the result says so. Hidden, that
	// is unreported, or emptied, is still the failure.
	displaced := 0
	for time.Now().Before(deadline) && bad == 0 && displaced == 0 {
		res, err := Local{}.write(bg, name, []byte("ours\n"), nil, Options{})
		if err != nil {
			continue
		}
		for _, s := range r2strays(t, dir) {
			if fi, e := os.Lstat(filepath.Join(dir, s)); e == nil && fi.IsDir() {
				child, _ := os.ReadFile(filepath.Join(dir, s, "child"))
				// Changed (R43): a save renames and never exchanges, so no
				// directory is ever displaced; one beside the file is the
				// failure.
				bad++
				t.Errorf("forced Write returned nil and left the other program's directory hidden as %s (result %+v, child %q)", s, res, child)
			}
		}
	}
	stop.Store(true)
	wg.Wait()
	// Changed (R43): whatever a save left beside the file is deleted at
	// the next open; nothing may remain after it.
	Local{}.RemoveLeftovers(bg, name)
	if s := r2strays(t, dir); len(s) > 0 {
		t.Errorf("left beside the file after the next open: %v", s)
	}
	t.Logf("directories displaced and reported: %d", displaced)
}

// The undo of a refused exchange is itself blind. Sequence: X replaces the
// file after our check (so the exchange takes X's file out and puts ours
// in); while we hash what came out, Y replaces the file again (over ours);
// we "undo": the second exchange puts X's older file back under the name
// and takes Y's newest out, which the deferred Remove deletes. ErrChanged
// is returned, but the newest content of the other program is gone and an
// older one is back. The other program here only ever renames a complete
// new file into place, numbered upwards, and before each rename looks at
// what the name holds: its own previous file, or ours, never an older one
// of its own.
func TestReview2UndoOfExchangeLosesANewerWrite(t *testing.T) {
	if testing.Short() {
		t.Skip("crash and race soak (15-90 s): runs in scripts/check full")
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "f.txt")
	pool := filepath.Join(dir, "pool")
	os.Mkdir(pool, 0o755)
	const perRound = 400
	pad := bytes.Repeat([]byte("p"), 8<<20) // hashing what came out takes a few ms
	var lost atomic.Int32
	rounds, kept := 0, 0
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) && lost.Load() == 0 {
		rounds++
		os.WriteFile(name, []byte("start"), 0o644)
		src := filepath.Join(pool, "src")
		os.WriteFile(src, pad, 0o644)
		var done atomic.Bool
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer done.Store(true)
			head := make([]byte, 14)
			for i := 0; i < perRound; i++ {
				// what is there now
				if f, err := os.Open(name); err == nil {
					n, _ := f.Read(head)
					f.Close()
					var j int
					if _, err := fmt.Sscanf(string(head[:n]), "theirs %d", &j); err == nil && j < i-1 {
						lost.Add(1)
						t.Errorf("round %d: the other program last put file %d under the name and now finds its older file %d there: %d was deleted", rounds, i-1, j, i-1)
						return
					}
				}
				p := filepath.Join(pool, fmt.Sprint(i))
				exec.Command("cp", "-c", src, p).Run() // clone: fast
				f, err := os.OpenFile(p, os.O_WRONLY, 0)
				if err != nil {
					continue
				}
				f.WriteAt([]byte(fmt.Sprintf("theirs %06d\n", i)), 0)
				f.Close()
				os.Rename(p, name)
				time.Sleep(time.Duration(i%5*400) * time.Microsecond)
			}
		}()
		for n := 0; !done.Load(); n++ {
			_, seen, err := Local{}.Read(bg, name)
			if err != nil {
				continue
			}
			Local{}.Write(bg, name, []byte(fmt.Sprintf("ours %d.%d\n", rounds, n)), &seen)
		}
		wg.Wait()
		// Changed (R43): a save renames and never exchanges: nothing of the
		// other program's is taken out and kept, and nothing may be left.
		if s := r2strays(t, dir); len(s) > 0 {
			t.Errorf("left: %v", s)
		}
	}
	t.Logf("%d rounds; %d displaced versions kept", rounds, kept)
}

// Another program that writes in place (open, write at 0, close; no
// truncation) while we save. Any ordering would be acceptable: it first
// (then we must refuse), or it second (then its bytes are in the file). If
// its whole open-write-close fell inside our Write call, Write returned
// nil, and the file afterwards is exactly ours, its write vanished and
// nobody was told. DECISIONS admits this window; this measures it.
func TestReview2InPlaceWriterLostUpdateRate(t *testing.T) {
	if testing.Short() {
		t.Skip("crash and race soak (15-90 s): runs in scripts/check full")
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "f.txt")
	ours := bytes.Repeat([]byte("o"), 1<<20)
	os.WriteFile(name, ours, 0o644)
	type iv struct{ a, b time.Time }
	var mu sync.Mutex
	var theirs []iv
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			a := time.Now()
			f, err := os.OpenFile(name, os.O_WRONLY, 0)
			if err != nil {
				continue
			}
			time.Sleep(300 * time.Microsecond) // a program that computes a little between open and write
			_, err = f.WriteAt([]byte("THEIRS"), 0)
			f.Close()
			b := time.Now()
			if err == nil {
				mu.Lock()
				theirs = append(theirs, iv{a, b})
				mu.Unlock()
			}
		}
	}()
	lost, saves := 0, 0
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		_, seen, err := Local{}.Read(bg, name)
		if err != nil {
			continue
		}
		mu.Lock()
		theirs = theirs[:0]
		mu.Unlock()
		t0 := time.Now()
		_, err = Local{}.Write(bg, name, ours, &seen)
		t1 := time.Now()
		if err != nil {
			continue
		}
		saves++
		time.Sleep(2 * time.Millisecond) // let a straddling writer finish
		mu.Lock()
		inside := 0
		for _, v := range theirs {
			if v.a.After(t0) && v.b.Before(t1) {
				inside++
			}
		}
		mu.Unlock()
		if inside > 0 {
			stop.Store(true)
			wg.Wait()
			got, _ := os.ReadFile(name)
			if bytes.Equal(got, ours) {
				lost++
			}
			stop.Store(false)
			wg.Add(1)
			go func() { defer wg.Done() }()
		}
		if stop.Load() {
			break
		}
	}
	stop.Store(true)
	wg.Wait()
	t.Logf("%d successful saves, %d of them silently discarded a complete in-place write by another program", saves, lost)
}

// A file that is replaced by a FIFO between Write's first look and its
// open for writing would block; not attempted (needs a hook). What can be
// tested: a FIFO and a directory under the name are refused, untouched.
func TestReview2NotRegular(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	unix.Mkfifo(fifo, 0o644)
	if _, err := (Local{}).Write(bg, fifo, []byte("x"), nil); err == nil {
		t.Errorf("a FIFO was written")
	}
	if fi, _ := os.Lstat(fifo); fi.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("the FIFO was replaced")
	}
	d := filepath.Join(dir, "d")
	os.Mkdir(d, 0o755)
	if _, err := (Local{}).Write(bg, d, []byte("x"), nil); err == nil {
		t.Errorf("a directory was written")
	}
	if s := r2strays(t, dir); len(s) > 0 {
		t.Errorf("left: %v", s)
	}
}

// Immutable (chflags uchg) and 0200/0400 files.
func TestReview2FlagsAndOddModes(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "locked.txt")
	os.WriteFile(name, []byte("old\n"), 0o644)
	_, seen, _ := Local{}.Read(bg, name)
	if exec.Command("chflags", "uchg", name).Run() == nil {
		_, err := Local{}.Write(bg, name, []byte("new\n"), &seen)
		if !errors.Is(err, ErrReadOnly) {
			t.Errorf("locked file: %v", err)
		}
		if got, _ := os.ReadFile(name); string(got) != "old\n" {
			t.Errorf("locked file changed: %q", got)
		}
		exec.Command("chflags", "nouchg", name).Run()
	}
	// write-only file (0200): the user may write it. Forced save.
	wo := filepath.Join(dir, "wo.txt")
	os.WriteFile(wo, []byte("old\n"), 0o200)
	os.Chmod(wo, 0o200)
	// Changed expectation (rulings R8, R15): there is no unconditional
	// write. A file that cannot be read cannot be compared with anything
	// the user was shown, so the save is refused with that reason and the
	// file is left as it is. Before, its unseen content was overwritten.
	if _, err := (Local{}).Write(bg, wo, []byte("new\n"), nil); err == nil {
		t.Errorf("0200 file, forced: written although its content could not be read")
	}
	e, _ := (Identity{Exists: true, Hashed: true, Hash: sha256.Sum256([]byte("old\n"))}).Expect()
	if _, err := (Local{}).Replace(bg, wo, e, sha256.Sum256([]byte("new\n")), []byte("new\n"), Options{}); !errors.Is(err, ErrUnreadable) {
		t.Errorf("0200 file: %v, want ErrUnreadable", err)
	}
	os.Chmod(wo, 0o600)
	if got, _ := os.ReadFile(wo); string(got) != "old\n" {
		t.Errorf("0200 file changed by a refused save: %q", got)
	}
	os.Chmod(wo, 0o200)
	if fi, _ := os.Stat(wo); fi.Mode().Perm() != 0o200 {
		t.Errorf("0200 became %o", fi.Mode().Perm())
	}
	// setgid/sticky bits on the file
	sg := filepath.Join(dir, "sg.txt")
	os.WriteFile(sg, []byte("old\n"), 0o644)
	os.Chmod(sg, 0o644|os.ModeSetgid|os.ModeSticky)
	fi0, _ := os.Stat(sg)
	_, seen, _ = Local{}.Read(bg, sg)
	if _, err := (Local{}).Write(bg, sg, []byte("new\n"), &seen); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(sg); fi.Mode() != fi0.Mode() {
		t.Errorf("mode %v became %v", fi0.Mode(), fi.Mode())
	}
	if s := r2strays(t, dir); len(s) > 0 {
		t.Errorf("left: %v", s)
	}
}

// NOTE: "fat" (MS-DOS, FSKit, macOS 27.2) was in this list in the first
// run. There, Local.Write's create failed like exFAT's, one replace
// returned, and then a direct renamex_np(RENAME_SWAP) on that volume never
// returned: the test binary became unkillable (state E) and the image could
// not be detached. It is left out so that nobody repeats that by accident.
//
// Volumes without hard links (exFAT, FAT: USB sticks, SD cards, many
// network shares). Creating a file conditionally uses link(2), which these
// refuse, so a NEW file cannot be saved there at all.
// Expected: created. Actual: "operation not supported".
func TestReview2OtherVolumes(t *testing.T) {
	for _, v := range []string{"exfat", "hfs", "apfscs"} {
		t.Run(v, func(t *testing.T) {
			dir := r2vol(t, v)
			l := Local{} // Changed (R43): no journal directory
			// create
			nf := filepath.Join(dir, "new.txt")
			_, seen, err := l.Read(bg, nf)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := l.Write(bg, nf, []byte("created\n"), &seen); err != nil {
				t.Errorf("a new file cannot be created on %s: %v", v, err)
			}
			// replace, conditional
			ef := filepath.Join(dir, "old.txt")
			os.WriteFile(ef, []byte("old\n"), 0o644)
			_, seen, _ = l.Read(bg, ef)
			if _, err := l.Write(bg, ef, []byte("new\n"), &seen); err != nil {
				t.Errorf("replace on %s: %v", v, err)
			}
			if got, _ := os.ReadFile(ef); string(got) != "new\n" {
				t.Errorf("%s: file %q", v, got)
			}
			// stale identity is refused
			os.WriteFile(ef, []byte("theirs\n"), 0o644)
			if _, err := l.Write(bg, ef, []byte("mine\n"), &seen); !errors.Is(err, ErrChanged) {
				t.Errorf("%s: stale write: %v", v, err)
			}
			if got, _ := os.ReadFile(ef); string(got) != "theirs\n" {
				t.Errorf("%s: file %q", v, got)
			}
			// which mechanism
			tmp := filepath.Join(dir, "x1")
			os.WriteFile(tmp, []byte("1"), 0o644)
			t.Logf("%s: swap -> %v", v, swap(tmp, ef))
			os.Remove(tmp)
			// link from the boot volume to here: temp must be beside the target
			link := filepath.Join(t.TempDir(), "link.txt")
			os.Symlink(ef, link)
			_, seen, _ = l.Read(bg, link)
			if _, err := l.Write(bg, link, []byte("via link\n"), &seen); err != nil {
				t.Errorf("%s: through a link from another volume: %v", v, err)
			}
			if got, _ := os.ReadFile(ef); string(got) != "via link\n" {
				t.Errorf("%s: file %q", v, got)
			}
			if s := r2strays(t, dir); len(s) > 0 {
				t.Errorf("%s: left: %v", v, s)
			}
		})
	}
}

// A full volume. The exchange needs room for a second copy; failing is
// fair, but the old content must survive and nothing may be left.
func TestReview2FullVolume(t *testing.T) {
	for _, v := range []string{"hfs", "apfscs", "exfat"} {
		t.Run(v, func(t *testing.T) {
			dir := r2vol(t, v)
			name := filepath.Join(dir, "f.txt")
			old := bytes.Repeat([]byte("a"), 1<<20)
			os.WriteFile(name, old, 0o644)
			// fill the volume
			fill := filepath.Join(dir, "fill")
			f, _ := os.Create(fill)
			chunk := bytes.Repeat([]byte("f"), 64<<10)
			for {
				if _, err := f.Write(chunk); err != nil {
					break
				}
			}
			f.Sync()
			f.Close()
			defer os.Remove(fill)
			_, seen, _ := Local{}.Read(bg, name)
			_, err := Local{}.Write(bg, name, bytes.Repeat([]byte("b"), 1<<20), &seen)
			got, _ := os.ReadFile(name)
			t.Logf("%s: same-size save on a full volume: %v", v, err)
			if err != nil && !bytes.Equal(got, old) {
				t.Errorf("%s: failed save changed the file (%d bytes)", v, len(got))
			}
			if err == nil && !bytes.Equal(got, bytes.Repeat([]byte("b"), 1<<20)) {
				t.Errorf("%s: reported saved, file is not the new content", v)
			}
			if s := r2strays(t, dir); len(s) > 0 {
				t.Errorf("%s: left: %v", v, s)
			}
			// in place (hard link) growing on a full volume: partial overwrite
			if v == "exfat" {
				return
			}
			other := filepath.Join(dir, "other")
			if os.Link(name, other) != nil {
				return
			}
			jd := t.TempDir()
			_, seen, _ = Local{}.Read(bg, name)
			big := bytes.Repeat([]byte("c"), 3<<20)
			_, err = Local{}.Write(bg, name, big, &seen) // Changed (R43): no journal directory
			got2, _ := os.ReadFile(name)
			es, _ := os.ReadDir(jd)
			t.Logf("%s: growing in-place save on a full volume: err=%v; file now %d bytes (old %d, new %d), equal to old=%v; journal files %d", v, err, len(got2), len(got), len(big), bytes.Equal(got2, got), len(es))
			if err != nil && !bytes.Equal(got2, got) && len(es) == 0 {
				t.Errorf("%s: file damaged and no journal", v)
			}
		})
	}
}
