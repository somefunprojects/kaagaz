package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
)

// TestZZXfamR2UpdateWithDeduplicatesLargeGoCount: remoteFeed.updateWith
// deduplicates dirty[name] across symlink aliases (so "N unsaved files not
// searched" counts each real file once), but increments large without checking
// whether name was already counted. When fa.go and symlink link.go -> fa.go
// are both present as Large stubs (or under Omitted > 0), NoteUnfed counts
// fa.go twice and can claim more unfed unsaved Go files than total unsaved
// files reported by the same answer.
func TestZZXfamR2UpdateWithDeduplicatesLargeGoCount(t *testing.T) {
	zzNoGopls(t)
	repo := zzFeedRepo(t, []string{"fa"})
	if err := os.Symlink(filepath.Join(repo, "fa.go"), filepath.Join(repo, "link.go")); err != nil {
		t.Fatal(err)
	}

	s, err := New(Options{
		Root:         repo,
		WorkspaceID:  "ws-zz-r2-dup-large",
		LockDir:      t.TempDir(),
		LookupMode:   front.ModeIndex,
		PingInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dup := []remote.DirtyOverlay{
		{Path: "fa.go", Rev: 1, Large: true},
		{Path: "link.go", Rev: 1, Large: true},
	}

	t.Run("symlink_omitted", func(t *testing.T) {
		// 1 unique Go file (fa.go via fa.go & link.go) + 1 omitted = 2 total.
		r := zzSearchRaw(t, ctx, s, "Foofa", dup, true, 1)
		const wantSearched = "2 unsaved files not searched (the index reads disk)"
		if !slices.Contains(r.Notes, wantSearched) {
			t.Fatalf("baseline index count mismatch: notes=%q; want %q", r.Notes, wantSearched)
		}
		wantUnfed := fmt.Sprintf("%s (2 unsaved here)", lookup.NoteUnfed)
		if !slices.Contains(r.Notes, wantUnfed) {
			t.Errorf("symlink duplicate fa.go + link.go with Omitted=1: notes=%q; want %q (fa.go counted twice in NoteUnfed)", r.Notes, wantUnfed)
		}
	})

	t.Run("symlink_large_no_omitted", func(t *testing.T) {
		// 1 unique Go file (fa.go via fa.go & link.go), Omitted=0.
		r := zzSearchRaw(t, ctx, s, "Foofa", dup, true, 0)
		const wantSearched = "1 unsaved files not searched (the index reads disk)"
		if !slices.Contains(r.Notes, wantSearched) {
			t.Fatalf("baseline index count mismatch: notes=%q; want %q", r.Notes, wantSearched)
		}
		wantUnfed := fmt.Sprintf("%s (1 unsaved here)", lookup.NoteUnfed)
		if !slices.Contains(r.Notes, wantUnfed) {
			t.Errorf("symlink duplicate fa.go + link.go with Omitted=0: notes=%q; want %q (fa.go counted twice in NoteUnfed)", r.Notes, wantUnfed)
		}
	})
}
