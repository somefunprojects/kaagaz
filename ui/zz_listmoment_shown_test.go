package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Test agent (Opus 5.5), 2026-12-12, end to end through the workspace: the
// four list-moment loads of review/changeset/zz_fable_listmoment_test.go
// (a load that ends clean on rows no one moment of the tree held, made by a
// wrapper git first on PATH that changes the tree between two of git's own
// list calls). The workspace is opened with the wrapper armed, so its first
// review load is the one torn between calls; nothing is done by the person
// after (no key, click, focus change or host call): only frames, drawn when
// the workspace asks for one, as a host draws them. The head (Coverage)
// must say "changed since loaded" within 15 s of the load landing. Each
// look is told apart: the look started when the load lands (lookAtTree)
// or the shown review's periodic check (runCheck).
//
// The trees are the reviewer's plus one tracked file edited before the
// load (k.txt), as idleOpen has, so the review has a row whatever the
// wrapper does.
//
// The workspace runs git calls of its own beside the load's list (the open
// tab's), and one of them could take the wrapper's "first" turn, so the
// change falls outside the list's calls and the load lands right (about 1
// run in 5 for the edit-then-removal case, when the wrapper matched any git
// diff). The wrapper here matches the list's own diff calls (--raw), and the
// premise is tried again: when the wrapper did not make its change between
// the calls, or the load landed torn or right, the try starts again with a
// fresh repository, wrapper and workspace, up to listMomentTries times; the
// test fails as "premise" only if none took. A try on which the premise
// held and the head did not say "changed since loaded" fails at once.

// listMomentTries is how many fresh tries the premise gets.
const listMomentTries = 5

