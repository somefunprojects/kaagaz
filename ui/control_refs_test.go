package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// R62: several references shown over the control channel are one
// multibuffer, in the order given; one is its file; any bad one refuses the
// request and leaves the editor as it was.

// refsFiles writes three small files with lines that say where they are.
func refsFiles(t *testing.T, x *controlled) {
	t.Helper()
	for _, f := range []string{"b", "c", "d"} {
		var b strings.Builder
		for i := 1; i <= 9; i++ {
			b.WriteString(f + " line " + string(rune('0'+i)) + "\n")
		}
		if err := os.WriteFile(filepath.Join(x.root, "pkg", f+".go"), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// waitMB draws frames until the multibuffer shows every needle.
func (x *controlled) waitMB(t *testing.T, needles ...string) string {
	t.Helper()
	var d string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		x.s.frame()
		d = x.l.W.MultibufferDump()
		ok := true
		for _, n := range needles {
			ok = ok && strings.Contains(d, n)
		}
		if ok {
			return d
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("the multibuffer does not show %q:\n%s", needles, d)
	return ""
}

func TestControlShowRefsOpensAMultibufferInOrder(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	file := x.l.W.Summary().File
	v, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{
		ref(t, "pkg/c.go:4-5"), ref(t, filepath.Join(x.root, "pkg/b.go")+":2"), ref(t, "pkg/d.go:7-8"), ref(t, "pkg/c.go:1"),
	}, From: wire.Origin{Session: "t1", Program: "dt show"}})
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind != wire.ShowRefs || v.Path != "" || len(v.Refs) != 4 || !strings.Contains(v.Note, "4 references shown in a multibuffer") {
		t.Fatalf("%+v", v)
	}
	if x.l.W.Multibuffer() == nil || x.l.W.Focus() != "results" {
		t.Fatalf("no multibuffer, or not given the keys: focus %s", x.l.W.Focus())
	}
	if x.l.W.Summary().File != file {
		t.Fatalf("the file pane changed: %s, was %s", x.l.W.Summary().File, file)
	}
	d := x.waitMB(t, "c line 4", "c line 5", "b line 2", "d line 7", "d line 8", "c line 1")
	// in the order asked, each excerpt only its lines
	at := -1
	for _, n := range []string{"c line 4", "c line 5", "b line 2", "d line 7", "d line 8", "c line 1"} {
		i := strings.Index(d, n)
		if i < at {
			t.Fatalf("%q is out of order:\n%s", n, d)
		}
		at = i
	}
	for _, n := range []string{"c line 3", "b line 1", "b line 3", "d line 6", "d line 9", "c line 2"} {
		if strings.Contains(d, n) {
			t.Fatalf("%q shown, not asked for:\n%s", n, d)
		}
	}
	// (who asked is said in the strip, but an excerpt not starting at line
	// 1 says "caret moved to line N" over it at open: mb-open does the
	// same, so it is not checked here)
	// asked again: the new references replace the excerpts
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Text: "pkg/d.go:1 and pkg/b.go:9"}); err != nil {
		t.Fatal(err)
	}
	d = x.waitMB(t, "d line 1", "b line 9")
	if strings.Contains(d, "c line 4") || strings.Index(d, "d line 1") > strings.Index(d, "b line 9") {
		t.Fatalf("not replaced in order:\n%s", d)
	}
}

func TestControlShowOneRefOpensTheFile(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	v, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, "pkg/b.go:3-4")}})
	if err != nil || v.Path != "pkg/b.go" || v.Lines == nil || v.Lines.From != 3 {
		t.Fatal(v, err)
	}
	if x.l.W.Multibuffer() != nil || x.l.W.Summary().File != "pkg/b.go" || x.l.W.SelectedText() != "b line 3\nb line 4" {
		t.Fatalf("mb %v, file %s, selected %q", x.l.W.Multibuffer() != nil, x.l.W.Summary().File, x.l.W.SelectedText())
	}
}

