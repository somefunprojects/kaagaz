package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SERIOUS: Round 2's two cases (exclude edit and git add -f) still fail when
// the ignored folder already existed at load time (the normal case for build/,
// gen/, vendor/), because ignoredAtLoad(rv.load.ChangeSet.Ignored, top) drops
// every CheckDisk under that folder with 0 looks even after git's rules or
// index change and git now lists the file as changed.
func TestZZRev3F2iIgnoredAtLoadExcludeEditNotMarked(t *testing.T) {
	r := unaccOpen(t, map[string]string{
		".git/info/exclude": "gen/\n",
		"gen/old.txt":       "existed at load\n",
	})
	w := r.l.W
	if err := os.WriteFile(filepath.Join(r.root, ".git/info/exclude"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk(filepath.Join(r.root, ".git/info/exclude"))
	uiMBWrite(t, r.root, "gen/b.txt", "by the agent\n")
	w.CheckDisk(filepath.Join(r.root, "gen/b.txt"))
	r.rest(2 * time.Second)
	if unaccMovedNow(t, r) == "" {
		t.Fatal("premise: git's list finds no change after exclude edit")
	}
	if !strings.Contains(r.cov(), "changed since loaded") {
		t.Fatalf("exclude edit + new file under folder ignored at load left review %q", r.cov())
	}
}

func TestZZRev3F2iIgnoredAtLoadForceAddNotMarked(t *testing.T) {
	r := unaccOpen(t, map[string]string{
		".gitignore":     "vendor/\n",
		"vendor/old.txt": "existed at load\n",
	})
	w := r.l.W
	uiMBWrite(t, r.root, "vendor/lib.txt", "v1\n")
	uiMBGit(t, r.root, "add", "-f", "vendor/lib.txt")
	w.CheckDisk(filepath.Join(r.root, ".git/index"))
	uiMBWrite(t, r.root, "vendor/lib.txt", "v2, by the agent\n")
	w.CheckDisk(filepath.Join(r.root, "vendor/lib.txt"))
	r.rest(2 * time.Second)
	if unaccMovedNow(t, r) == "" {
		t.Skip("git's list finds no change for force-added file: no premise")
	}
	if !strings.Contains(r.cov(), "changed since loaded") {
		t.Fatalf("force-added file under folder ignored at load left review %q", r.cov())
	}
}
