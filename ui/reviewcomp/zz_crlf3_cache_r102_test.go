package reviewcomp

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (R102, growing/repeated per-frame cost; open question (b)):
// BaseBlocks is called for every visible item on every frame. baseText keeps
// only a fixed 8-entry FIFO ring (baseIdx.ents [8]baseIdxEnt). Whenever more
// than 8 files have painted removed blocks (e.g. 12 visible items on one
// screen, or 200 files with large bases), the ring evicts every entry before
// the next frame, causing a 100% miss rate and rebuilding bytetext.New(base)
// (scanning the whole base and allocating a fresh []int line table) on every
// frame. Also fails on editor 67573d386 (same 8-entry FIFO ring).
func TestZZCRLF3BaseBlocksCacheDoesNotThrashAt200Files(t *testing.T) {
	const (
		nFiles   = 200
		nLines   = 3200 // ~80 KB per file (~16 MB total, below 20 MiB retain cap)
		lineBody = "0123456789abcdef01234567"
	)
	var tmpl strings.Builder
	tmpl.Grow(nLines * (len(lineBody) + 2))
	for i := range nLines {
		fmt.Fprintf(&tmpl, "%04d %s\n", i, lineBody)
	}
	suffix := tmpl.String()

	oldFiles := make(map[string]string, nFiles+1)
	newFiles := make(map[string]string, nFiles+1)
	for i := range nFiles {
		name := fmt.Sprintf("d/f%03d.txt", i)
		oldFiles[name] = fmt.Sprintf("file-%03d\n", i) + suffix
		newFiles[name] = "\x00gone"
	}
	oldFiles["keep.txt"], newFiles["keep.txt"] = "k\n", "k\n"

	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	src := New(&memBuffers{docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	src.Update(doc, Options{MaxFiles: 64})
	snap := src.Current()

	type target struct {
		id view.ItemID
		bs *buffer.Snapshot
	}
	targets := make([]target, 0, nFiles)
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil {
			continue
		}
		if it.Text.Doc == nil && it.Text.EnsureDoc != nil {
			it.Text.EnsureDoc()
		}
		if it.Text.Doc != nil {
			targets = append(targets, target{id: it.ID, bs: it.Text.Doc.Buf.Snapshot()})
		}
	}
	if len(targets) != nFiles {
		t.Fatalf("premise: materialized %d deleted files, want %d", len(targets), nFiles)
	}

	// Verify every file actually holds its BaseFile bytes and produces a painted block.
	for _, tg := range targets {
		blks := snap.BaseBlocks(tg.id, tg.bs)
		if len(blks) == 0 {
			t.Fatalf("premise: item %d produced no base blocks", tg.id)
		}
	}

	// Frame 2 (steady state after warm-up): BaseBlocks must hit the cache and
	// never rebuild bytetext.New(base) (~25 KB []int per file = >5 MB for 200 files).
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	t0 := time.Now()
	for _, tg := range targets {
		if blks := snap.BaseBlocks(tg.id, tg.bs); len(blks) == 0 {
			t.Fatalf("frame 2: item %d produced no base blocks", tg.id)
		}
	}
	dur := time.Since(t0)
	runtime.ReadMemStats(&m1)

	allocBytes := m1.TotalAlloc - m0.TotalAlloc
	perItem := allocBytes / uint64(len(targets))
	t.Logf("200 files (%d lines each, ~%d KB base): frame-2 BaseBlocks allocated %d bytes (%d B/item) in %v",
		nLines+1, len(suffix)/1024, allocBytes, perItem, dur)

	// Rebuilding bytetext.New on a 3201-line file allocates ~25.6 KB per item
	// (>5.1 MB for 200 items). A hit allocates only the tiny BaseBlock/RowBlock
	// headers (~1 KB/item).
	const maxPerItem = 4 << 10
	if perItem > maxPerItem {
		t.Fatalf("BaseBlocks cache thrashed on frame 2 across %d files: %d B/item (%d B total in %v), want <= %d B/item (no bytetext rebuild)",
			nFiles, perItem, allocBytes, dur, maxPerItem)
	}
}
