package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Helpers of the rv/fable-save-merge review tests (files 2 to 4). The store
// is the real one with its poll far away: every look and merge is asked for
// by the test, in the order it names.

func fabOpen(t *testing.T, path string, opts buffer.Options) *Document {
	t.Helper()
	d, err := OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, path, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func fabWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fabDisk(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fabText(d *Document) string { return d.Buf.Snapshot().Text().String() }

// fabType is the person typing text before the first occurrence of before.
func fabType(t *testing.T, d *Document, before, text string) {
	t.Helper()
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
	if err != nil || res.Stale || len(res.Conflicts) != 0 {
		t.Fatalf("typing: %v %+v", err, res)
	}
}

// Finding 2 (R39 (1) and (3)): cmd-S in a tab with nothing unsaved writes
// the old text over an agent's write the editor has already seen.
//
// The tab is clean. An agent rewrites the file; its new text has no line
// break at the end (most agents' whole-file writes), so the merge holds it
// back as "File appears truncated on disk — waiting for write to finish…"
// for settleCut, 2 s. Inside that wait the person presses cmd-S out of
// habit. Nothing of theirs is unsaved, yet the save replaces the agent's
// file with the text the tab still shows: the agent's write is gone from
// the disk and was never in the buffer. R39 (3) says a clean buffer
// reloads; R39 (1) accepts displaced bytes for the person's text, and here
// there is none to protect. view/DECISIONS.md lists "a save over a change
// not yet brought in" as a doubt; it does not say a clean tab does it.
func TestZZFabSaveMerge2CleanTabSaveWritesOldTextOverTheAgentsWrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	old := "one\ntwo\nthree\nfour\n"
	fabWrite(t, p, old)
	d := fabOpen(t, p, buffer.Options{})

	agent := "one\ntwo\nthree\nfour\nfive by the agent" // no final line break
	fabWrite(t, p, agent)
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: the merge did not start")
	}
	d.WaitSave()
	if n := d.MergeNote(); !strings.Contains(n, "waiting") {
		t.Fatalf("premise: the merge is not waiting on the agent's write: note %q, buffer %q", n, fabText(d))
	}
	if d.Modified() || fabText(d) != old {
		t.Fatalf("premise: the tab is not clean on the old text: modified %v, buffer %q", d.Modified(), fabText(d))
	}

	d.Save(false) // cmd-S, nothing unsaved
	d.WaitSave()

	if got := fabDisk(t, p); got != agent {
		st, why := d.Status()
		t.Errorf("cmd-S in a tab with nothing unsaved replaced the agent's write with the old text:\n disk  %q\n agent %q\n tab: state %d %q, saved note %q, modified %v",
			got, agent, st, why, d.SavedNote(), d.Modified())
	}
}
