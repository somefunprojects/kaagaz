package front

// Round-4 review passing guard tests for hover hash send (25fd34b12) in
// lookup/front:
//   - Question 2 windows between HoverReady() == "" and HoverSend (StopNow,
//     crash, start under way, restart/second load, ModeIndex, Release, folder
//     dropped while gopls stays alive on another worktree): 0 starts, 0 sends,
//     0 hovers, never joins a start or load.
//   - Question 1 two editors on one worktree with stale snapshot and disk
//     reverted to older bytes: asSent catches f.sent != ws2.Last, leg 2 sends
//     the reverted bytes and answers cleanly.
//   - Question 5 unwalked/gitignored/symlink files: 0 walks on never-walked
//     gitignored or symlink-replaced files; 1 walk total (0 on subsequent
//     rests) when a walked file is later gitignored and edited.

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZRev4HoverWindowBetweenReadyAndSendNeverStartsOrLoads guards every
// state transition that can land after HoverReady() == "" and Refresh() have
// already run, right before HoverSend acquires gopls (using Front.onRouted):
// StopNow, crash, start under way, restart before folder load, ModeIndex, and
// Release. None may start gopls, join a start, add a folder, or send.
func TestZZRev4HoverWindowBetweenReadyAndSendNeverStartsOrLoads(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(t *testing.T, r *sendRig, cleanup *func())
		wantWhy   string
		wantStart int // delta in starts caused by mutate itself (not by hover)
	}{
		{
			name: "StopNow",
			mutate: func(t *testing.T, r *sendRig, _ *func()) {
				r.h.StopNow()
				eventually(t, "stopped", func() bool { return alive(r.fk) == 0 })
			},
			wantWhy: "gopls stopped",
		},
		{
			name: "crash",
			mutate: func(t *testing.T, r *sendRig, _ *func()) {
				var f *folder
				withLock(&r.fr.mu, func() { f = r.fr.folders[r.root] })
				r.fr.stopRepo(f.r, nil, StatusFailed, nil)
				eventually(t, "crashed gone", func() bool { return alive(r.fk) == 0 })
			},
			wantWhy: "gopls not running",
		},
		{
			name: "start_under_way",
			mutate: func(t *testing.T, r *sendRig, cleanup *func()) {
				var f *folder
				withLock(&r.fr.mu, func() { f = r.fr.folders[r.root] })
				r.fr.stopRepo(f.r, nil, StatusFailed, nil)
				eventually(t, "old gone", func() bool { return alive(r.fk) == 0 })
				// Start a new gopls via a second handle and hold it in initialize.
				r.fk.set("holdinit", "")
				h2 := r.fr.Handle(r.root, ModeGopls, nil)
				ws2, err := workspace.Open(context.Background(), r.root)
				if err != nil {
					t.Fatal(err)
				}
				svc2 := lookup.New(ws2, h2)
				done := make(chan struct{})
				go func() {
					defer close(done)
					_, _ = svc2.Lookup(context.Background(), lookup.Request{
						Kind: lookup.KindDef,
						Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
					})
				}()
				waitFake(t, r.fk, "initialize", 2)
				*cleanup = func() {
					r.fk.unset("holdinit")
					<-done
				}
			},
			wantWhy:   "gopls not running",
			wantStart: 1,
		},
		{
			name: "second_load_in_flight",
			mutate: func(t *testing.T, r *sendRig, cleanup *func()) {
				var f *folder
				withLock(&r.fr.mu, func() { f = r.fr.folders[r.root] })
				r.fr.stopRepo(f.r, nil, StatusFailed, nil)
				eventually(t, "old gone", func() bool { return alive(r.fk) == 0 })
				r.fk.set("hold", "")
				h2 := r.fr.Handle(r.root, ModeGopls, nil)
				ws2, err := workspace.Open(context.Background(), r.root)
				if err != nil {
					t.Fatal(err)
				}
				svc2 := lookup.New(ws2, h2)
				done := make(chan struct{})
				go func() {
					defer close(done)
					_, _ = svc2.Lookup(context.Background(), lookup.Request{
						Kind: lookup.KindDef,
						Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
					})
				}()
				waitStatus(t, h2, StatusLoading)
				*cleanup = func() {
					r.fk.unset("hold")
					<-done
				}
			},
			wantWhy:   "gopls loading",
			wantStart: 1,
		},
		{
			name: "mode_index",
			mutate: func(t *testing.T, r *sendRig, _ *func()) {
				r.h.SetMode(ModeIndex)
			},
			wantWhy: lookup.ErrIndexOnly.Error(),
		},
		{
			name: "released",
			mutate: func(t *testing.T, r *sendRig, _ *func()) {
				r.h.Release()
			},
			wantWhy: lookup.ErrOff.Error(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newSendRig(t)
			r.edit(t, 0)
			seenA := r.seen(t, "a.go")

			var cleanup func()
			var fired atomic.Bool
			starts0 := fakeCount(r.fk, "start")
			sends0 := fakeCount(r.fk, watched)
			hovers0 := fakeCount(r.fk, "textDocument/hover")

			r.fr.onRouted = func(_ *folder) {
				if fired.CompareAndSwap(false, true) {
					tc.mutate(t, r, &cleanup)
				}
			}

			text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
				Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
				Seen: seenA,
			})
			r.fr.onRouted = nil
			if cleanup != nil {
				cleanup()
			}

			if !fired.Load() {
				t.Fatalf("setup: onRouted never fired (text=%q why=%q err=%v)", text, why, err)
			}
			if err != nil || text != "" || why != tc.wantWhy {
				t.Fatalf("got text=%q why=%q err=%v; want silent %q", text, why, err, tc.wantWhy)
			}
			if got := fakeCount(r.fk, "start") - starts0; got != tc.wantStart {
				t.Fatalf("starts delta = %d, want %d", got, tc.wantStart)
			}
			if got := fakeCount(r.fk, watched) - sends0; got != 0 {
				t.Fatalf("didChangeWatchedFiles sent = %d, want 0", got)
			}
			if got := fakeCount(r.fk, "textDocument/hover") - hovers0; got != 0 {
				t.Fatalf("textDocument/hover sent = %d, want 0", got)
			}
		})
	}
}