func TestControlShowBadRefsChangeNothing(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if err := os.Symlink(filepath.Join(x.root, "pkg", "b.go"), filepath.Join(x.root, "pkg", "bb.go")); err != nil {
		t.Fatal(err)
	}
	good := ref(t, "pkg/c.go:1-2")
	cases := []struct {
		name string
		refs []wire.Ref
		code error
		want []string
	}{
		{"missing", []wire.Ref{good, ref(t, "pkg/nope.go:1")}, wire.ErrNotFound, []string{"1 of 2 references", "missing", "pkg/nope.go:1: no such file"}},
		{"outside", []wire.Ref{good, ref(t, "/etc/hosts:1")}, wire.ErrOutside, []string{"outside", "/etc/hosts:1", "not inside the workspace"}},
		{"dotdot", []wire.Ref{good, ref(t, "../x.go:1")}, wire.ErrOutside, []string{"outside"}},
		{"out of range", []wire.Ref{good, ref(t, "pkg/b.go:20-30")}, wire.ErrNotFound, []string{"out-of-range", "pkg/b.go:20-30", "10 line(s)"}},
		{"backwards", []wire.Ref{good, {Path: "pkg/b.go", Lines: &wire.LineRange{From: 5, To: 2}}}, wire.ErrBadRequest, []string{"pkg/b.go:5-2", "must not run backwards"}},
		{"line zero", []wire.Ref{good, {Path: "pkg/b.go", Lines: &wire.LineRange{From: 0, To: 2}}}, wire.ErrBadRequest, []string{"1-based"}},
		{"repeated", []wire.Ref{good, ref(t, "pkg/b.go:2"), ref(t, "pkg/c.go:1-2")}, wire.ErrBadRequest, []string{"overlap", "pkg/c.go:1-2: repeats reference 1 (pkg/c.go:1-2)"}},
		{"overlap", []wire.Ref{good, ref(t, "pkg/c.go:2-5")}, wire.ErrBadRequest, []string{"pkg/c.go:2-5: overlaps reference 1 (pkg/c.go:1-2)"}},
		{"whole file", []wire.Ref{ref(t, "pkg/c.go"), ref(t, "pkg/c.go:9")}, wire.ErrBadRequest, []string{"pkg/c.go:9: overlaps reference 1 (pkg/c.go:1-10)"}},
		{"two spellings", []wire.Ref{ref(t, "pkg/b.go:1-3"), ref(t, filepath.Join(x.root, "pkg", "bb.go")+":3")}, wire.ErrBadRequest, []string{"overlaps reference 1"}},
		{"escaped", []wire.Ref{good, ref(t, "pkg/\x1b[31mred\u202e.go:1")}, wire.ErrNotFound, []string{"no such file"}},
		{"symbol", []wire.Ref{good, {Symbol: "Foo"}}, wire.ErrUnsupported, []string{"symbols are not yet"}},
	}
	check := func(t *testing.T, before string, mb bool, focus, dump string) {
		t.Helper()
		if f := x.l.W.Summary().File; f != before || (x.l.W.Multibuffer() != nil) != mb || x.l.W.Focus() != focus || x.l.W.MultibufferDump() != dump {
			t.Fatalf("the editor changed: file %s (was %s), mb %v (was %v), focus %s (was %s)", f, before, x.l.W.Multibuffer() != nil, mb, x.l.W.Focus(), focus)
		}
	}
	run := func(t *testing.T) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				before, mb, focus, dump := x.l.W.Summary().File, x.l.W.Multibuffer() != nil, x.l.W.Focus(), x.l.W.MultibufferDump()
				_, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: c.refs})
				if !errors.Is(err, c.code) {
					t.Fatalf("%v, want %v", err, c.code)
				}
				for _, w := range c.want {
					if !strings.Contains(err.Error(), w) {
						t.Errorf("%q does not say %q", err, w)
					}
				}
				if !strings.Contains(err.Error(), "nothing was shown") {
					t.Errorf("%q does not say nothing was shown", err)
				}
				for _, r := range err.Error() {
					if r == 0x1b || r == 0x202e {
						t.Fatalf("a raw control in the error: %q", err)
					}
				}
				for range 3 {
					x.s.frame()
				}
				check(t, before, mb, focus, dump)
			})
		}
	}
	t.Run("no multibuffer", run)
	// with a multibuffer open, a bad request keeps it as it is
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Text: "pkg/d.go:1 pkg/d.go:3"}); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "d line 1", "d line 3")
	t.Run("multibuffer open", run)
}

