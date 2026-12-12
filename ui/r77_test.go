package ui

// R77: the plain lines above the items, and what is behind More. The
// expectations are literal words, so that these tests also run on the pane
// before R77 (and fail there).

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

type r77Rig struct {
	t      *testing.T
	l      *Loop
	w      *Workspace
	s      *surface
	o      LoopOptions
	files  map[string]string
	commit string

	inBefore     bool
	beforeWrites map[string]string
	beforeGit    bool
}

// newR77 is a repository with one commit; before changes it, then the loop
// opens on it.
func newR77(t *testing.T, before func(*r77Rig)) *r77Rig {
	t.Helper()
	dir := t.TempDir()
	r := &r77Rig{t: t, files: map[string]string{"main.go": "package main\n"}}
	for i := range 5 {
		r.files["f"+strconv.Itoa(i)+".txt"] = "one " + strconv.Itoa(i) + "\n"
	}
	root := filepath.Join(dir, "ws")
	var err error
	if r.commit, err = NewScratchWorkspace(root, r.files); err != nil {
		t.Fatal(err)
	}
	r.o = LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "main.go", Font: testFont(), ManualAgent: true, Strict: true}
	if before != nil {
		r.inBefore = true
		r.beforeWrites = map[string]string{}
		before(r)
		r.inBefore = false
		if len(r.beforeWrites) > 0 && !r.beforeGit && r.o.Base == "" {
			if _, hasIgn := r.beforeWrites[".gitignore"]; !hasIgn && r.beforeReadable() {
				for p, text := range r.beforeWrites {
					r.files[p] = text
				}
				tree := r.tree(r.files)
				who := "kaagaz demo <demo@localhost> 1700000000 +0000"
				id, err := writeObject(r.git(), "commit", []byte("tree "+tree+"\nauthor "+who+"\ncommitter "+who+"\n\nsession base\n"))
				if err != nil {
					t.Fatal(err)
				}
				r.commit = id
				r.write(".git/refs/heads/main", id+"\n")
				if err := writeIndex(r.git(), r.files); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	r.open()
	t.Cleanup(func() { r.l.Close() })
	return r
}

func (r *r77Rig) beforeReadable() bool {
	for p := range r.beforeWrites {
		fi, err := os.Lstat(filepath.Join(r.o.Root, filepath.FromSlash(p)))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o400 == 0 {
			return false
		}
	}
	return true
}

func (r *r77Rig) open() {
	r.t.Helper()
	l, err := OpenLoop(r.o)
	if err != nil {
		r.t.Fatal(err)
	}
	r.l, r.w = l, l.W
	r.s = newSurface(r.t, l.W)
	r.s.settle()
}

func (r *r77Rig) restart() {
	r.t.Helper()
	if err := r.l.Close(); err != nil {
		r.t.Fatal(err)
	}
	r.open()
}

func (r *r77Rig) git(parts ...string) string {
	return filepath.Join(append([]string{r.o.Root, ".git"}, parts...)...)
}

func (r *r77Rig) write(path, text string) {
	r.t.Helper()
	if r.inBefore {
		if path == ".git" || strings.HasPrefix(path, ".git/") {
			r.beforeGit = true
		} else {
			r.beforeWrites[path] = text
		}
	}
	p := filepath.Join(r.o.Root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// tree writes the tree of files (writeObject leaves its objects read-only).
func (r *r77Rig) tree(files map[string]string) string {
	r.t.Helper()
	err := filepath.WalkDir(r.git("objects"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return os.Chmod(p, 0o644)
	})
	if err != nil {
		r.t.Fatal(err)
	}
	id, err := writeTree(r.git(), "", files)
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *r77Rig) change(n int) {
	for i := range n {
		r.write("f"+strconv.Itoa(i)+".txt", "two "+strconv.Itoa(i)+"\n")
	}
}

func (r *r77Rig) reload() {
	r.t.Helper()
	n := r.w.rv.loads
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("the reload", func() bool { return r.w.rv.loads > n && !r.w.Busy() })
	r.s.settle()
}

func (r *r77Rig) more() {
	r.t.Helper()
	p, ok := morePoint(r.w)
	if !ok {
		r.t.Fatal("no More in view")
	}
	r.s.driver().Click(p, 1)
	r.s.frame()
}

func morePoint(w *Workspace) (port.Point, bool) {
	snap := w.ReviewComposite()
	for i := range snap.Len() {
		if p, ok := w.ReviewList().ActionPoint(snap.Item(i).ID, reviewcomp.ActClaim); ok {
			return reviewPoint(w, p), true
		}
	}
	return port.Point{}, false
}

// above is what stands above the items: the lines, and the banners apart.
func above(w *Workspace) (lines, banners []string) {
	snap := w.ReviewComposite()
	for i := range snap.Len() {
		h := snap.Item(i).Head
		if h == nil || h.Kind == view.HeadLane || h.Kind == view.HeadFile {
			break
		}
		var ws []string
		for _, c := range h.Cells {
			if c.Role != view.CellButton && c.Text != "" {
				ws = append(ws, c.Text)
			}
		}
		if h.Kind == view.HeadBanner {
			banners = append(banners, strings.Join(ws, " "))
		} else {
			lines = append(lines, strings.Join(ws, " "))
		}
	}
	return lines, banners
}

// heads is every row of words of the composite.
func heads(w *Workspace) []string {
	var out []string
	snap := w.ReviewComposite()
	for i := range snap.Len() {
		if h := snap.Item(i).Head; h != nil {
			var ws []string
			for _, c := range h.Cells {
				if c.Role != view.CellButton && c.Text != "" {
					ws = append(ws, c.Text)
				}
			}
			out = append(out, strings.Join(ws, " "))
		}
	}
	return out
}

var (
	jargon      = regexp.MustCompile(`(?i)session base|worktree|hostile-proof|\batoms\b`)
	firstPerson = regexp.MustCompile(`(?i)\b(I|we|my|our|me|us)\b`)
	advice      = regexp.MustCompile(`(?i)\b(please|should|try|tries|press|run|load again|dt review text)\b`)
)

// plain holds the default view to promises 1, 4 and 9.
func plain(t *testing.T, w *Workspace, when string) {
	t.Helper()
	lines, banners := above(w)
	if len(lines) != 1 {
		t.Errorf("%s: %d plain lines above the items: %q", when, len(lines), lines)
	}
	for _, l := range slices.Concat(lines, banners) {
		if l != claim.NotCovered && (utf8.RuneCountInString(l) > 75 || strings.Contains(l, ". ")) || firstPerson.MatchString(l) || advice.MatchString(l) { // R81 rules that line's words
			t.Errorf("%s: not a short status line: %q", when, l)
		}
	}
	for _, l := range heads(w) {
		if m := jargon.FindString(l); m != "" {
			t.Errorf("%s: %q in the default view: %q", when, m, l)
		}
	}
	snap := w.ReviewComposite()
	for i := range snap.Len() {
		if h := snap.Item(i).Head; h != nil && h.Kind == view.HeadLane {
			break
		} else if h != nil && h.Kind == view.HeadNotice && h.Cells[0].Role != view.CellDim {
			t.Errorf("%s: an editor line not in the quiet style: %q", when, headWords(h))
		}
	}
	if cov, _ := w.Coverage(); jargon.MatchString(cov) {
		t.Errorf("%s: the header %q", when, cov)
	}
}

func wantAbove(t *testing.T, w *Workspace, when string, want ...string) {
	t.Helper()
	if lines, _ := above(w); !slices.Equal(lines, want) {
		t.Errorf("%s: above the items %q, want %q", when, lines, want)
	}
}

// everyOldLine is what the default view and More showed before R77.
func everyOldLine(w *Workspace) []string {
	var out []string
	d, c := w.rv.shown, w.claim()
	if len(d.Items) == 0 && slices.Contains(heads(w), "No changes yet.") { // never beside something wrong
		out = append(out, "No changes against the session base yet.")
	}
	out = append(out, claim.Short(c, display.SafeLine))
	out = append(out, claim.LongForm(c, display.SafeLine).Lines()...)
	for _, row := range d.Rows {
		switch row.(type) {
		case *reviewdoc.WorkspaceRow, *reviewdoc.NoticeRow, *reviewdoc.BannerRow, *reviewdoc.LapsedRow, *reviewdoc.IgnoredRow:
			for _, l := range reviewdoc.RowLines(row) {
				out = append(out, strings.TrimSpace(l.Text))
			}
		}
	}
	return out
}

func TestR77HisExactCase(t *testing.T) {
	for _, width := range []float32{1100, 800, 320} {
		t.Run(strconv.Itoa(int(width)), func(t *testing.T) {
			r := newR77(t, func(r *r77Rig) {
				staged := map[string]string{}
				for p, data := range r.files {
					staged[p] = data
				}
				for i := range 4 {
					staged["f"+strconv.Itoa(i)+".txt"] = "staged\n"
				}
				if err := writeIndex(r.git(), staged); err != nil {
					r.t.Fatal(err)
				}
				r.write(".git/refs/stash", "bad\n")
			})
			w, s := r.w, r.s
			s.size.X = width
			w.setFocus(s.h, paneRight)
			s.settle()
			if f := w.rv.shown.Facts; len(f.Uncommitted) != 4 || len(f.OnlyHere) == 0 || !f.NoUpstream || len(f.Problems)-len(f.OnlyHere) != 1 {
				t.Fatalf("premise, his case: %+v", f)
			}
			plain(t, w, "his case")
			wantAbove(t, w, "his case", "No changes yet.")
			if all := heads(w); len(all) != 1 {
				t.Errorf("more than one line: %q", all)
			}
			text := w.ReviewText()
			r.more()
			got := heads(w)
			for _, old := range everyOldLine(w) {
				if !slices.Contains(got, old) {
					t.Errorf("not behind More: %q", old)
				}
			}
			for _, word := range []string{"UNCOMMITTED: 4 paths", "has no upstream", "ONLY HERE", "not known:"} {
				if !strings.Contains(strings.Join(got, "\n"), word) {
					t.Errorf("behind More no %q", word)
				}
			}
			for _, word := range []string{"workspace: UNCOMMITTED: 4 paths", "workspace: ONLY HERE"} {
				if !strings.Contains(text, word) || !strings.Contains(w.ReviewText(), word) {
					t.Errorf("dt review text lost %q (R69)", word)
				}
			}
			r.more()
			wantAbove(t, w, "after Less", "No changes yet.")
			if w.ReviewText() != text {
				t.Errorf("More and Less changed dt review text")
			}
		})
	}
}

func TestR77WhatIsComparedAndTheCount(t *testing.T) {
	commit := func(r *r77Rig) { r.o.Base = r.commit }
	since := func(r *r77Rig) string { return "Changes since commit " + r.commit[:12] }
	tests := []struct {
		name   string
		before func(*r77Rig)
		after  func(*r77Rig)
		max    int
		want   func(*r77Rig) []string
	}{
		{name: "auto base, 1", after: func(r *r77Rig) { r.change(1) },
			want: func(r *r77Rig) []string { return []string{since(r)} }},
		{name: "auto base, 4", after: func(r *r77Rig) { r.change(4) },
			want: func(r *r77Rig) []string { return []string{since(r)} }},
		{name: "commit, 1", before: commit, after: func(r *r77Rig) { r.change(1) },
			want: func(r *r77Rig) []string { return []string{since(r)} }},
		{name: "commit, 4", before: commit, after: func(r *r77Rig) { r.change(4) },
			want: func(r *r77Rig) []string { return []string{since(r)} }},
		{name: "commit, capped", before: commit, after: func(r *r77Rig) { r.change(4) }, max: 3,
			want: func(r *r77Rig) []string {
				return []string{since(r)}
			}},
		{name: "changes, all committed", after: func(r *r77Rig) {
			r.change(2)
			now := map[string]string{}
			for p, data := range r.files {
				now[p] = data
			}
			now["f0.txt"], now["f1.txt"] = "two 0\n", "two 1\n"
			tree := r.tree(now)
			who := "t <t@localhost> 1700000001 +0000"
			id, err := writeObject(r.git(), "commit", []byte("tree "+tree+"\nparent "+r.commit+"\nauthor "+who+"\ncommitter "+who+"\n\nx\n"))
			if err != nil {
				r.t.Fatal(err)
			}
			r.write(".git/refs/heads/main", id+"\n")
			if err := writeIndex(r.git(), now); err != nil {
				r.t.Fatal(err)
			}
		}, want: func(r *r77Rig) []string { return []string{since(r)} }},
		{name: "detached", before: func(r *r77Rig) { commit(r); r.write(".git/HEAD", r.commit+"\n") }, after: func(r *r77Rig) { r.change(4) },
			want: func(r *r77Rig) []string { return []string{since(r)} }},
		{name: "unborn", before: func(r *r77Rig) { os.Remove(r.git("refs", "heads", "main")); os.Remove(r.git("index")) }, after: func(r *r77Rig) { r.change(2) },
			want: func(*r77Rig) []string { return []string{"Changes since before the first commit"} }},
		{name: "unborn, base HEAD", before: func(r *r77Rig) {
			os.Remove(r.git("refs", "heads", "main"))
			os.Remove(r.git("index"))
			r.o.Base = "HEAD"
		},
			want: func(*r77Rig) []string {
				return []string{"Changes since before the first commit"}
			}},
		{name: "a tree as the base", before: func(r *r77Rig) {
			r.o.Base = r.tree(r.files)
		}, after: func(r *r77Rig) { r.change(1) }, want: func(r *r77Rig) []string {
			return []string{"Changes since tree " + r.o.Base[:12]}
		}},
		{name: "non-ASCII names and branch", before: func(r *r77Rig) {
			commit(r)
			r.write(".git/refs/heads/größe-枝", r.commit+"\n")
			r.write(".git/HEAD", "ref: refs/heads/größe-枝\n")
		}, after: func(r *r77Rig) { r.write("ü/größe-文.txt", "x\n") },
			want: func(r *r77Rig) []string { return []string{since(r)} }},
		{name: "no changes, commit base", before: commit, want: func(*r77Rig) []string { return []string{"No changes yet."} }},
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			if c.max > 0 {
				was := wsfacts.MaxUncommitted
				wsfacts.MaxUncommitted = c.max
				defer func() { wsfacts.MaxUncommitted = was }()
			}
			r := newR77(t, c.before)
			if c.after != nil {
				c.after(r)
				r.reload()
				if len(r.w.rv.shown.Items) > 0 {
					r.w.codeAction(r.s.h, 0, reviewcomp.ActDismiss)
					r.s.settle()
				}
			}
			plain(t, r.w, c.name)
			wantAbove(t, r.w, c.name, c.want(r)...)
			r.more()
			got := heads(r.w)
			for _, old := range everyOldLine(r.w) {
				if !slices.Contains(got, old) {
					t.Errorf("not behind More: %q", old)
				}
			}
			if err := r.w.ReviewComposite().Doc.Covered(); err != nil {
				t.Errorf("not proved: %v", err)
			}
		})
	}
}

// toggle is More or Less over the document shown, a changed copy included
// (codeAction would show the session's again).
func (r *r77Rig) toggle() {
	r.w.rv.long = !r.w.rv.long
	r.w.refreshCode()
	r.s.frame()
}

// showDoc shows a changed copy of the shown document.
func (r *r77Rig) showDoc(edit func(*reviewdoc.Doc)) {
	d := *r.w.rv.shown
	d.Rows = slices.Clone(d.Rows)
	edit(&d)
	r.w.rv.shown = &d
	r.w.refreshCode()
	r.s.frame()
}

// Promise 6: each failure stays, and "No changes yet." never stands with it.
func TestR77FailuresStayInTheDefaultView(t *testing.T) {
	type failure struct {
		name   string
		banner string // in the default view
		header string
		full   []string // after More
		make   func(*testing.T, *r77Rig)
	}
	failures := []failure{
		{name: "the check failed", banner: claim.NotCovered, full: []string{"! "},
			make: func(t *testing.T, r *r77Rig) {
				if len(r.w.rv.shown.Items) == 0 {
					r.change(1)
					r.reload()
				}
				f := &faults{}
				f.kind.Store(faultDoc)
				f.install(t, r.w, r.w.rv.load)
				r.w.refreshReview()
				r.s.settle()
			}},
		{name: "read while files were changing", banner: claim.TornShort, full: []string{"the working tree changed while it was read", "Load again when the agent pauses"},
			make: func(t *testing.T, r *r77Rig) {
				r.w.rv.torn = 5
				r.showDoc(func(d *reviewdoc.Doc) {
					d.Rows = slices.Insert(d.Rows, 1, reviewdoc.Row(&reviewdoc.NoticeRow{Torn: true, Warnings: []string{"some paths changed. Load again when the agent pauses"}}))
				})
			}},
		{name: "changed since loaded", header: claim.ChangedSinceLoaded,
			make: func(t *testing.T, r *r77Rig) {
				r.write("late.txt", "late\n")
				r.w.lookAtTree()
				r.s.until("the look", func() bool { return r.w.rv.moved != "" })
				r.s.frame()
			}},
		{name: "the look did not finish", header: claim.NotChecked, // its final word (front, 2026-12-11)
			make: func(t *testing.T, r *r77Rig) {
				was := reviewMoved
				reviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) { return "", errors.New("no") }
				t.Cleanup(func() { reviewMoved = was })
				r.w.lookAtTree()
				r.s.until("the look", func() bool { return r.w.rv.unsure })
				r.s.frame()
			}},
		{name: "could not be built",
			make: func(t *testing.T, r *r77Rig) {
				r.w.mu.Lock()
				r.w.rvRes = &rvResult{err: errors.New("the disk is gone")}
				r.w.mu.Unlock()
				r.s.frame()
				if !strings.Contains(r.w.Message(), "the disk is gone") {
					t.Errorf("the strip does not say it: %q", r.w.Message())
				}
				r.s.settle()
			}},
		{name: "the items changed", banner: "gone",
			make: func(t *testing.T, r *r77Rig) {
				n := len(r.w.rv.shown.Items)
				r.change(1 + n)
				r.reload()
				r.w.codeAction(r.s.h, 0, reviewcomp.ActDismiss)
				r.s.settle()
				r.write("f"+strconv.Itoa(n)+".txt", "one "+strconv.Itoa(n)+"\n")
				r.reload()
			}},
	}
	for _, f := range failures {
		for _, items := range []int{0, 2} {
			for _, open := range []bool{false, true} {
				name := f.name + "/" + strconv.Itoa(items)
				if open {
					name += "/arriving after More"
				}
				t.Run(name, func(t *testing.T) {
					r := newR77(t, nil)
					if items > 0 {
						r.change(items)
						r.reload()
						r.w.codeAction(r.s.h, 0, reviewcomp.ActDismiss)
						r.s.settle()
					}
					if open {
						r.more()
					}
					f.make(t, r)
					w := r.w
					if open {
						if slices.Contains(heads(w), "No changes yet.") {
							t.Errorf("No changes yet. under it: %q", heads(w))
						}
						r.toggle() // Less
					}
					lines, banners := above(w)
					if slices.Contains(heads(w), "No changes yet.") || len(lines) == 0 || !strings.HasPrefix(lines[0], "Changes since ") {
						t.Errorf("above the items under it: %q", lines)
					}
					if f.banner != "" && !strings.Contains(strings.Join(banners, "\n"), f.banner) {
						t.Errorf("not said in the default view: %q", banners)
					}
					if cov, _ := w.Coverage(); !strings.Contains(cov, f.header) {
						t.Errorf("the header %q", cov)
					}
					plain(t, w, f.name)
					for _, l := range heads(w) {
						if claimsProof(l) {
							t.Errorf("claims proof: %q", l)
						}
					}
					r.toggle()
					all := strings.Join(heads(w), "\n")
					for _, want := range f.full {
						if !strings.Contains(all, want) {
							t.Errorf("not behind More: %q", want)
						}
					}
				})
			}
		}
	}
}

func TestR77NotSaidWhileLoadingOrLooking(t *testing.T) {
	r := newR77(t, nil)
	since := "Changes since commit " + r.commit[:12]
	wantAbove(t, r.w, "at rest", "No changes yet.")
	hold := make(chan struct{})
	testHookTreeRead = func() { <-hold }
	defer func() { testHookTreeRead = nil }()
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("a load under way", func() bool { return r.w.rv.loading })
	r.s.frame()
	wantAbove(t, r.w, "loading", since)
	close(hold)
	r.s.settle()
	wantAbove(t, r.w, "loaded", "No changes yet.")

	was := reviewMoved
	look := make(chan struct{})
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) { <-look; return "", nil }
	defer func() { reviewMoved = was }()
	r.w.lookAtTree()
	r.s.frame()
	wantAbove(t, r.w, "looking", since)
	close(look)
	r.s.settle()
	wantAbove(t, r.w, "looked", "No changes yet.")
}

