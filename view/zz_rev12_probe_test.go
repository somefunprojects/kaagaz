package view

// Review 12 (cheap round, R42 ladder) of save-fix11: probes.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// rev12Disk is a disk whose Replace is slow, and fails from the n-th call.
type rev12Disk struct {
	filestore.Local
	delay  time.Duration
	failAt int32
	calls  atomic.Int32
	block  chan struct{} // non-nil: Replace waits for it
}

func (s *rev12Disk) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, b []byte, opt filestore.Options) (filestore.Result, error) {
	n := s.calls.Add(1)
	time.Sleep(s.delay)
	if s.block != nil {
		<-s.block
	}
	if s.failAt > 0 && n >= s.failAt {
		return filestore.Result{}, errors.New("disk full")
	}
	return s.Local.Replace(ctx, name, expect, h, b, opt)
}

func rev12Open(t *testing.T, s filestore.Store, path string) *Document {
	t.Helper()
	d, err := OpenDocument(context.Background(), s, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Close while a queued save waits on a slow disk that then fails: does Close
// return, and does Status say the save failed?
func TestZZRev12CloseWithQueuedSaveOnFailingDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "one\ntwo\n")
	s := &rev12Disk{Local: filestore.Local{Poll: 10 * time.Millisecond}, delay: 200 * time.Millisecond, failAt: 2}
	d := rev12Open(t, s, path)
	r39Type(t, d, "one", "A ")
	d.Save(false)
	r39Type(t, d, "two", "B ")
	if !d.Save(false) {
		t.Fatal("second cmd-S refused")
	}
	done := make(chan struct{})
	go func() { d.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hangs on a slow, failing disk")
	}
	st, why := d.Status()
	if st != SaveFailed || why == "" {
		t.Errorf("the queued save failed but Status says %d %q", st, why)
	}
	if !d.Modified() {
		t.Errorf("B is on no disk, yet the document is not modified")
	}
}

// A storm of cmd-S, each while the last is in flight, ends with the last
// text on disk and nothing in flight.
func TestZZRev12SaveStorm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "x\n")
	s := &rev12Disk{Local: filestore.Local{Poll: 10 * time.Millisecond}, delay: 2 * time.Millisecond}
	d := rev12Open(t, s, path)
	for i := range 300 {
		r39Type(t, d, "x", string(rune('a'+i%26)))
		d.Save(i%3 == 0)
	}
	d.Close()
	got, _ := os.ReadFile(path)
	if string(got) != r39Text(d) {
		t.Errorf("after the storm and Close the file is not the buffer:\nfile %q\nbuf  %q", got, r39Text(d))
	}
	if d.Modified() {
		t.Errorf("modified after the storm")
	}
	t.Logf("%d writes for 300 cmd-S", s.calls.Load())
}

// The person types on line 4; an agent changes line 5 only. The agent's
// line is brought in. The note then says the person's text was kept over
// the agent's change at line 5 too: line 5 holds the agent's text.
func TestZZRev12KeptNoteNamesTheAgentsOwnLine(t *testing.T) {
	sfSettle(t, 5*time.Millisecond, 2*time.Second)
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "l1\nl2\nl3\nl4\nl5\nl6\n")
	d := r39Open(t, path)
	r39Type(t, d, "l4", "MINE ")
	writeAside(t, path, "l1\nl2\nl3\nl4\nl5 agent\nl6\n")
	r39Until(t, d, "the change comes in", func() bool { return strings.Contains(r39Text(d), "l5 agent") })
	if got := r39Text(d); got != "l1\nl2\nl3\nMINE l4\nl5 agent\nl6\n" {
		t.Fatalf("buffer %q", got)
	}
	note := d.MergeNote()
	if strings.Contains(note, "kept") && (strings.Contains(note, "4-5") || strings.Contains(note, "lines 5")) {
		t.Errorf("line 5 is the agent's text, brought in; the note says the person's text was kept over the agent's change there: %q", note)
	}
}

// A cmd-S fails (disk full); the person undoes back to the file's text.
// DECISIONS item 6 and Document.failed: "kept until one is done or the text
// is the file's again". Nothing is unsaved, yet Status still says failed.
func TestZZRev12FailedStaysAfterUndoToTheFilesText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "one\n")
	s := &rev12Disk{Local: filestore.Local{Poll: 10 * time.Millisecond}, failAt: 1}
	d := rev12Open(t, s, path)
	defer d.Close()
	r39Type(t, d, "one", "A ")
	d.Save(false)
	d.WaitSave()
	if st, _ := d.Status(); st != SaveFailed {
		t.Fatalf("the save did not fail: %d", st)
	}
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatal(err)
	}
	if r39Text(d) != "one\n" || d.Modified() {
		t.Fatalf("undo: %q modified %v", r39Text(d), d.Modified())
	}
	if st, why := d.Status(); st == SaveFailed {
		t.Errorf("the text is the file's again and nothing is unsaved, but Status says failed: %q", why)
	}
}

// Probe (not a finding by itself): Close while a queued save waits behind a
// write the disk never finishes.
func TestZZRev12ProbeCloseOnAHungDisk(t *testing.T) {
	if os.Getenv("REV12_HANG") == "" {
		t.Skip("probe; REV12_HANG=1 runs it")
	}
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "one\n")
	s := &rev12Disk{Local: filestore.Local{Poll: 10 * time.Millisecond}, block: make(chan struct{})}
	d := rev12Open(t, s, path)
	r39Type(t, d, "one", "A ")
	d.Save(false)
	d.Save(false)
	done := make(chan struct{})
	go func() { d.Close(); close(done) }()
	select {
	case <-done:
		t.Log("Close returned")
	case <-time.After(2 * time.Second):
		st, why := d.Status()
		t.Logf("Close still waiting after 2s; status %d %q", st, why)
	}
	close(s.block)
	<-done
}