// Many bad references: the error lists a bounded number, and says how
// many more.
func TestControlShowManyBadRefsBounded(t *testing.T) {
	x := newControlled(t)
	var refs []wire.Ref
	for i := range 60 {
		refs = append(refs, wire.Ref{Path: "pkg/none" + strings.Repeat("x", i) + ".go", Lines: &wire.LineRange{From: 1, To: 1}})
	}
	_, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs})
	if !errors.Is(err, wire.ErrNotFound) || !strings.Contains(err.Error(), "60 of 60") || !strings.Contains(err.Error(), "(and 40 more)") || strings.Count(err.Error(), "\n") != 21 {
		t.Fatal(err)
	}
	refs = make([]wire.Ref, wire.MaxRefs+1)
	for i := range refs {
		refs[i] = ref(t, Sample+":1")
	}
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs}); !errors.Is(err, wire.ErrBadRequest) || x.l.W.Multibuffer() != nil {
		t.Fatal(err)
	}
}

// R59a through dt show --refs: a file that passes the check but whose read
// then fails shows the failure in its excerpt, stays failed, and is read
// again when the same references are sent again.
func TestControlShowRefsFailedReadRetriedBySendingAgain(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c1\nc2\n", "d.go": "d1\nd2\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	s.settle()
	d := w.cfg.Root + "/d.go"
	g.mu.Lock()
	g.fail[d] = errors.New("disk on fire")
	g.mu.Unlock()
	show := func() {
		sh := make(chan error, 1)
		go func() {
			_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Text: "c.go:1 d.go:2"})
			sh <- err
		}()
		if err := s.pumpUntil(sh); err != nil {
			t.Fatal(err)
		}
		s.settle()
	}
	show()
	if !strings.Contains(w.MultibufferDump(), "disk on fire · open again to retry") || !strings.Contains(w.MultibufferDump(), "c1") {
		t.Fatalf("shows:\n%s", w.MultibufferDump())
	}
	g.mu.Lock()
	delete(g.fail, d)
	g.mu.Unlock()
	before, _ := g.count(d)
	w.Multibuffer().Rebuild()
	s.settle()
	if r, _ := g.count(d); r != before || strings.Contains(w.MultibufferDump(), "d2") {
		t.Fatalf("read again without being asked: %d reads, was %d", r, before)
	}
	show()
	s.until("d.go read again when sent again", func() bool { s.frame(); return strings.Contains(w.MultibufferDump(), "d2") })
}

// A file not there, named through a symlinked spelling of the workspace
// (macOS's /var for /private/var), is missing, not outside.
func TestControlMissingThroughSymlinkedRootIsMissing(t *testing.T) {
	x := newControlled(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(x.root, link); err != nil {
		t.Fatal(err)
	}
	_, err := x.show(t, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: filepath.Join(link, "pkg", "nope.go")}})
	if !errors.Is(err, wire.ErrNotFound) {
		t.Fatal(err)
	}
	_, err = x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, Sample+":1"), {Path: filepath.Join(link, "pkg", "nope.go")}}})
	if !errors.Is(err, wire.ErrNotFound) || !strings.Contains(err.Error(), "missing      pkg/nope.go: no such file") {
		t.Fatal(err)
	}
}

// Every queued request follows one rule (Control.do): a request whose
// caller was told it did not get in time (its deadline passed while it
// waited for a frame) never applies, a comment as a show.
func TestControlTimedOutRequestsNeverApply(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c1\nc2\n", "d.go": "d1\n"})
	ctl := NewControl(w, wire.NewHub(nil))
	s.settle()
	focus := w.Focus()
	queuedThenLate := func(call func(ctx context.Context) error) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		res := make(chan error, 1)
		go func() { res <- call(ctx) }()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			w.mu.Lock()
			n := len(w.jobs)
			w.mu.Unlock()
			if n > 0 {
				break
			}
			if time.Now().After(end) {
				t.Fatal("the request was never queued")
			}
		}
		cancel() // no frame ran meanwhile
		if err := <-res; err == nil {
			t.Fatalf("answered %v", err)
		}
		for range 5 {
			s.frame()
		}
	}
	queuedThenLate(func(ctx context.Context) error {
		_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Text: "c.go:1 d.go:1"})
		return err
	})
	if w.Multibuffer() != nil || w.Focus() != focus {
		t.Fatalf("a show the caller was told failed applied: focus %s", w.Focus())
	}
	queuedThenLate(func(ctx context.Context) error {
		_, err := ctl.Comment(ctx, wire.CommentRequest{ID: "late", Ref: wire.Ref{Path: "c.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "late"})
		return err
	})
	if n := w.Summary().Drafts; n != 0 {
		t.Fatalf("a comment the caller was told failed was added: %d drafts", n)
	}
}
