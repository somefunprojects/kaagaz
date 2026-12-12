package lookup_test

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// BIG (R64): byName answers from ws.Last() without checking whether the hit's
// file still matches Last on disk (unlike finish.go's onDisk check). When b.go
// changed or was deleted on disk since the last walk (e.g. from quick open,
// search, or before gopls idle-dropped) while a.go stayed unchanged,
// LookupFast returns a hit stamped with b.go's stale pre-edit hash (or a
// deleted file), which ui refuses as "not shown: changed" and drops confirm.
func TestZZByNameReviewStaleTargetFileOnDisk(t *testing.T) {
	t.Run("target file edited on disk", func(t *testing.T) {
		g, fast, ws := bnRepo(t, &NotAsIs{Why: "gopls not running"})
		if _, err := ws.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		// b.go moves Two from line 3 to line 6 on disk; a.go is untouched.
		newB := "package p\n\n\n\n\nvar Two = 1\n"
		put(t, ws, "b.go", newB)
		wantHash := workspace.Blob(sha256.Sum256([]byte(newB)))
		g.set("b.go:6:5", nil)
		close(g.ready)

		res, _, err := fast.LookupFast(context.Background(), bnAt(3, 9, "Two"))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Hits) == 0 {
			t.Fatalf("no hits returned: %+v", res)
		}
		if h := res.Hits[0]; h.Path == "b.go" && h.Disk != wantHash {
			t.Fatalf("R64 violation: LookupFast returned stale b.go:%d with old Disk hash (got line %d, want line 6 matching current disk bytes)", h.Line, h.Line)
		}
	})

	t.Run("target file deleted and moved on disk", func(t *testing.T) {
		g, fast, ws := bnRepo(t, &NotAsIs{Why: "gopls not running"})
		if _, err := ws.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		// b.go is deleted and Two moves to moved.go; a.go is untouched.
		if err := os.Remove(filepath.Join(ws.ID().Root, "b.go")); err != nil {
			t.Fatal(err)
		}
		put(t, ws, "moved.go", "package p\n\nvar Two = 1\n")
		g.set("moved.go:3:5", nil)
		close(g.ready)

		res, _, err := fast.LookupFast(context.Background(), bnAt(3, 9, "Two"))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Hits) == 0 || res.Hits[0].Path == "b.go" {
			t.Fatalf("LookupFast returned deleted file b.go from stale Last: %+v", res.Hits)
		}
	})
}

// SMALL: Editing and saving a.go on disk while gopls is not running (after a
// previous walk established ws.Last(), e.g. quick open, search, or idle drop)
// causes LookupFast to take the !last.Unchanged(at.Path) walk-first branch and
// block waiting for gopls instead of refreshing and answering by name at once.
func TestZZByNameReviewSavedAskFileWhileGoplsNotRunning(t *testing.T) {
	g, fast, ws := bnRepo(t, &NotAsIs{Why: "gopls not running"})
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	// User edits and saves a.go (no unsaved buffers); Two is now on line 4.
	put(t, ws, "a.go", "package p\n\n// saved edit\nvar _ = Two\n")
	// gopls is not running and takes a long time to load (g.ready stays open).
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	res, conf, err := fast.LookupFast(ctx, bnAt(4, 9, "Two"))
	if err != nil {
		t.Fatalf("saved asked file while gopls not running blocked/failed instead of answering by name: %v", err)
	}
	if conf == nil || res.Layer != index.LayerIndex || res.Fallback != NoteByName || places(res) != "b.go:3:5" || g.asked() != 0 {
		t.Fatalf("wanted immediate by-name answer with confirm, got confirm=%v layer=%q fallback=%q hits=%q asked=%d", conf != nil, res.Layer, res.Fallback, places(res), g.asked())
	}
}
