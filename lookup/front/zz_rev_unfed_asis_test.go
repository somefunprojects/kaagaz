package front

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// Guards that Handle.DefinitionAsIs preserves Unfed and UnfedDirs on the same snapshot as Handle.Definition.
func TestZZRevUnfedAsIs(t *testing.T) {
	cases := []struct {
		name      string
		setup     func(t *testing.T) string
		wantUnfed int
		wantDirs  int
	}{
		{
			name: "gitignored",
			setup: func(t *testing.T) string {
				root := newRepo(t)
				write(t, filepath.Join(root, ".gitignore"), "gen/\nz.go\n")
				write(t, filepath.Join(root, "gen", "x.go"), "package gen\n")
				write(t, filepath.Join(root, "z.go"), "package a\n")
				write(t, filepath.Join(root, "testdata", "t.go"), "package t\n")
				return root
			},
			wantUnfed: 1,
			wantDirs:  0,
		},
		{
			name: "too_large",
			setup: func(t *testing.T) string {
				root := newRepo(t)
				big := filepath.Join(root, "big.go")
				write(t, big, "package a\n")
				if err := os.Truncate(big, workspace.MaxFile+1); err != nil {
					t.Fatal(err)
				}
				return root
			},
			wantUnfed: 1,
			wantDirs:  0,
		},
		{
			name: "collapsed_dir",
			setup: func(t *testing.T) string {
				home := t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
				t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
				root := realTemp(t)
				if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
					t.Fatalf("git init: %v %s", err, out)
				}
				write(t, filepath.Join(root, "go.mod"), "module example.com/a\n\ngo 1.21\n")
				write(t, filepath.Join(root, "a.go"), srcA)
				for i := range 2001 {
					write(t, filepath.Join(root, "gen", fmt.Sprintf("d%d", i/500), fmt.Sprintf("f%d.go", i)), "package gen\n")
				}
				return root
			},
			wantUnfed: 0,
			wantDirs:  1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fk := newFake(t)
			root := tc.setup(t)
			fk.set("def.json", defJSON(root, 2, 5))
			fr := newHooked(t, fk.options())
			h := fr.Handle(root, ModeGopls, nil)
			snap := snapOf(t, filepath.Join(root, "a.go"))
			ctx := context.Background()

			// Send twice so any file marked by the load's sweep is flushed before as-is.
			var sent lookup.Answer
			for range 2 {
				var err error
				sent, err = h.Definition(ctx, atCall(root), snap)
				if err != nil {
					t.Fatalf("Definition: %v", err)
				}
			}
			if sent.Unfed != tc.wantUnfed || sent.UnfedDirs != tc.wantDirs {
				t.Fatalf("premise: Definition gave Unfed=%d UnfedDirs=%d, want %d, %d",
					sent.Unfed, sent.UnfedDirs, tc.wantUnfed, tc.wantDirs)
			}

			watchedBefore := len(fk.methods(watched))
			got, err := h.DefinitionAsIs(ctx, atCall(root), snap)
			if err != nil {
				t.Fatalf("DefinitionAsIs: %v", err)
			}
			if n := len(fk.methods(watched)); n != watchedBefore {
				t.Fatalf("DefinitionAsIs sent didChangeWatchedFiles (%d -> %d)", watchedBefore, n)
			}
			if got.Unfed != sent.Unfed || got.UnfedDirs != sent.UnfedDirs {
				t.Fatalf("DefinitionAsIs gave Unfed=%d UnfedDirs=%d, want same as Definition (%d, %d)",
					got.Unfed, got.UnfedDirs, sent.Unfed, sent.UnfedDirs)
			}
		})
	}
}

// Guards that LookupFast's first (as-is) leg carries NoteUnfed in Result.Notes via Handle.DefinitionAsIs.
func TestZZRevLookupFastAsIsUnfedNote(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	write(t, filepath.Join(root, ".gitignore"), "z.go\n")
	write(t, filepath.Join(root, "z.go"), "package a\n")
	fk.set("def.json", defJSON(root, 2, 5))

	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	fr := newHooked(t, fk.options())
	h := fr.Handle(ws.ID().Root, ModeGopls, nil)
	svc := lookup.New(ws, h).(lookup.Fast)

	req := lookup.Request{
		Kind:   lookup.KindDef,
		Pos:    &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Name:   "Hello",
		Budget: 10 * time.Second,
	}
	ctx := context.Background()
	var sentRes *lookup.Result
	for range 2 {
		var err error
		sentRes, err = svc.Lookup(ctx, req)
		if err != nil {
			t.Fatalf("Lookup: %v", err)
		}
	}
	wantNote := fmt.Sprintf("%s (1 here)", lookup.NoteUnfed)
	if !slices.Contains(sentRes.Notes, wantNote) {
		t.Fatalf("premise: Lookup missing unfed note %q: notes=%q", wantNote, sentRes.Notes)
	}

	watchedBefore := len(fk.methods(watched))
	res, confirm, err := svc.LookupFast(ctx, req)
	if err != nil {
		t.Fatalf("LookupFast: %v", err)
	}
	if confirm == nil {
		t.Fatalf("LookupFast did not take the as-is first leg (confirm == nil): fallback=%q notes=%q", res.Fallback, res.Notes)
	}
	if n := len(fk.methods(watched)); n != watchedBefore {
		t.Fatalf("LookupFast first leg sent didChangeWatchedFiles (%d -> %d)", watchedBefore, n)
	}
	if !slices.Contains(res.Notes, wantNote) {
		t.Fatalf("LookupFast first (as-is) leg missing unfed note %q: notes=%q", wantNote, res.Notes)
	}
}