// listMomentGit is the reviewer's fableGitBetween (changeset_test), copied:
// a wrapper named git first on PATH; while armed, the calls matching first
// run to their end, the calls matching second wait for need of them, then
// change runs once in repo, then they go. Besides the reviewer's tests it
// sets $raw (--raw: the list's own diff calls). path is the PATH it goes
// first on; disarm stops it holding calls back.
func listMomentGit(t *testing.T, repo, path, first, second string, need int, change string) (arm, disarm func(), done func() bool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the wrapper is a shell script")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	state := t.TempDir()
	bin := t.TempDir()
	script := `#!/bin/sh
real='` + real + `'
state='` + state + `'
if [ ! -e "$state/armed" ]; then exec "$real" "$@"; fi
sub=''; skip=0; others=0; ignored=0; onlyD=0; raw=0
for a in "$@"; do
  if [ $skip = 1 ]; then skip=0; continue; fi
  case "$a" in
    -c|-C) [ -z "$sub" ] && skip=1;;
    --others) others=1;;
    --ignored) ignored=1;;
    --diff-filter=D) onlyD=1;;
    --raw) raw=1;;
    -*) ;;
    *) [ -z "$sub" ] && sub="$a";;
  esac
done
if ` + first + `; then
  "$real" "$@"; rc=$?
  : > "$state/first.$$"
  exit $rc
fi
if ` + second + `; then
  n=0
  while [ "$(ls "$state" | grep -c '^first\.')" -lt ` + fmt.Sprint(need) + ` ]; do
    n=$((n+1))
    if [ $n -gt 2000 ]; then : > "$state/timeout"; break; fi
    sleep 0.01
  done
  if mkdir "$state/lock" 2>/dev/null; then
    if [ ! -e "$state/timeout" ]; then
      ( cd '` + repo + `' && ` + change + ` ) && : > "$state/changed"
    fi
    rm -f "$state/armed"
    : > "$state/released"
  else
    n=0
    while [ ! -e "$state/released" ] && [ $n -lt 2000 ]; do n=$((n+1)); sleep 0.01; done
  fi
fi
exec "$real" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Setenv("PATH", bin+string(os.PathListSeparator)+path)
	arm = func() {
		if err := os.WriteFile(filepath.Join(state, "armed"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	disarm = func() {
		os.Remove(filepath.Join(state, "armed"))
		os.WriteFile(filepath.Join(state, "released"), nil, 0o644)
	}
	done = func() bool {
		_, err := os.Stat(filepath.Join(state, "changed"))
		return err == nil
	}
	return arm, disarm, done
}

// listMomentLook is one look the workspace ran: which, when, what it named.
type listMomentLook struct {
	kind  string // "landing look" (lookAtTree) or "periodic check" (runCheck)
	stat  bool   // the rows' stats only (Restat)
	at    time.Time
	moved string
	err   error
}

type listMomentCase struct {
	files         map[string]string
	first, second string
	need          int
	change        string
	wrong         func(old, new map[string]bool) string // "" when the rows are right
}

// listMomentRig is one try: a fresh repository with the case's files and
// k.txt edited, the wrapper armed, and a workspace opened on it.
type listMomentRig struct {
	*idleRig
	done func() bool
}

// listMomentOpen makes one try's repository, wrapper and workspace. Its
// workspace is closed and its wrapper disarmed by the returned close.
func listMomentOpen(t *testing.T, c listMomentCase, path string) (*listMomentRig, func()) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "ws")
	uiMBGit(t, filepath.Dir(root), "init", "-q", "-b", "main", root)
	uiMBGit(t, root, "config", "gc.auto", "0")
	files := map[string]string{"k.txt": "k1\nk2\n"}
	for p, s := range c.files {
		files[p] = s
	}
	for p, s := range files {
		uiMBWrite(t, root, p, s)
	}
	uiMBGit(t, root, "add", "-A")
	uiMBGit(t, root, "commit", "-q", "-m", "start")
	uiMBWrite(t, root, "k.txt", "k1\nK2\n")
	time.Sleep(100 * time.Millisecond) // every file's times before any list begins (the reviewer's fableRepo)

	arm, disarm, done := listMomentGit(t, root, path, c.first, c.second, c.need, c.change)
	arm()

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		disarm()
		t.Fatal(err)
	}
	w, err := New(Config{
		Root:       root,
		Base:       "HEAD",
		Font:       testFont(),
		Book:       book,
		Marks:      reviewdoc.NewMemStore(),
		Port:       fake.New(),
		Store:      filestore.Local{Poll: 24 * time.Hour},
		MadeOnHost: true,
	}, "k.txt")
	if err != nil {
		disarm()
		book.Close()
		t.Fatal(err)
	}
	r := &listMomentRig{idleRig: &idleRig{t: t, root: root, w: w, sf: textsurface.New(w, textsurface.Options{Cols: 160, Rows: 39})}, done: done}
	return r, func() { w.Close(); book.Close(); disarm() }
}

// listMomentPremise says why a load that landed is not the case: "" when
// the wrapper made its change between the list's calls and the load is
// clean on wrong rows.
func listMomentPremise(c listMomentCase, done func() bool, cs *changeset.ChangeSet) (premise, miss string, rows []string) {
	if !done() {
		return "the wrapper did not make its change between the list's calls (another git call may have taken its turn)", "", nil
	}
	rows, old, new := listMomentRows(cs)
	if cs.Torn {
		return fmt.Sprintf("the load that landed is torn (changed during scan), not clean on wrong rows: %v", rows), "", rows
	}
	if miss = c.wrong(old, new); miss == "" {
		return fmt.Sprintf("the load that landed has the right rows: %v", rows), "", rows
	}
	return "", miss, rows
}

// listMomentRetry runs try with a fresh rig up to listMomentTries times,
// while try says its premise did not hold ("" when it did: whatever try
// asserted after it stands). It fails as "premise" if none took.
func listMomentRetry(t *testing.T, c listMomentCase, try func(r *listMomentRig) (premise string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	path := os.Getenv("PATH")
	t.Setenv("PATH", path) // put back at the end
	var why []string
	for n := 1; n <= listMomentTries; n++ {
		r, closeRig := listMomentOpen(t, c, path)
		premise := func() string { defer closeRig(); return try(r) }()
		os.Setenv("PATH", path)
		if premise == "" {
			if n > 1 {
				t.Logf("premise held on try %d of %d; before it: %s", n, listMomentTries, strings.Join(why, "; "))
			}
			return
		}
		why = append(why, fmt.Sprintf("try %d: %s", n, premise))
		t.Logf("premise did not hold, try %d: %s", n, premise)
	}
	t.Fatalf("premise: in none of %d tries: %s", listMomentTries, strings.Join(why, "; "))
}

func listMomentShown(t *testing.T, c listMomentCase) {
	// every look the workspace runs, told apart by who called it
	var mu sync.Mutex
	var looks []listMomentLook
	rec := func(stat bool, f func(context.Context, *changeset.ChangeSet) (string, error)) func(context.Context, *changeset.ChangeSet) (string, error) {
		return func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
			buf := make([]byte, 1<<14)
			stack := string(buf[:runtime.Stack(buf, false)])
			kind := "landing look"
			if strings.Contains(stack, ").runCheck") {
				kind = "periodic check"
			}
			moved, err := f(ctx, cs)
			mu.Lock()
			looks = append(looks, listMomentLook{kind: kind, stat: stat, at: time.Now(), moved: moved, err: err})
			mu.Unlock()
			return moved, err
		}
	}
	rm, rs := reviewMoved, reviewRestat
	reviewMoved, reviewRestat = rec(false, rm), rec(true, rs)
	t.Cleanup(func() { reviewMoved, reviewRestat = rm, rs })

	listMomentRetry(t, c, func(r *listMomentRig) string {
		w := r.w
		mu.Lock()
		looks = nil
		mu.Unlock()
		r.sf.Frame(time.Now())

		// the first load lands: frames only
		var cs *changeset.ChangeSet
		if _, ok := r.frames(60*time.Second, func() bool {
			if w.rv.load != nil && w.rv.load.ChangeSet != nil {
				cs = w.rv.load.ChangeSet
				return true
			}
			return false
		}); !ok {
			t.Fatalf("premise: no review load landed in 60 s (msg=%q)", w.Message())
		}
		landed := time.Now()
		premise, miss, rows := listMomentPremise(c, r.done, cs)
		if premise != "" {
			return premise
		}
		if !w.reviewShown() {
			t.Fatalf("premise: the review is not shown when the load lands (its look waits for it to be shown)")
		}
		t.Logf("the load landed clean and %s; rows:\n  %s", miss, strings.Join(rows, "\n  "))

		// then only frames, until the head says changed since loaded
		_, ok := r.frames(15*time.Second, func() bool { return strings.Contains(r.cov(), claim.ChangedShort) })
		took := time.Since(landed)
		mu.Lock()
		seen := append([]listMomentLook(nil), looks...)
		mu.Unlock()
		var lines []string
		by := "none"
		for _, l := range seen {
			lines = append(lines, fmt.Sprintf("%v after landing: %s stat=%v moved=%q err=%v", l.at.Sub(landed).Round(time.Millisecond), l.kind, l.stat, l.moved, l.err))
			if by == "none" && l.moved != "" && l.err == nil {
				by = fmt.Sprintf("%s (%s) naming %q", l.kind, map[bool]string{true: "Restat", false: "Moved"}[l.stat], l.moved)
			}
		}
		if w.rv.load == nil || w.rv.load.ChangeSet != cs {
			t.Errorf("the review shown is no longer the load that landed: something reloaded it")
		}
		if !ok {
			t.Errorf("15 s after a load clean on wrong rows landed, with only frames drawn, the head still says %q (rv.moved=%q). Looks:\n  %s",
				r.cov(), w.rv.moved, strings.Join(lines, "\n  "))
			return ""
		}
		t.Logf("changed since loaded in %v, by %s. Looks:\n  %s", took.Round(time.Millisecond), by, strings.Join(lines, "\n  "))
		return ""
	})
}

// listMomentRows is what a load shows ("old -> new" of each file), as the
// reviewer's fableRows.
func listMomentRows(cs *changeset.ChangeSet) (rows []string, old, new map[string]bool) {
	old, new = map[string]bool{}, map[string]bool{}
	for _, fc := range cs.Files {
		rows = append(rows, fmt.Sprintf("%v %q -> %q", fc.Status, fc.OldPath, fc.NewPath))
		if fc.OldPath != fc.NewPath && fc.OldPath != "" {
			old[fc.OldPath] = true
		}
		if fc.NewPath != "" {
			new[fc.NewPath] = true
		}
	}
	return rows, old, new
}

func listMomentNeed() int {
	if runtime.GOOS == "darwin" {
		return 3 // ls-files folders, untracked, and the case-kept listing
	}
	return 2
}

var (
	listMomentFolder = listMomentCase{
		files: map[string]string{
			"dir1/x.go": "package d\n\nvar X = 1\n",
			"dir1/y.go": "package d\n\nvar Y = 2\n",
			"keep.go":   "package keep\n",
		},
		first: `[ "$sub" = diff ] && [ $raw = 1 ]`, second: `[ "$sub" = ls-files ] && [ $others = 1 ]`, need: 2, change: `mv dir1 dir2`,
		wrong: func(old, new map[string]bool) string {
			for _, p := range []string{"dir1/x.go", "dir1/y.go"} {
				if !old[p] {
					return "shows " + p + " as unchanged though it is gone"
				}
			}
			return ""
		},
	}
	listMomentFile = listMomentCase{
		files: map[string]string{"a.go": "package a\n\nvar A = 1\n", "keep.go": "package keep\n"},
		first: `[ "$sub" = ls-files ] && [ $others = 1 ] && [ $ignored = 0 ]`, second: `[ "$sub" = diff ] && [ $raw = 1 ]`, need: listMomentNeed(),
		change: `mv a.go b.go`,
		wrong: func(old, new map[string]bool) string {
			if !new["b.go"] {
				return "shows nothing of b.go"
			}
			return ""
		},
	}
	listMomentNewThenRemove = listMomentCase{
		files: map[string]string{"a.go": "package a\n\nvar A = 1\n", "keep.go": "package keep\n"},
		first: `[ "$sub" = ls-files ] && [ $others = 1 ] && [ $ignored = 0 ]`, second: `[ "$sub" = diff ] && [ $raw = 1 ]`, need: listMomentNeed(),
		change: `printf 'package n\n' > new.go && rm a.go`,
		wrong: func(old, new map[string]bool) string {
			if !new["new.go"] {
				return "shows nothing of new.go"
			}
			return ""
		},
	}
	listMomentEditThenRemove = listMomentCase{
		files: map[string]string{"lib.go": "package lib\n\nvar L = 1\n", "z.go": "package z\n", "keep.go": "package keep\n"},
		first: `[ "$sub" = diff ] && [ $raw = 1 ] && [ $onlyD = 0 ]`, second: `[ "$sub" = diff ] && [ $raw = 1 ] && [ $onlyD = 1 ]`, need: 1,
		change: `printf 'var M = 2\n' >> lib.go && rm z.go`,
		wrong: func(old, new map[string]bool) string {
			if !new["lib.go"] {
				return "shows nothing of lib.go"
			}
			return ""
		},
	}
)

// The load's own look, when it lands.
func TestListMomentShownFolderRenamedBetweenListCalls(t *testing.T) {
	listMomentShown(t, listMomentFolder)
}
func TestListMomentShownFileRenamedBetweenListCalls(t *testing.T) { listMomentShown(t, listMomentFile) }
func TestListMomentShownNewFileThenRemovalBetweenListCalls(t *testing.T) {
	listMomentShown(t, listMomentNewThenRemove)
}
func TestListMomentShownEditThenRemovalBetweenDiffHalves(t *testing.T) {
	listMomentShown(t, listMomentEditThenRemove)
}
