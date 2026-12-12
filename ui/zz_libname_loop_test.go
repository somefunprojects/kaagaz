package ui

// Regression probe for the suspected wsBuffers.Name infinite loop on outside
// library files (ui/buffers.go:186-226): when a references list shows 2+
// separate excerpts from one file outside the workspace accepted via addLib,
// w.ids.Lookup and w.ids.Text both return false, so each rebuild after
// b.named[path] is consumed and deleted restarts "naming a multibuffer's file"
// instead of acquiring the landed tab, causing w.sweep to drop the tab and
// ping-ponging naming <-> file fetch forever.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

func newLibNameLoopWorkspace(t *testing.T, files map[string]string) (string, *Workspace, *surface) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	w, err := New(Config{
		Root:   root,
		Store:  filestore.Local{},
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle}),
		Strict: true,
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	if !w.libOK() {
		t.Fatal("premise: expected w.libOK() == true for plain filestore.Local workspace")
	}
	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.frame()
	return root, w, s
}

func makeTwoHitGoFile(pkg string) (body string, line1, line2 int) {
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\nfunc First() {\n\tHelper()\n}\n", pkg)
	line1 = 4
	for i := 0; i < 28; i++ {
		fmt.Fprintf(&b, "// filler line %d\n", i+1)
	}
	b.WriteString("func Second() {\n\tHelper()\n}\n")
	line2 = 5 + 28 + 2 // line 35: far enough from line 4 to form two separate excerpts
	return b.String(), line1, line2
}

func assertRefsTwoExcerptsSettle(t *testing.T, w *Workspace, s *surface, wantPath, observePath string, line1, line2 int, hits []wire.LookupHit) {
	t.Helper()

	// 200 frames is generous: an ordinary 1-file references list settles in
	// ~4-6 frames (lookup answer lands, optional off-UI naming, file read lands,
	// idle confirmation), giving >30x headroom under -race or CPU load.
	const (
		maxFrames    = 200
		maxNameReqs  = 2
		maxDiskEvals = 10
		maxDiskOpens = 10
	)

	w.SetDef(func(_ context.Context, _ DefRequest) (wire.LookupResult, error) {
		return wire.LookupResult{
			Layer:  wire.LayerGopls,
			Groups: []wire.HitGroup{{Count: len(hits), Hits: hits}},
		}, nil
	})

	var obsMu sync.Mutex
	diskEvals, diskStats, diskOpens := 0, 0, 0
	stopObs := diskguard.Observe(func(op, path string) {
		if path != observePath {
			return
		}
		obsMu.Lock()
		switch op {
		case "evalsymlinks":
			diskEvals++
		case "stat":
			diskStats++
		case "open":
			diskOpens++
		}
		obsMu.Unlock()
	})
	defer stopObs()

	// Place caret on "Helper" in a.go and trigger Find References.
	text := w.cur.doc.Buf.Snapshot().Text().String()
	at := strings.Index(text, "Helper")
	if at < 0 {
		t.Fatal("premise: Helper not found in a.go")
	}
	w.cur.ed.SelectRange(s.h, at+1, at+1)
	s.frame()
	if !w.Run(s.h, CmdReferences) {
		t.Fatal("CmdReferences did not run")
	}

	settled := false
	idleStreak := 0
	prevNaming := false
	namingStarts := 0
	checksPosFrames := 0
	framesRun := 0
	var lastChecks, lastFlights int

	for i := 0; i < maxFrames; i++ {
		s.frame()
		framesRun = i + 1

		w.mu.Lock()
		lastChecks = w.checks
		lastFlights = len(w.flights)
		w.mu.Unlock()

		mb := w.listResults()
		if mb != nil {
			if lastChecks > 0 {
				checksPosFrames++
			}
			namingNow := mb.bufs.naming[wantPath]
			if namingNow && !prevNaming {
				namingStarts++
			}
			prevNaming = namingNow

			states := mb.m.States()
			allLive := len(states) == 2 && states[0] == mbuf.Live && states[1] == mbuf.Live
			if lastChecks == 0 && lastFlights == 0 && !w.Busy() && !w.Queued() && allLive {
				idleStreak++
				if idleStreak >= 2 {
					settled = true
					break
				}
			} else {
				idleStreak = 0
			}
		}

		// Wait briefly for in-flight async work (lookup, naming, file read) to
		// queue its UI callback so each frame advances the state machine cleanly.
		if w.Busy() && !w.Queued() {
			waitEnd := time.Now().Add(50 * time.Millisecond)
			for !w.Queued() && w.Busy() && time.Now().Before(waitEnd) {
				time.Sleep(time.Millisecond)
			}
		}
	}

	stopObs()
	obsMu.Lock()
	evals, stats, opens := diskEvals, diskStats, diskOpens
	obsMu.Unlock()

	mb := w.listResults()
	if mb == nil {
		t.Fatalf("no references multibuffer opened within %d frames (msg=%q, checks=%d, flights=%d)",
			framesRun, w.Message(), lastChecks, lastFlights)
	}

	var rowSummary []string
	snap := mb.m.Snapshot()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Head != nil {
			var cs []string
			for _, c := range it.Head.Cells {
				if c.Text != "" {
					cs = append(cs, c.Text)
				}
			}
			rowSummary = append(rowSummary, "head["+strings.Join(cs, "|")+"]")
		} else {
			p, ln, ok := mb.m.TargetOf(it.ID)
			rowSummary = append(rowSummary, fmt.Sprintf("code[%s:%d ok=%v]", p, ln, ok))
		}
	}

	if !settled {
		t.Fatalf("references list did not settle within %d frames: checks=%d flights=%d busy=%v states=%v files=%v namingStarts=%d checksPosFrames=%d disk(eval=%d stat=%d open=%d) msg=%q rows=%v",
			framesRun, lastChecks, lastFlights, w.Busy(), mb.m.States(), mb.m.Files(), namingStarts, checksPosFrames, evals, stats, opens, w.Message(), rowSummary)
	}
	if lastChecks != 0 {
		t.Errorf("w.checks = %d after settling, want 0", lastChecks)
	}
	if namingStarts > maxNameReqs {
		t.Errorf("naming requested %d times for %q (want <= %d)", namingStarts, wantPath, maxNameReqs)
	}
	if evals > maxDiskEvals || opens > maxDiskOpens {
		t.Errorf("disk ops for %q: evalsymlinks=%d stat=%d open=%d (want eval<=%d open<=%d)",
			observePath, evals, stats, opens, maxDiskEvals, maxDiskOpens)
	}

	// Verify both excerpts are named and live at the two distinct lines.
	gotLines := []int{}
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Head != nil {
			continue
		}
		p, ln, ok := mb.m.TargetOf(it.ID)
		if !ok || p != wantPath {
			t.Errorf("code item %d: TargetOf = (%q, %d, %v), want path %q", i, p, ln, ok, wantPath)
		}
		gotLines = append(gotLines, ln)
	}
	if len(gotLines) != 2 || gotLines[0] != line1 || gotLines[1] != line2 {
		t.Errorf("code item lines = %v, want [%d %d]; rows=%v", gotLines, line1, line2, rowSummary)
	}
	if files := mb.m.Files(); len(files) != 1 || files[0] != wantPath {
		t.Errorf("mb.m.Files() = %v, want [%q]", files, wantPath)
	}
}

