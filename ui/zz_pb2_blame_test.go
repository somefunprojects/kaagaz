package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func TestZZPB2RemoteBlameAfterHeadTextDropped(t *testing.T) {
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)

	t.Run("OverChgLiveMaxEdited", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString("package bigremote\n")
		for i := range 25000 {
			fmt.Fprintf(&sb, "// line %05d padding text\n", i)
		}
		bigText := []byte(sb.String()) // > chgLiveMax (512 KiB), <= blameMaxBytes (2 MiB)
		lines := make([]uint32, strings.Count(string(bigText), "\n"))
		for i := range lines {
			lines[i] = 1
		}

		ms := &memStore{files: map[string][]byte{"/remote/ws/big.go": bigText}}
		w, h, frameAt := openBlameWS(t, Config{
			Root:   "/remote/ws",
			Remote: true,
			Store:  ms,
			Blame: func(_ context.Context, _ string, _ int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error) {
				if prevHead == "1111111111111111111111111111111111111111" && prevBlob == "2222222222222222222222222222222222222222" {
					return &gitlist.Blame{Head: prevHead, BlobID: prevBlob, Unchanged: true}, nil
				}
				var ht []byte
				if wantText {
					ht = bigText
				}
				return &gitlist.Blame{
					Head:     "1111111111111111111111111111111111111111",
					BlobID:   "2222222222222222222222222222222222222222",
					Commits:  []gitlist.BlameCommit{{}, {Hash: "1111111111111111111111111111111111111111", Author: "Remote Big", AuthorTime: 1795176000, Summary: "big remote"}},
					Lines:    lines,
					HeadText: ht,
				}, nil
			},
		}, "big.go")

		frameAt(now)
		now2 := now.Add(blameRest + 50*time.Millisecond)
		c := waitBlame(t, w, now2, frameAt)
		if !hasCanvasText(c, "Remote Big") {
			t.Fatalf("initial big remote blame = %q", w.blame.text)
		}

		snap := w.cur.doc.Buf.Snapshot()
		cs, _ := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// new line\n"})
		if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		frameAt(now2)
		snap = w.cur.doc.Buf.Snapshot()
		w.FileEditor().SelectRange(h, snap.Text().LineStart(100), snap.Text().LineStart(100))
		frameAt(now2)
		now2 = now2.Add(blameRest + 50*time.Millisecond)
		c = waitBlame(t, w, now2, frameAt)
		if !hasCanvasText(c, "Remote Big") {
			t.Fatalf("remote >512KiB file after edit lost blame: got %q, want Remote Big", w.blame.text)
		}
	})

	t.Run("EmptyCommittedFileTyped", func(t *testing.T) {
		ms := &memStore{files: map[string][]byte{"/remote/ws/empty.go": []byte("")}}
		w, h, frameAt := openBlameWS(t, Config{
			Root:   "/remote/ws",
			Remote: true,
			Store:  ms,
			Blame: func(_ context.Context, _ string, _ int64, _ bool, _, _ string) (*gitlist.Blame, error) {
				return &gitlist.Blame{
					Head:   "1111111111111111111111111111111111111111",
					BlobID: "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391",
				}, nil
			},
		}, "empty.go")

		frameAt(now)
		now2 := now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now2, frameAt)

		snap := w.cur.doc.Buf.Snapshot()
		cs, _ := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "package p\n"})
		if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		frameAt(now2)
		w.FileEditor().SelectRange(h, 0, 0)
		frameAt(now2)
		now2 = now2.Add(blameRest + 50*time.Millisecond)
		c := waitBlame(t, w, now2, frameAt)
		if !hasCanvasText(c, "Uncommitted") {
			t.Fatalf("remote 0-byte committed file after typing lost Uncommitted: got %q", w.blame.text)
		}
	})
}
