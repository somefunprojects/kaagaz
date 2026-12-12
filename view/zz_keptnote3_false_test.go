package view

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review round 3 (rv/keptnote-r3): false "overwrote agent change at lines N"
// warnings when 100% of the agent's changes survive in the saved file.

func kn3Settle(t *testing.T, d time.Duration) {
	t.Helper()
	old := settleRead
	settleRead = d
	t.Cleanup(func() { settleRead = old })
}

func kn3Write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func kn3Open(t *testing.T, store filestore.Store, path string) *Document {
	t.Helper()
	d, err := OpenDocument(context.Background(), store, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func kn3ReplaceText(t *testing.T, d *Document, oldStr, newStr string) {
	t.Helper()
	snap := d.Buf.Snapshot()
	txt := snap.Text().String()
	i := strings.Index(txt, oldStr)
	if i < 0 {
		t.Fatalf("premise: %q not found in buffer", oldStr)
	}
	cs, err := change.New(len(txt), change.Replace{Start: i, End: i + len(oldStr), Text: newStr})
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew})
	if err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("apply: %v %v", err, res.Conflicts)
	}
}

func kn3Disk(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func kn3MakeLines(n int) []string {
	out := make([]string, n)
	for i := range n {
		out[i] = fmt.Sprintf("line %04d\n", i+1)
	}
	return out
}

// BIG (daily): in a 2050-line file (just past sqrt(merge3.maxCells)), the
// person edits line 1 while the agent edits line 1000. MergeDisk cleanly brings
// in the agent's line 1000 (no conflict, no "kept" note). Before saving, the
// person also edits line 2050. When the person saves, 100% of the agent's
// change is intact on disk, yet SavedNote and the strip falsely warn
// "overwrote agent change at lines 1-2050".
func TestZZKeptnote3CleanMergeInLargeFileClaimsNoAgentOverwrite(t *testing.T) {
	kn3Settle(t, 5*time.Millisecond)
	const n = 2050
	baseL := kn3MakeLines(n)
	p := filepath.Join(t.TempDir(), "big.go")
	kn3Write(t, p, strings.Join(baseL, ""))
	d := kn3Open(t, filestore.Local{Poll: time.Hour}, p)

	kn3ReplaceText(t, d, "line 0001\n", "line 0001 by person\n")

	agentL := append([]string(nil), baseL...)
	agentL[999] = "line 1000 by agent\n"
	kn3Write(t, p, strings.Join(agentL, ""))

	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: merge did not start")
	}
	d.WaitSave()
	if !strings.Contains(d.Buf.Snapshot().Text().String(), "line 1000 by agent\n") {
		t.Fatal("premise: merge did not bring in the agent's line 1000")
	}
	if n := d.MergeNote(); strings.Contains(n, "kept") {
		t.Fatalf("premise: clean merge claimed kept: %q", n)
	}

	// Person edits the last line before saving; agent's line 1000 stays untouched.
	kn3ReplaceText(t, d, "line 2050\n", "line 2050 by person\n")

	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()

	disk := kn3Disk(t, p)
	if !strings.Contains(disk, "line 1000 by agent\n") {
		t.Fatal("premise: saved disk does not hold the agent's line 1000")
	}
	if note := d.SavedNote(); strings.Contains(note, "overwrote agent change") {
		ed := NewEditor(d, port.FontSpec{Family: "Mono", Size: 14})
		strip, warn := ed.notes()
		t.Errorf("clean merge in %d-line file falsely claimed agent overwrite: SavedNote %q, strip %q (warn %v)", n, note, strip, warn)
	}
}

// BIG (daily): reverse direction of the maxCells false note. In a 2050-line
// file, the person edits line 1000 while the agent edits line 1 and line 2050.
// merge3.Keep's lineByLine cleanly merges both agent edits into the buffer.
// When the person saves, both agent lines are 100% intact on disk, yet
// SavedNote falsely warns "overwrote agent change at lines 1000".
func TestZZKeptnote3AgentEditsBothEndsOfLargeFileClaimsNoOverwrite(t *testing.T) {
	kn3Settle(t, 5*time.Millisecond)
	const n = 2050
	baseL := kn3MakeLines(n)
	p := filepath.Join(t.TempDir(), "big2.go")
	kn3Write(t, p, strings.Join(baseL, ""))
	d := kn3Open(t, filestore.Local{Poll: time.Hour}, p)

	kn3ReplaceText(t, d, "line 1000\n", "line 1000 by person\n")

	agentL := append([]string(nil), baseL...)
	agentL[0] = "line 0001 by agent\n"
	agentL[n-1] = "line 2050 by agent\n"
	kn3Write(t, p, strings.Join(agentL, ""))

	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: merge did not start")
	}
	d.WaitSave()
	buf := d.Buf.Snapshot().Text().String()
	if !strings.Contains(buf, "line 0001 by agent\n") || !strings.Contains(buf, "line 2050 by agent\n") {
		t.Fatal("premise: merge did not bring in both agent edits")
	}

	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()

	disk := kn3Disk(t, p)
	if !strings.Contains(disk, "line 0001 by agent\n") || !strings.Contains(disk, "line 2050 by agent\n") {
		t.Fatal("premise: saved disk does not hold both agent edits")
	}
	if note := d.SavedNote(); strings.Contains(note, "overwrote agent change") {
		t.Errorf("clean merge with agent edits at both ends of %d-line file falsely claimed agent overwrite: SavedNote %q", n, note)
	}
}