// R48: what the review cannot cover stays; promise 4 reaches all of it.
func TestR77WhatCannotBeCoveredStays(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write(".gitignore", "built.bin\n")
		r.write("built.bin", "x\n")
	})
	// a nested repository git names (R117 B 3b: a .git holding only HEAD
	// is no repository to git, and git's list names nothing there)
	if err := os.MkdirAll(filepath.Join(r.o.Root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, filepath.Join(r.o.Root, "sub"), "init", "-q")
	r.write("f1.txt", "two\n")
	r.write("closed.txt", "x\n")
	if err := os.Chmod(filepath.Join(r.o.Root, "closed.txt"), 0); err != nil {
		t.Fatal(err)
	}
	r.reload()
	plain(t, r.w, "unreadable, outside git, ignored")
	all := strings.Join(heads(r.w), "\n")
	// an unreadable file's line stays; it is its own item that cannot be
	// marked, never a failed check (R81)
	for _, want := range []string{"sub/ listed only", "closed.txt", "cannot be marked"} {
		if !strings.Contains(all, want) {
			t.Errorf("not in the default view: %q\n%s", want, all)
		}
	}
	if err := r.w.ReviewComposite().Doc.Covered(); err != nil || strings.Contains(all, claim.NotCovered) {
		t.Fatalf("an unreadable file raises the warning: %v", err)
	}

	if err := os.Remove(filepath.Join(r.o.Root, "closed.txt")); err != nil {
		t.Fatal(err)
	}
	r.reload()
	r.showDoc(func(d *reviewdoc.Doc) {
		d.Rows = append(d.Rows,
			&reviewdoc.LapsedRow{Count: 1, Marks: []reviewdoc.Mark{{Title: "gone.go", At: time.Now()}}})
	})
	plain(t, r.w, "collapsed and lapsed")
	all = strings.Join(heads(r.w), "\n")
	for _, want := range []string{"Lapsed marks (1):", "gone.go"} {
		if !strings.Contains(all, want) {
			t.Errorf("not in the default view: %q", want)
		}
	}
	r.toggle()
	got := heads(r.w)
	for _, old := range everyOldLine(r.w) {
		if !slices.Contains(got, old) {
			t.Errorf("not behind More: %q", old)
		}
	}
}

