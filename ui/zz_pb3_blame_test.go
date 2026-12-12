package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func TestZZPB3DiskReloadWhileBlameInFlight(t *testing.T) {
	t.Run("Remote", func(t *testing.T) {
		testDiskReloadWhileBlameInFlightRemote(t)
	})
	t.Run("LocalGit", func(t *testing.T) {
		testDiskReloadWhileBlameInFlightLocalGit(t)
	})
}

func testDiskReloadWhileBlameInFlightRemote(t *testing.T) {
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	v1 := "package main\n\nfunc gate() error {\n\treturn retry()\n}\n"
	v2 := "package main\n\nfunc gate() error {\n\treturn branchV2()\n}\n"
	ms := newMemStore(map[string]string{"/remote/ws/main.go": v1})

	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)
	var callNum atomic.Int32

	w, h, frameAt := openBlameWS(t, Config{
		Root:   "/remote/ws",
		Remote: true,
		Store:  ms,
		Blame: func(ctx context.Context, _ string, _ int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error) {
			n := callNum.Add(1)
			if n == 1 {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				var ht []byte
				if wantText {
					ht = []byte(v1)
				}
				return &gitlist.Blame{
					Head:     "1111111111111111111111111111111111111111",
					BlobID:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
					Commits:  []gitlist.BlameCommit{{}, {Hash: "1111111111111111111111111111111111111111", Author: "Old Author", AuthorTime: 1795176000, Summary: "v1 commit"}},
					Lines:    []uint32{1, 1, 1, 1, 1},
					HeadText: ht,
				}, nil
			}
			var ht []byte
			if wantText {
				ht = []byte(v2)
			}
			return &gitlist.Blame{
				Head:     "2222222222222222222222222222222222222222",
				BlobID:   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				Commits:  []gitlist.BlameCommit{{}, {Hash: "2222222222222222222222222222222222222222", Author: "New Author", AuthorTime: 1795262400, Summary: "v2 commit"}},
				Lines:    []uint32{1, 1, 1, 1, 1},
				HeadText: ht,
			}, nil
		},
	}, "main.go")
	w.Event(h, port.FocusEvent{Focused: true})
	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	frameAt(now)

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("initial blame job never started")
	}

	// Disk reload lands while call #1 is still in flight.
	ms.set("/remote/ws/main.go", v2)
	w.cur.doc.CheckDisk()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		frameAt(now)
		if strings.Contains(w.cur.doc.Buf.Snapshot().Text().String(), "branchV2") && !w.cur.doc.Busy() {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !strings.Contains(w.cur.doc.Buf.Snapshot().Text().String(), "branchV2") {
		t.Fatal("disk reload did not land")
	}
	frameAt(now)

	// Let call #1 finish returning v1's blame; takeBlameResult stamps looked = chgLook
	// and never re-runs blame for v2.
	unlock()
	c := waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, "New Author") {
		t.Fatalf("disk reload while blame in flight left stale blame %q (calls=%d, looked=%d, chgLook=%d)",
			w.blame.text, callNum.Load(), w.blame.entries["main.go"].looked, w.chgLook)
	}
}

func testDiskReloadWhileBlameInFlightLocalGit(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	gitBlameExec(t, dir, nil, "checkout", "-q", "-b", "other")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc gate() error {\n\treturn otherBranch()\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=B. Branch",
		"GIT_AUTHOR_DATE=1795262400 +0000",
		"GIT_COMMITTER_DATE=1795262400 +0000",
	}, "commit", "-q", "-am", "other branch change")
	gitBlameExec(t, dir, nil, "checkout", "-q", "main")

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	flagDir := t.TempDir()
	pauseFlag := filepath.Join(flagDir, "pause")
	startedFlag := filepath.Join(flagDir, "started")
	releaseFlag := filepath.Join(flagDir, "release")
	if err := os.WriteFile(pauseFlag, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(releaseFlag, []byte("1"), 0o644) })

	binDir := t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" blame "*)
    if [ -f %q ]; then
      rm -f %q
      : > %q
      i=0
      while [ ! -f %q ] && [ $i -lt 500 ]; do
        sleep 0.01
        i=$((i+1))
      done
    fi
    ;;