// kn3DoubtStore defers the first Replace call (returning ErrUnknownOutcome
// without writing yet) so the test can land it later.
type kn3DoubtStore struct {
	filestore.Local
	mu       sync.Mutex
	deferOne bool
	deferred []byte
}

func (s *kn3DoubtStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	if s.deferOne {
		s.deferOne = false
		s.deferred = append([]byte(nil), content...)
		s.mu.Unlock()
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	s.mu.Unlock()
	return s.Local.Replace(ctx, name, expect, h, content, opt)
}

// BIG (rare): after a deferred in-doubt save of rev 1 lands while savedRev was
// already advanced to rev 2 (so MarkSaved(rev1) fails and savedAt falls back to
// ext.base without moving savedRev), an agent edits only line 4 and the merge
// brings line 4 in cleanly. Saving then preserves 100% of the agent's line 4,
// yet overKeptLocked compares against stale savedRev (rev 2) and falsely warns
// "overwrote agent change at lines 2".
func TestZZKeptnote3StaleSavedRevAfterLateDoubtClaimsNoAgentOverwrite(t *testing.T) {
	kn3Settle(t, 5*time.Millisecond)
	p := filepath.Join(t.TempDir(), "doubt.txt")
	kn3Write(t, p, "one\ntwo\nthree\nfour\n")
	st := &kn3DoubtStore{Local: filestore.Local{Poll: time.Hour}, deferOne: true}
	d := kn3Open(t, st, p)

	// Rev 1: person edits line 2 to v1, saves -> in doubt (deferred).
	kn3ReplaceText(t, d, "two\n", "v1\n")
	if !d.Save(false) {
		t.Fatal("premise: first save did not start")
	}
	d.WaitSave()
	if !d.InDoubt() {
		t.Fatal("premise: save is not in doubt")
	}

	// Rev 2: person edits line 2 to v2; disk matches v2 externally -> cleanAsFileLocked
	// advances Buffer.Saved and d.savedRev to rev 2.
	kn3ReplaceText(t, d, "v1\n", "v2\n")
	kn3Write(t, p, "one\nv2\nthree\nfour\n")
	d.CheckDisk()
	if d.Modified() {
		t.Fatal("premise: buffer should be clean at rev 2")
	}

	// Now the deferred save of rev 1 lands on disk; MarkSaved(rev 1) refuses to
	// move backwards, so d.savedRev stays at rev 2 while d.ext.base holds v1.
	st.mu.Lock()
	def := st.deferred
	st.mu.Unlock()
	kn3Write(t, p, string(def))
	d.CheckDisk()
	if d.InDoubt() {
		t.Fatal("premise: deferred save did not resolve doubt")
	}

	// Agent edits ONLY line 4 on disk; merge brings line 4 in cleanly.
	kn3Write(t, p, "one\nv1\nthree\nFOUR by agent\n")
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: merge did not start")
	}
	d.WaitSave()
	if got, want := d.Buf.Snapshot().Text().String(), "one\nv2\nthree\nFOUR by agent\n"; got != want {
		t.Fatalf("premise: buffer %q, want %q", got, want)
	}

	// Save writes "one\nv2\nthree\nFOUR by agent\n": agent's line 4 is 100% intact,
	// and line 2 ("v1") was the person's own earlier save, never an agent change.
	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()
	if got, want := kn3Disk(t, p), "one\nv2\nthree\nFOUR by agent\n"; got != want {
		t.Fatalf("premise: disk %q, want %q", got, want)
	}
	if note := d.SavedNote(); strings.Contains(note, "overwrote agent change") {
		t.Errorf("save after late in-doubt landing falsely claimed agent overwrite on line 2 (agent only edited line 4, which survived): SavedNote %q", note)
	}
}