// TestZZRev4HoverTwoEditorsStaleSnapshotAndRevertedDisk guards two editors on
// one worktree with separate Workspaces sharing one Front:
//   - editor 1 saves v2 and sends it (f.sent = v2);
//   - editor 2 (unreloaded, Seen = v1, ws2.Last = v1) is refused "not the text
//     shown" with 0 walks while disk is v2;
//   - disk is reverted to v1: editor 2's leg 1 asIs detects f.sent (v2) !=
//     ws2.Last (v1) -> "other", leg 2 walks and sends v1, and answers v1.
func TestZZRev4HoverTwoEditorsStaleSnapshotAndRevertedDisk(t *testing.T) {
	r := newSendRig(t)
	h1 := r.seen(t, "a.go")

	ws2, err := workspace.Open(context.Background(), r.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws2.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	h2 := r.fr.Handle(r.root, ModeGopls, nil)
	svc2 := lookup.New(ws2, h2).(lookup.Hovers)

	// Editor 1 edits to v2 and hovers -> f.sent moves to v2.
	r.edit(t, 0)
	r.fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"func Hello() int // v2"}}`)
	if text, why, err := r.hover(context.Background(), "a.go"); err != nil || text != "func Hello() int // v2" {
		t.Fatalf("editor 1 v2: text=%q why=%q err=%v", text, why, err)
	}

	// Editor 2 still on v1 while disk is v2: refused "not the text shown", 0 walks.
	w0 := ws2.Stats().Refreshes
	s0 := fakeCount(r.fk, watched)
	if text, why, err := svc2.LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Seen: h1,
	}); err != nil || text != "" || why != "not the text shown" {
		t.Fatalf("editor 2 unreloaded: text=%q why=%q err=%v", text, why, err)
	}
	if ws2.Stats().Refreshes != w0 || fakeCount(r.fk, watched) != s0 {
		t.Fatalf("editor 2 unreloaded walked/sent: walks=%d sends=%d", ws2.Stats().Refreshes-w0, fakeCount(r.fk, watched)-s0)
	}

	// Disk reverts to v1; editor 2 (ws2.Last == v1 == Seen) hovers:
	// f.sent holds v2 != ws2.Last (v1), so asIs returns "other", leg 2 walks
	// and sends v1 to gopls, and answers v1.
	write(t, filepath.Join(r.root, "a.go"), srcA)
	r.fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"func Hello() int // v1"}}`)
	if text, why, err := svc2.LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Seen: h1,
	}); err != nil || text != "func Hello() int // v1" || why != "" {
		t.Fatalf("editor 2 after revert: text=%q why=%q err=%v", text, why, err)
	}
	if got := fakeCount(r.fk, watched) - s0; got != 1 {
		t.Fatalf("editor 2 after revert sent %d didChangeWatchedFiles, want 1", got)
	}
}

