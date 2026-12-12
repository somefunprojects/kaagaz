package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type tmpleakPanicMarks struct{ reviewdoc.MemStore }

func (*tmpleakPanicMarks) Marks(string) ([]reviewdoc.Mark, error) { panic("zz: mark store bug") }

type tmpleakPanicPort struct{ agentport.Port }

func (tmpleakPanicPort) Send(context.Context, agentport.SessionID, agentport.Prompt) (agentport.Acceptance, error) {
	panic("zz: port bug")
}

func panicChildRestated(t *testing.T, which string) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	root, _ = comments.Canonical(root)
	base, err := changeset.Head(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	book, err := comments.OpenWorkspace(root, comments.PerUser{Dir: filepath.Join(dir, "c")}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := demoagent.New(root)
	agent.Batch = book.Batch
	var marks reviewdoc.Store = reviewdoc.NewFileStore(filepath.Join(dir, "marks.json"))
	var p agentport.Port = agent.Port()
	if which == "marks" {
		marks = &tmpleakPanicMarks{}
	} else {
		p = tmpleakPanicPort{p}
	}
	w, err := New(Config{Root: root, Base: base, Font: testFont(), Book: book, Marks: marks, Port: p,
		Store: filestore.Local{Poll: 50 * time.Millisecond}}, Sample) // Strict false: the product
	if err != nil {
		t.Fatal(err)
	}
	s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 800}}
	w.SetWake(func() {})
	d := s.driver()
	d.GoTo("func Dist")
	d.Type("// unsaved work\n")
	d.Chord('K', 0)
	d.Type("say the unit")
	d.Key(port.KeyEnter, 0)
	d.Press("ctrl-alt-enter")
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if os.Getenv("ZZ_DEBUG") != "" {
		println("loads", w.rv.loads, "err", w.rv.err, "panics", w.panics)
	}
	os.Exit(0)
}

// Restated from TestZZReview1PanicOffTheUIGoroutineKillsTheWindow
// (zz_review1_panic_test.go): keeps every assertion and isolates the child's
// TMPDIR in a short dir that the parent removes, since the child calls os.Exit
// and skips its own t.TempDir cleanup.
func TestReview1PanicOffTheUIGoroutineKillsTheWindowRestated(t *testing.T) {
	if which := os.Getenv("REVIEW1_PANIC_RESTATED_CHILD"); which != "" {
		panicChildRestated(t, which)
		return
	}
	for _, which := range []string{"marks", "port"} {
		t.Run(which, func(t *testing.T) {
			tmp, err := os.MkdirTemp("", "ui")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(tmp) })
			cmd := exec.Command(os.Args[0], "-test.run=^TestReview1PanicOffTheUIGoroutineKillsTheWindowRestated$", "-test.count=1")
			env := make([]string, 0, len(os.Environ())+2)
			for _, e := range os.Environ() {
				if !strings.HasPrefix(e, "TMPDIR=") {
					env = append(env, e)
				}
			}
			cmd.Env = append(env, "TMPDIR="+tmp, "REVIEW1_PANIC_RESTATED_CHILD="+which)
			out, err := cmd.CombinedOutput()
			if err != nil {
				tail := string(out)
				if len(tail) > 600 {
					tail = tail[:600]
				}
				t.Fatalf("a %s panic in the product (Strict off) killed the process (%v), unsaved text lost:\n%s", which, err, tail)
			}
		})
	}
}