func TestZZLibNameLoopSettles(t *testing.T) {
	libBody, line1, line2 := makeTwoHitGoFile("http")
	_, w, s := newLibNameLoopWorkspace(t, map[string]string{"a.go": defSrc})

	extDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	libPath := filepath.Join(extDir, "client.go")
	if err := os.WriteFile(libPath, []byte(libBody), 0o644); err != nil {
		t.Fatal(err)
	}
	libHash := sha256.Sum256([]byte(libBody))
	hits := []wire.LookupHit{
		{Path: libPath, Line: line1, Col: 2, External: true, Lib: "net/http · go1.99.0", Disk: libHash},
		{Path: libPath, Line: line2, Col: 2, External: true, Lib: "net/http · go1.99.0", Disk: libHash},
	}

	assertRefsTwoExcerptsSettle(t, w, s, libPath, libPath, line1, line2, hits)
}

func TestZZLibNameLoopSettlesWorkspaceControl(t *testing.T) {
	bBody, line1, line2 := makeTwoHitGoFile("a")
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go": defSrc,
		"b.go": bBody,
	})
	bHash := sha256.Sum256([]byte(bBody))
	hits := []wire.LookupHit{
		{Path: "b.go", Line: line1, Col: 2, Disk: bHash},
		{Path: "b.go", Line: line2, Col: 2, Disk: bHash},
	}

	assertRefsTwoExcerptsSettle(t, w, s, "b.go", filepath.Join(root, "b.go"), line1, line2, hits)
}