// More and Less during everything: they change neither marks, nor what was
// seen, nor the reader's place.
func TestR77MoreAndLessDuringEverything(t *testing.T) {
	r := threeItems(t, 1)
	w, s, d := r.w, r.s, r.s.driver()
	press := func() {
		t.Helper()
		w.ReviewList().ScrollToItem(w.ReviewComposite().Item(0).ID)
		r.frames()
		p, ok := morePoint(w)
		if !ok {
			t.Fatal("no More at the top")
		}
		d.Click(p, 1)
	}
	state := func() string {
		var out []string
		for _, it := range w.rv.shown.Items {
			out = append(out, it.State.String()) // R115: the unseen counts are gone
		}
		cov, _ := w.coverageCounts()
		return strings.Join(out, " ") + " " + cov
	}
	was := state()
	press()
	r.frames()
	if state() != was || !w.rv.long {
		t.Fatalf("More: %q, was %q", state(), was)
	}
	press()
	d.Click(func() port.Point { p, _ := morePoint(w); return p }(), 1) // again, before any frame
	r.frames()
	if state() != was || !w.rv.long {
		t.Fatalf("Less and again before a frame: long %v, %q, was %q", w.rv.long, state(), was)
	}
	press()
	r.frames()
	plain(t, w, "Less")

	r.mark(0)
	marked := state()
	press()
	r.frames()
	if state() != marked || w.rv.shown.Items[0].State != reviewdoc.Reviewed {
		t.Fatalf("More over a mark: %q, was %q", state(), marked)
	}
	r.mark(0) // undone
	r.frames()
	press()
	r.frames()
	if w.rv.shown.Items[0].State == reviewdoc.Reviewed {
		t.Fatalf("Less took the undo back")
	}

	// the caret holds, and its row where More is out of view (with More
	// under the pointer, that row is the one held)
	r.caret(1, false)
	w.ReviewList().ScrollToItem(r.head(1))
	r.frames()
	id, ed := w.ReviewList().Focused()
	if ed == nil {
		t.Fatal("premise: no caret")
	}
	head := ed.Selections().Main().Head
	y := r.caretY()
	for range 2 {
		w.codeAction(s.h, 0, reviewcomp.ActClaim)
		r.frames()
		now, ed2 := w.ReviewList().Focused()
		if now != id || ed2 == nil || ed2.Selections().Main().Head != head {
			t.Fatalf("the caret moved")
		}
		if got := r.caretY(); got < y-1 || got > y+1 {
			t.Fatalf("the caret's row went from %v to %v", y, got)
		}
	}

	// scrolled, an agent's edit, a reload, focus lost
	last := w.ReviewComposite()
	w.ReviewList().ScrollToItem(last.Item(last.Len() - 1).ID)
	r.frames()
	top := w.ReviewList().Visible()[0]
	w.codeAction(s.h, 0, reviewcomp.ActClaim)
	r.frames()
	if got := w.ReviewList().Visible()[0]; got != top {
		t.Fatalf("More moved the reader from %v to %v", top, got)
	}
	rewriteSample(t, w, "// Center", "// Centre")
	r.reload()
	if !w.rv.long {
		t.Fatal("a reload took More back")
	}
	w.Event(s.h, port.FocusEvent{Focused: false})
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if !w.rv.long || w.ReviewComposite().Doc.Covered() != nil {
		t.Fatalf("focus: long %v, %v", w.rv.long, w.ReviewComposite().Doc.Covered())
	}
	w.codeAction(s.h, 0, reviewcomp.ActClaim)
	r.frames()
	plain(t, w, "at the end")
	w.codeAction(s.h, 0, reviewcomp.ActClaim) // and closed before the frame (Cleanup)
}

