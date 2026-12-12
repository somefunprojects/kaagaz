package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// showEditor answers lookups and records what --show asks it to show.
type showEditor struct {
	lookupEditor
	shows []wire.ShowRequest
}

func (e *showEditor) Show(_ context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.shows = append(e.shows, r)
	return wire.ViewInfo{Kind: wire.ShowRefs, Note: fmt.Sprintf("%d references shown in a multibuffer", len(r.Refs))}, nil
}

func refStrings(refs []wire.Ref) []string {
	var out []string
	for _, r := range refs {
		out = append(out, r.String())
	}
	return out
}

// R65: one ref per line in the answer's order, external
// and stale hits left out and counted, never silently.
func TestHitRefs(t *testing.T) {
	v := goplsAnswer() // a stale hit in code
	v.Groups[0].Hits = append(v.Groups[0].Hits,
		wire.LookupHit{Path: "ui/loop.go", Line: 12, Col: 20}, // same line, another column
		wire.LookupHit{Path: "/usr/local/go/src/fmt/print.go", Line: 272, External: true})
	v.Groups[2].Hits = []wire.LookupHit{{Path: "out/gen.go", Line: 5}}
	refs, said := wire.HitRefs(v)
	want := []string{"ui/control.go:41", "ui/loop.go:12", "ui/control_test.go:7", "out/gen.go:5"}
	if got := refStrings(refs); !slices.Equal(got, want) {
		t.Fatalf("refs %q, want %q", got, want)
	}
	if !slices.Equal(said, []string{"2 hits not shown: 1 outside the workspace, 1 stale"}) {
		t.Fatalf("said %q", said)
	}

	// over wire.MaxRefs: the first ones, and it is said
	var many wire.LookupResult
	g := wire.HitGroup{Group: "code"}
	for i := range wire.MaxRefs + 7 {
		g.Hits = append(g.Hits, wire.LookupHit{Path: "a.go", Line: i + 1})
	}
	many.Groups = []wire.HitGroup{g}
	refs, said = wire.HitRefs(many)
	if len(refs) != wire.MaxRefs || refs[0].String() != "a.go:1" ||
		!slices.Equal(said, []string{fmt.Sprintf("showing first %d of %d", wire.MaxRefs, wire.MaxRefs+7)}) {
		t.Fatalf("%d refs, said %q", len(refs), said)
	}
	if refs, said := wire.HitRefs(wire.LookupResult{}); refs != nil || said != nil {
		t.Fatalf("no hits: %v %q", refs, said)
	}
}

func TestDtRefsShow(t *testing.T) {
	ed := &showEditor{lookupEditor: lookupEditor{Hub: wire.NewHub(nil), res: goplsAnswer()}}
	env, dir := serveFake(t, ed)
	env["KGZ_SESSION"] = "term-1"
	code, out, errs := runDt(env, dir, "refs", "Control", "--show")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	tail := "answered by gopls (darwin/arm64; 3 files not covered; 2 dropped; stale: not proved fresh)\n" +
		"1 hits not shown: 0 outside the workspace, 1 stale\n3 references shown in a multibuffer\n"
	if !strings.HasPrefix(out, "code (3)\n") || !strings.HasSuffix(out, tail) {
		t.Fatalf("output:\n%s", out)
	}
	r := ed.shows[0]
	if r.Kind != wire.ShowRefs || r.From.Session != "term-1" || r.From.Program != "kgz refs" ||
		!slices.Equal(refStrings(r.Refs), []string{"ui/control.go:41", "ui/loop.go:12", "ui/control_test.go:7"}) {
		t.Fatalf("show request %+v", r)
	}

	// --json: stdout is the answer alone; what --show says goes to stderr
	code, out, errs = runDt(env, dir, "search", "Control", "--json", "--show")
	var v wire.LookupResult
	if code != exitOK || json.Unmarshal([]byte(out), &v) != nil || !strings.Contains(errs, "3 references shown") {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out, errs)
	}

	// not the default
	if code, _, _ := runDt(env, dir, "def", "Control"); code != exitOK || len(ed.shows) != 2 {
		t.Fatalf("exit %d, %d shows: def without --show showed", code, len(ed.shows))
	}

	// nothing showable: said, and no request
	ed.res = wire.LookupResult{Layer: wire.LayerIndex, Groups: []wire.HitGroup{{Group: "code", Count: 1,
		Hits: []wire.LookupHit{{Path: "/usr/local/go/src/fmt/print.go", Line: 1, External: true}}}}}
	if code, out, _ := runDt(env, dir, "def", "fmt.Println", "--show"); code != exitOK ||
		!strings.HasSuffix(out, "1 hits not shown: 1 outside the workspace, 0 stale\nno hits to show\n") || len(ed.shows) != 2 {
		t.Fatalf("exit %d, %d shows:\n%s", code, len(ed.shows), out)
	}
}

// An editor that listens but answers nothing yet (an embedded editor
// still loading, or stuck): dt says so in one line within handshakeWait.
func TestDtEditorNotReady(t *testing.T) {
	loadbudget.Watch(t)
	dir, err := os.MkdirTemp("", "dtn")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := sock.Listen(filepath.Join(dir, "e.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	old := handshakeWait
	handshakeWait = 200 * time.Millisecond
	defer func() { handshakeWait = old }()
	start := time.Now()
	code, out, errs := runDt(map[string]string{sock.EnvSocket: ln.Addr()}, dir, "open", "a.go")
	if code != exitTimeout || out != "" || strings.Count(errs, "\n") != 1 || !strings.Contains(errs, "not ready") || time.Since(start) > loadbudget.Budget(5*time.Second) {
		t.Fatalf("exit %d in %v\nstdout %q\nstderr %q", code, time.Since(start), out, errs)
	}
	t.Log(errs)
}
