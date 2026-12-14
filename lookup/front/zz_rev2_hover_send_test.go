package front

// Round-2 review failing tests for hover send on a rest (89be0c609).
//
// Findings covered:
//  1. TestZZRev2HoverSendChangedFileDuringLoadWalksAndSends (BIG): while gopls
//     is in StatusLoading, if the hovered file a.go itself changed on disk
//     since ws.Last(), leg 1 returns "changed since walked" before asking
//     front.Hover, so leg 2 walks the tree, sends didChangeWatchedFiles and
//     textDocument/hover during the load, and blocks past caller cancel on its
//     detached 30 s budget.
//  2. TestZZRev2HoverSendShortenedFileWalkAndSendStorm (BIG): after one write
//     that shortens a tracked Go file so the unreloaded clean tab's line is
//     past EOF, five rests walk 5 times and send didChangeWatchedFiles 5 times
//     (goplsclient line-out-of-range error sets got=false -> recheckCtx marks
//     a.go resend on every rest), breaking "five rests after one write walk
//     once and send once".

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZRev2HoverSendChangedFileDuringLoadWalksAndSends (finding 1) guards that
// when the hovered file changes on disk during a load and the tab has reloaded
// it (Seen = new hash), a rest returns silently ("gopls loading") right away
// with 0 walks, 0 sends, 0 hovers, and no hang past the caller's cancel.
func TestZZRev2HoverSendChangedFileDuringLoadWalksAndSends(t *testing.T) {
	fk, root := newFake(t), newRepo(t)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 2, 5))
	fr := newHooked(t, fk.options())
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := fr.Handle(root, ModeGopls, nil)
	svc := lookup.New(ws, h)

	// Start and hold the initial workspace load (StatusLoading).
	fk.set("hold", "")
	first := make(chan error, 1)
	go func() {
		_, err := svc.Lookup(context.Background(), lookup.Request{
			Kind: lookup.KindDef,
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		})
		first <- err
	}()
	waitStatus(t, h, StatusLoading)

	// The hovered file itself changes on disk during the load, and the tab reloads it.
	v2 := srcA + "// edited during load\n"
	write(t, filepath.Join(root, "a.go"), v2)
	seenV2 := workspace.Blob(sha256.Sum256([]byte(v2)))
	walks0 := ws.Stats().Refreshes
	sends0 := fakeCount(fk, watched)
	hovers0 := fakeCount(fk, "textDocument/hover")
	didOpens0 := fakeCount(fk, "textDocument/didOpen")

	// Rest with a short timeout; during a load it must return silently right
	// away with 0 walks and 0 sends.
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	type hres struct {
		text, why string
		err       error
	}
	got := make(chan hres, 1)
	go func() {
		text, why, err := svc.(lookup.Hovers).LookupHover(ctx, lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenV2,
		})
		got <- hres{text, why, err}
	}()

	var res hres
	hung := false
	select {
	case res = <-got:
	case <-time.After(600 * time.Millisecond):
		// Detached WithoutCancel(ctx) on leg 2 kept it blocked on the held load.
		hung = true
		fk.unset("hold")
		res = <-got
	}
	if !hung {
		fk.unset("hold")
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}

	walks := ws.Stats().Refreshes - walks0
	sends := fakeCount(fk, watched) - sends0
	hovers := fakeCount(fk, "textDocument/hover") - hovers0
	didOpens := fakeCount(fk, "textDocument/didOpen") - didOpens0
	if hung || walks != 0 || sends != 0 || hovers != 0 || didOpens != 0 || res.err != nil || res.text != "" || res.why != "gopls loading" {
		t.Fatalf("BIG (rest during load walked/sent when hovered file changed): hung=%v walks=%d sends=%d hovers=%d didOpens=%d text=%q why=%q err=%v; want silent %q with 0 walks/sends/hovers",
			hung, walks, sends, hovers, didOpens, res.text, res.why, res.err, "gopls loading")
	}
}

// TestZZRev2HoverSendShortenedFileWalkAndSendStorm (finding 2) guards that
// after one disk write shortening a tracked Go file under an unreloaded clean
// tab (Seen = old hash), five rests make at most 1 walk and 0 sends, each
// refused "not the text shown".
func TestZZRev2HoverSendShortenedFileWalkAndSendStorm(t *testing.T) {
	longA := "package a\n\nfunc Hello() int { return 1 }\n\n" +
		"// line 5\n// line 6\n// line 7\n// line 8\n// line 9\n// line 10\n// line 11\n" +
		"var X = Hello()\n" // line 12, col 9
	shortA := "package a\n\nfunc Hello() int { return 1 }\n"
	seenLong := workspace.Blob(sha256.Sum256([]byte(longA)))

	fk, root := newFake(t), newRepo(t)
	write(t, filepath.Join(root, "a.go"), longA)
	fk.set("hover.json", hoverJSON)
	fk.set("def.json", defJSON(root, 3, 6))
	fr := newHooked(t, fk.options())
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	h := fr.Handle(root, ModeGopls, nil)
	svc := lookup.New(ws, h)
	for range 2 {
		if _, err := svc.Lookup(context.Background(), lookup.Request{
			Kind: lookup.KindDef,
			Pos:  &lookup.Pos{Path: "a.go", Line: 12, Col: 9},
		}); err != nil {
			t.Fatal(err)
		}
	}
	waitStatus(t, h, StatusReady)
	if text, why, err := svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 12, Col: 9},
		Seen: seenLong,
	}); err != nil || text != "func Hello() int" {
		t.Fatalf("baseline: text=%q why=%q err=%v", text, why, err)
	}

	// One write shortens a.go to 3 lines while the unreloaded clean tab rests at line 12.
	write(t, filepath.Join(root, "a.go"), shortA)
	walks0 := ws.Stats().Refreshes
	sends0 := fakeCount(fk, watched)

	for i := range 5 {
		text, why, err := svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 12, Col: 9},
			Seen: seenLong,
		})
		if err != nil || text != "" || why != "not the text shown" {
			t.Fatalf("rest %d: got text=%q why=%q err=%v, want silent %q", i, text, why, err, "not the text shown")
		}
	}
	walks := ws.Stats().Refreshes - walks0
	sends := fakeCount(fk, watched) - sends0
	if walks > 1 || sends != 0 {
		t.Fatalf("BIG (shortened file under unreloaded tab): 5 rests did %d walks and %d sends (want <= 1 walk, 0 sends)", walks, sends)
	}
}