// TestZZRev4HoverUnwalkedAndSymlinkFilesCostZeroWalks guards Question 5 for
// files the walk skips:
//   - a gitignored file never walked: 5 rests cost 0 walks, 0 sends;
//   - a walked file replaced by a symlink with identical bytes: 5 rests cost
//     0 walks, 0 sends (Unchanged uses O_NOFOLLOW);
//   - a walked file later gitignored, then edited and reloaded: 5 rests cost
//     1 walk total (on rest 1, which removes it from Last), 0 sends.
func TestZZRev4HoverUnwalkedAndSymlinkFilesCostZeroWalks(t *testing.T) {
	t.Run("never_walked_gitignored", func(t *testing.T) {
		r := newSendRig(t, ".gitignore", "ig.go\n", "ig.go", srcA)
		seenIg := workspace.Blob(sha256.Sum256([]byte(srcA)))
		c0 := r.counts()
		for range 5 {
			text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
				Pos:  &lookup.Pos{Path: "ig.go", Line: 5, Col: 9},
				Seen: seenIg,
			})
			if err != nil || text != "" || why != "changed since walked" {
				t.Fatalf("gitignored: text=%q why=%q err=%v", text, why, err)
			}
		}
		r.since(t, c0, counts{})
	})

	t.Run("walked_replaced_by_symlink_same_bytes", func(t *testing.T) {
		r := newSendRig(t)
		seenA := r.seen(t, "a.go")
		outside := filepath.Join(t.TempDir(), "target.go")
		write(t, outside, srcA)
		aPath := filepath.Join(r.root, "a.go")
		if err := os.Remove(aPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, aPath); err != nil {
			t.Fatal(err)
		}
		c0 := r.counts()
		for range 5 {
			text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
				Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
				Seen: seenA,
			})
			if err != nil || text != "" || why != "not the text shown" {
				t.Fatalf("symlink to outside: text=%q why=%q err=%v, want silent %q", text, why, err, "not the text shown")
			}
		}
		r.since(t, c0, counts{})
	})

	t.Run("walked_then_gitignored_and_edited", func(t *testing.T) {
		r := newSendRig(t, "ig.go", srcA)
		write(t, filepath.Join(r.root, ".gitignore"), "ig.go\n")
		v2 := srcA + "// edited after gitignore\n"
		write(t, filepath.Join(r.root, "ig.go"), v2)
		seenV2 := workspace.Blob(sha256.Sum256([]byte(v2)))
		c0 := r.counts()
		for i := range 5 {
			text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
				Pos:  &lookup.Pos{Path: "ig.go", Line: 5, Col: 9},
				Seen: seenV2,
			})
			wantWhy := "changed since walked"
			if i == 0 {
				wantWhy = "not the text shown"
			}
			if err != nil || text != "" || why != wantWhy {
				t.Fatalf("rest %d: text=%q why=%q err=%v, want silent %q", i, text, why, err, wantWhy)
			}
		}
		r.since(t, c0, counts{walks: 1, sends: 0, hovers: 0})
	})
}