func TestR77NarrowAndUnsaved(t *testing.T) {
	for _, width := range []float32{320, 800} {
		r := newR77(t, nil)
		r.w.setFocus(r.s.h, paneRight)
		r.s.size.X = width
		r.change(2)
		r.reload()
		r.w.setFocus(r.s.h, paneLeft)
		r.s.driver().Type("// unsaved ")
		r.w.setFocus(r.s.h, paneRight)
		r.s.frame()
		r.w.ReviewList().ScrollToItem(r.w.ReviewComposite().Item(0).ID)
		r.s.frame()
		plain(t, r.w, "narrow, unsaved")
		p, ok := morePoint(r.w)
		if !ok || p.X < r.w.reviewRect().Min.X || p.X > r.w.reviewRect().Max.X {
			t.Fatalf("%v: More is out of reach at %v in %v", width, p, r.w.reviewRect())
		}
		r.more()
		if !r.w.rv.long {
			t.Fatalf("%v: More did nothing", width)
		}
		r.w.ReviewList().ScrollToItem(r.w.ReviewComposite().Item(0).ID)
		r.s.frame()
		r.more()
		if r.w.rv.long {
			t.Fatalf("%v: Less did nothing", width)
		}
	}
}

// .git/HEAD garbage: git refuses the repository, so there is no review,
// one plain line (R104; R117 B 3b: the review's list is git's, manager
// 2026-12-06; this was the "facts unknown" case of
// TestR77WhatIsComparedAndTheCount).
func TestR77FactsUnknownIsOneLine(t *testing.T) {
	r := newR77(t, func(r *r77Rig) { r.o.Base = r.commit; r.write(".git/HEAD", "nonsense\n") })
	r.change(4)
	r.reload()
	if r.w.rv.shown != nil || r.w.rv.err == "" || !strings.HasPrefix(r.w.ReviewText(), "Could not load review:\n") {
		t.Fatalf("HEAD garbage: shown %v, review text %q", r.w.rv.shown != nil, r.w.ReviewText())
	}
}
