package ui

import (
	"errors"
	"testing"
	"time"
)

// rev5-fl2-box. Workspace.Reading is what the rig's mbSettled waits on
// (testrig/DECISIONS.md, "The mb-fold flake"). A failed read is "the
// excerpts' error at that rebuild (once: the next build reads again)"
// (wsBuffers.Acquire). With two files of one multibuffer failing, each
// failure's rebuild reads the other one again: c.go fails, rebuild (e.go
// still reading); e.go fails, rebuild reads c.go again; c.go fails,
// rebuild reads e.go again ... The reads never stop: Reading never
// empties (every mb probe of the rig times out, "files still being
// read"), and the product reads two unreadable files for ever, their
// excerpts flipping between "loading…" and the error.
func TestZZRev5TwoFailingFilesStopBeingRead(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c1\nc2\n", "e.go": "e1\ne2\n", "d.go": "d1\nd2\n"})
	g.mu.Lock()
	g.fail[w.cfg.Root+"/c.go"] = errors.New("disk on fire")
	g.fail[w.cfg.Root+"/e.go"] = errors.New("disk on fire")
	g.mu.Unlock()
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-2", "e.go:1-2", "d.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	quiet := 0
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		s.frame()
		files, other := w.Reading()
		if len(files) == 0 && other == 0 {
			if quiet++; quiet >= 50 {
				break
			}
		} else {
			quiet = 0
		}
		time.Sleep(time.Millisecond)
	}
	files, _ := w.Reading()
	rc, _ := g.count(w.cfg.Root + "/c.go")
	re, _ := g.count(w.cfg.Root + "/e.go")
	if len(files) != 0 || rc > 3 || re > 3 {
		t.Fatalf("two unreadable files are read again and again: still reading %v; c.go read %d times, e.go %d times", files, rc, re)
	}
}
