package view

// The save rule R39 with R40(a), at the lowest layer that proves it (R30:
// no display, no agent): a plain process writes the file on disk while
// the person types. Real files, the real store, its own poll.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// r39Open opens path on the real store, polled every 10 ms.
func r39Open(t *testing.T, path string) *Document {
	t.Helper()
	d, err := OpenDocument(context.Background(), filestore.Local{Poll: 10 * time.Millisecond}, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// r39Type is the person typing text where the buffer holds before (its
// first occurrence), as one transaction of the human's.
func r39Type(t *testing.T, d *Document, before, text string) {
	t.Helper()
	for range 100 {
		cur := d.Buf.Snapshot()
		at := strings.Index(cur.Text().String(), before)
		if at < 0 {
			t.Fatalf("typing: %q is not in %q", before, cur.Text().String())
		}
		cs, err := change.New(cur.Text().Len(), change.Replace{Start: at, End: at, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		res, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew, HeadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Stale && len(res.Conflicts) == 0 {
			return
		}
	}
	t.Fatal("typing: the buffer kept moving")
}

func r39Text(d *Document) string { return d.Buf.Snapshot().Text().String() }

// r39Until waits up to 5 s for cond, then fails with what holds.
func r39Until(t *testing.T, d *Document, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(end) {
			st, why := d.Status()
			t.Fatalf("%s: never; buffer %q, state %d %q, note %q", what, r39Text(d), st, why, d.MergeNote())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// writeAside writes the file the way most programs do: in place,
// truncating (a plain process; not through the store).
func writeAside(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A clean buffer follows the file: each change on disk is the buffer's
// text, unmodified, with a quiet note; no question.
func TestR39CleanBufferReloadsOnEveryChange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\nthree\n")
	d := r39Open(t, p)
	for _, text := range []string{"one\nTWO\nthree\n", "one\nTWO\nthree\nfour\n", "zero\none\nTWO\nthree\nfour\n"} {
		writeAside(t, p, text)
		r39Until(t, d, "the buffer holds "+text, func() bool { return r39Text(d) == text })
		r39Until(t, d, "settled", func() bool { st, _ := d.Status(); return !d.Busy() && st != SaveDiskChanged })
		if d.Modified() || d.DiskConflict() {
			t.Fatalf("after %q: modified %v, asked %v", text, d.Modified(), d.DiskConflict())
		}
	}
	if n := d.MergeNote(); !strings.Contains(n, "agent changed line") {
		t.Errorf("note %q", n)
	}
}

// Dirty buffer, the file changes in other lines: merged by itself, the
// typing stays unsaved, the note names the lines; then saved, both are on
// disk.
func TestR39DirtyBufferDifferentLinesMergeQuietly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\nthree\nfour\nfive\n")
	d := r39Open(t, p)
	r39Type(t, d, "one", "mine ")
	writeAside(t, p, "one\ntwo\nthree\nfour\nFIVE by agent\n")
	want := "mine one\ntwo\nthree\nfour\nFIVE by agent\n"
	r39Until(t, d, "merged", func() bool { return r39Text(d) == want })
	r39Until(t, d, "settled", func() bool { return !d.Busy() })
	if !d.Modified() || d.DiskConflict() {
		t.Errorf("modified %v (want true: the typing is not saved), asked %v", d.Modified(), d.DiskConflict())
	}
	if n := d.MergeNote(); !strings.Contains(n, "agent changed line 5") {
		t.Errorf("note %q", n)
	}
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != want {
		t.Errorf("saved %q", got)
	}
}

// Dirty buffer, the file changes the very line the person typed on: the
// person's text wins there, the agent's other lines come in, the note
// says both; no question.
func TestR39DirtyBufferSameLinesPersonWins(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\nthree\nfour\n")
	d := r39Open(t, p)
	r39Type(t, d, "two", "mine ")
	writeAside(t, p, "ONE\nTWO by agent\nthree\nfour\n")
	want := "ONE\nmine two\nthree\nfour\n"
	r39Until(t, d, "merged", func() bool { return r39Text(d) == want })
	r39Until(t, d, "settled", func() bool { return !d.Busy() })
	n := d.MergeNote()
	if !strings.Contains(n, "kept your edits") || !strings.Contains(n, "agent changed line 1") || d.DiskConflict() {
		t.Errorf("note %q, asked %v", n, d.DiskConflict())
	}
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != want {
		t.Errorf("saved %q", got)
	}
}

// Nothing can be merged: the file is deleted, or becomes binary. Then, and
// only then, the person is asked; the typed text stays; cmd-S answers.
func TestR39DeletedOrBinaryAsks(t *testing.T) {
	old := settleCut
	settleCut = 100 * time.Millisecond
	defer func() { settleCut = old }()
	for _, c := range []struct {
		name string
		do   func(p string)
		why  string
	}{
		{"deleted", func(p string) { os.Remove(p) }, "deleted"},
		{"binary", func(p string) { os.WriteFile(p, []byte("\x7fELF\x00\x01\x02\xff\xfe\x00rest\n"), 0o644) }, "non-text"},
		{"zeros", func(p string) { os.WriteFile(p, append([]byte("one\ntw"), make([]byte, 4096)...), 0o644) }, "non-text"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "f.txt")
			writeAside(t, p, "one\ntwo\n")
			d := r39Open(t, p)
			r39Type(t, d, "two", "mine ")
			c.do(p)
			r39Until(t, d, "asked", d.DiskConflict)
			if _, why := d.Status(); !strings.Contains(why, c.why) {
				t.Errorf("reason %q", why)
			}
			if got := r39Text(d); got != "one\nmine two\n" {
				t.Errorf("buffer %q", got)
			}
			d.Save(false)
			d.WaitSave()
			if got := readFile(t, p); got != "one\nmine two\n" {
				t.Errorf("cmd-S after the question wrote %q", got)
			}
			if st, why := d.Status(); st != SaveSaved {
				t.Errorf("state %d %q", st, why)
			}
		})
	}
}

// A writer that truncates, writes part, pauses and goes on (also one that
// makes the file longer before it fills it): a clean buffer ends with the
// final content, and never holds zero bytes on the way.
func TestR39WriterPausesMidWriteCleanBufferEndsWithTheFile(t *testing.T) {
	old := settleCut
	settleCut = 300 * time.Millisecond
	defer func() { settleCut = old }()
	var full strings.Builder
	for i := range 200 {
		full.WriteString(strings.Repeat("x", i%40) + " line of the agent's file\n")
	}
	final := full.String()
	for _, c := range []struct {
		name  string
		write func(f *os.File)
	}{
		{"truncate, half, pause, rest", func(f *os.File) {
			f.Truncate(0)
			f.WriteAt([]byte(final[:len(final)/2]), 0)
			time.Sleep(150 * time.Millisecond)
			f.WriteAt([]byte(final[len(final)/2:]), int64(len(final)/2))
		}},
		{"longer first, then filled", func(f *os.File) {
			f.Truncate(int64(len(final)))
			time.Sleep(150 * time.Millisecond)
			f.WriteAt([]byte(final[:len(final)/3]), 0)
			time.Sleep(150 * time.Millisecond)
			f.WriteAt([]byte(final[len(final)/3:]), int64(len(final)/3))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "f.txt")
			writeAside(t, p, "old\ntext\n")
			d := r39Open(t, p)
			var junk atomic.Value
			stop := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(1)
			go func() { // what the person sees, all along
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					if s := r39Text(d); strings.ContainsRune(s, 0) {
						junk.Store(s)
					}
					time.Sleep(time.Millisecond)
				}
			}()
			f, err := os.OpenFile(p, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			c.write(f)
			f.Close()
			r39Until(t, d, "the final file", func() bool { return r39Text(d) == final && !d.Busy() })
			close(stop)
			wg.Wait()
			if s, ok := junk.Load().(string); ok {
				t.Errorf("the buffer held zero bytes on the way: %q…", s[:min(len(s), 60)])
			}
			if d.Modified() || d.DiskConflict() {
				t.Errorf("modified %v asked %v", d.Modified(), d.DiskConflict())
			}
		})
	}
}

// R39 (1): cmd-S while another process is in the middle of writing the
// file (it has written its first part and pauses before the rest): the
// person's bytes are on disk afterwards, whole. The writer's next write
// goes where it goes (its bytes before the save are lost: accepted).
func TestR39SaveDuringAnAgentWriteWritesThePersonsText(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\n")
	d := r39Open(t, p)
	r39Type(t, d, "one", "mine ")
	cmd := exec.Command("/bin/sh", "-c", `printf 'agent part 1\n' > "$1"; sleep 1; printf 'agent part 2\n' >> "$1"`, "sh", p)
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill() // ours, by its handle
		cmd.Wait()
	})
	r39Until(t, d, "the writer started", func() bool { return readFile(t, p) == "agent part 1\n" })
	start := time.Now()
	d.Save(false)
	d.WaitSave()
	r39Until(t, d, "settled", func() bool { return !d.Busy() })
	got, took := readFile(t, p), time.Since(start)
	if took > 800*time.Millisecond {
		t.Skipf("the save took %v: the writer may have gone on", took)
	}
	if got != "mine one\ntwo\n" {
		st, why := d.Status()
		t.Errorf("after cmd-S during the write the file holds %q (state %d %q, buffer %q)", got, st, why, r39Text(d))
	}
	if r39Text(d) != "mine one\ntwo\n" {
		t.Errorf("buffer %q", r39Text(d))
	}
}