esac
exec %q "$@"
`, pauseFlag, pauseFlag, startedFlag, releaseFlag, realGit)
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD", Layout: LayoutFile, Store: filestore.Local{Poll: time.Millisecond}}, "main.go")
	w.Event(h, port.FocusEvent{Focused: true})
	ed := w.FileEditor()
	ed.SelectRange(h, ed.TextView().Text.LineStart(3), ed.TextView().Text.LineStart(3))
	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	frameAt(now)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(startedFlag); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := os.Stat(startedFlag); err != nil {
		t.Fatal("git blame job never started")
	}

	// Checkout other branch while git blame is in flight; wait for disk reload to land.
	cmd := testgit.CommandPath(realGit, dir, "checkout", "-q", "other")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git checkout other: %v\n%s", err, out)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		frameAt(now)
		if strings.Contains(w.cur.doc.Buf.Snapshot().Text().String(), "otherBranch") && !w.cur.doc.Busy() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(w.cur.doc.Buf.Snapshot().Text().String(), "otherBranch") {
		t.Fatal("checkout disk reload did not land")
	}
	frameAt(now)

	if err := os.WriteFile(releaseFlag, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, "B. Branch") {
		t.Fatalf("local git disk reload while blame in flight left stale blame %q (want B. Branch)", w.blame.text)
	}
}

func TestZZPB3ReloadedFlagTwoTabsSameFrame(t *testing.T) {
	now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
	files := map[string]string{
		"/remote/ws/main.go": "package main\nfunc main() {}\n",
		"/remote/ws/a.go":    "package main\nfunc a() {}\n",
		"/remote/ws/b.go":    "package main\nfunc b() {}\n",
		"/remote/ws/c.go":    "package main\nfunc c() {}\n",
		"/remote/ws/d.go":    "package main\nfunc d() {}\n",
	}
	ms := newMemStore(files)

	var mu sync.Mutex
	ver := 1
	w, h, frameAt := openBlameWS(t, Config{
		Root:   "/remote/ws",
		Remote: true,
		Store:  ms,
		Blame: func(_ context.Context, rel string, _ int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error) {
			mu.Lock()
			v := ver
			mu.Unlock()
			head := fmt.Sprintf("%040d", v)
			blob := fmt.Sprintf("%040x", v*100+len(rel))
			if prevHead == head && prevBlob == blob {
				return &gitlist.Blame{Head: head, BlobID: blob, Unchanged: true}, nil
			}
			ms.mu.Lock()
			txt := append([]byte(nil), ms.files["/remote/ws/"+rel]...)
			ms.mu.Unlock()
			var ht []byte
			if wantText {
				ht = txt
			}
			return &gitlist.Blame{
				Head:     head,
				BlobID:   blob,
				Commits:  []gitlist.BlameCommit{{}, {Hash: head, Author: fmt.Sprintf("Author v%d", v), AuthorTime: 1795176000, Summary: "commit"}},
				Lines:    []uint32{1, 1},
				HeadText: ht,
			}, nil
		},
	}, "main.go")
	w.Event(h, port.FocusEvent{Focused: true})
	for _, name := range []string{"a.go", "b.go", "c.go", "d.go", "main.go"} {
		if err := w.Open(h, name, nil); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			frameAt(now)
			if w.cur != nil && w.cur.path == name && !w.Busy() {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
	}

	frameAt(now)
	now = now.Add(blameRest + 50*time.Millisecond)
	c := waitBlame(t, w, now, frameAt)
	if !hasCanvasText(c, "Author v1") {
		t.Fatalf("initial blame = %q", w.blame.text)
	}

	// Reload all 5 tabs in the same frame; because w.tabs is a map and b.reloaded
	// holds only one *tab, another tab overwrites b.reloaded and main.go loses rested.
	for round := 2; round <= 12; round++ {
		mu.Lock()
		ver = round
		mu.Unlock()
		for _, name := range []string{"main.go", "a.go", "b.go", "c.go", "d.go"} {
			ms.set("/remote/ws/"+name, fmt.Sprintf("package main\nfunc %s_%d() {}\n", strings.TrimSuffix(name, ".go"), round))
			w.tabs[name].doc.CheckDisk()
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			frameAt(now)
			allClean := true
			for _, name := range []string{"main.go", "a.go", "b.go", "c.go", "d.go"} {
				tb := w.tabs[name]
				if tb == nil || tb.doc.Busy() || !strings.Contains(tb.doc.Buf.Snapshot().Text().String(), fmt.Sprintf("_%d()", round)) {
					allClean = false
					break
				}
			}
			if allClean {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		if !w.blame.rested {
			t.Fatalf("b.reloaded overwritten by another tab in same poll (round %d): main.go lost rested=true and cleared blame (%q)", round, w.blame.text)
		}
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
	}
}