// R39 (1), deterministic: the save finds the file changed under it (not
// brought in yet) and writes the person's text over it, saying so.
func TestR39SaveOverAChangeNotBroughtIn(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\n")
	d, err := OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r39Type(t, d, "one", "mine ")
	writeAside(t, p, "theirs\n") // no look yet
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "mine one\n" {
		t.Errorf("file %q", got)
	}
	if st, _ := d.Status(); st != SaveSaved || !strings.Contains(d.SavedNote(), "overwrote unmerged disk changes") || d.Modified() {
		t.Errorf("state %d note %q modified %v", st, d.SavedNote(), d.Modified())
	}
}

// R43: a killed save is not recovered. What it left beside the file (its
// complete text, a torn write ending in zeros, a name of an earlier
// version) is deleted when the file is opened, and the buffer is the
// file's text, unmodified, with nothing said. Another file's leftover
// stays.
func TestR43KilledSaveLeftoversAreDeletedAtOpen(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	writeAside(t, p, "old\n")
	l := filestore.Local{Poll: time.Hour}
	_, id, _ := l.Read(context.Background(), p)
	e, _ := id.Expect()
	newText := []byte("the text of the killed save\n")
	nk, nh := sha256.Sum256([]byte("f.txt")), sha256.Sum256(newText)
	ok := sha256.Sum256([]byte("g.txt"))
	left := map[string][]byte{
		fmt.Sprintf(".dtsave-%x-%x-%x-%08x-w", nk[:8], e.Hash[:16], nh[:16], 7): newText, // an earlier version's name
		fmt.Sprintf(".dtsave-%x-%08x", nk[:8], 8):                               append(newText[:9:9], make([]byte, 4096)...),
		fmt.Sprintf(".dtsave-%x-%08x", nk[:8], 9):                               newText,
	}
	other := fmt.Sprintf(".dtsave-%x-%08x", ok[:8], 1)
	left[other] = []byte("g's\n")
	for n, b := range left {
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := OpenDocument(context.Background(), l, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got := r39Text(d); got != "old\n" || d.Modified() || d.MergeNote() != "" {
		t.Errorf("buffer %q modified %v note %q, want the file's text and nothing said", got, d.Modified(), d.MergeNote())
	}
	es, _ := os.ReadDir(dir)
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	if len(names) != 2 || names[0] != other || names[1] != "f.txt" {
		t.Errorf("left beside the file: %v, want only %s and f.txt", names, other)
	}
}
