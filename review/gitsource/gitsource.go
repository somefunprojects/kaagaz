// Package gitsource is git's list (review/gitlist) as the review's source
// of changes (changeset.Options.Git, R117 B piece 3): changeset starts no
// program and gitlist cannot import changeset, so the two meet here.
package gitsource

import (
	"context"
	"errors"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitlist"
)

// Git is git's list for changeset.Options.Git.
var Git changeset.GitList = source{}

type source struct{}

// List runs git's list and, with ignored, its listing of ignored paths,
// side by side.
func (source) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	l, err := gitlist.New(ctx, dir, gitlist.Options{})
	if err != nil {
		return nil, err
	}
	defer l.Close()
	seen.Lock()
	seen.at[dir] = [2]string{l.Top(), l.Prefix()}
	seen.Unlock()
	var ign []string
	var cut bool
	var groups map[string]string
	var ierr error
	done := make(chan struct{})
	if !ignored {
		close(done)
	} else {
		safego.Go("gitsource ignored", func(_ string, r any, _ []byte) { ierr = errPanic{r}; close(done) }, func() {
			ign, cut, ierr = l.Ignored(ctx)
			if ierr == nil {
				groups, _ = l.IgnoredGroups(ctx, ign) // none: each path its own group, as before
			}
			close(done)
		})
	}
	res, err := l.List(ctx, base)
	<-done
	if treeChanged(err) {
		return nil, changed{err}
	}
	if err != nil {
		return nil, err
	}
	wl := &changeset.WorkList{More: res.More, IgnoredCut: cut, IgnoredFailed: ierr != nil, Notes: res.Notes, Unconfirmed: res.Unconfirmed, Filters: res.FilterSentence(), FilterDrivers: res.Filters.Configured(), HooksPath: res.HooksPath, Settings: res.Settings}
	wl.IgnoredGroups = map[string]string{}
	prefix := l.Prefix()
	rel := func(p string) (string, bool) {
		if !strings.HasPrefix(p, prefix) || p == prefix {
			return "", false
		}
		return p[len(prefix):], true
	}
	for _, p := range ign {
		if r, ok := rel(p); ok {
			wl.Ignored = append(wl.Ignored, r)
			if g, ok := rel(groups[p]); ok {
				wl.IgnoredGroups[r] = g
			}
		}
	}
	untracked := slices.Clone(res.Untracked)
	slices.Sort(untracked)
	folder := func(w *changeset.WorkRow, dir string) {
		w.Status = changeset.WorkFolder
		i, _ := slices.BinarySearch(untracked, dir)
		for ; i < len(untracked) && strings.HasPrefix(untracked[i], dir); i++ {
			if fr, ok := rel(untracked[i]); ok && untracked[i] != dir {
				w.Files = append(w.Files, fr)
			}
		}
	}
	for _, r := range res.Rows {
		w := changeset.WorkRow{Path: r.Rel, BaseID: r.BaseID, WorkID: r.WorkID, Mode: r.NewMode, Converts: r.Converts, LineEnds: r.LineEnds, Score: r.Score}
		switch {
		case (r.Rel == "" || r.Rel == "./") && r.Status == gitlist.Untracked && r.IsDir():
			// the root itself untracked (a new folder, or no commit,
			// confined to it): its files are the folder's, Path ""
			w.Path = ""
			folder(&w, r.Path)
		case r.Rel == "" || r.Rel == "./":
			if r.Status == gitlist.Renamed && r.OldRel != "" { // moved out of the root: gone from it
				wl.Rows = append(wl.Rows, changeset.WorkRow{Path: r.OldRel, Status: changeset.WorkDeleted, BaseID: r.BaseID})
			}
			continue
		case r.Status == gitlist.Deleted:
			w.Status = changeset.WorkDeleted
		case r.Submodule():
			w.Status = changeset.WorkSubmodule
		case r.Nested:
			w.Status = changeset.WorkNested
		case r.Status == gitlist.Untracked && r.IsDir():
			folder(&w, r.Path)
		case r.Status == gitlist.Untracked:
			w.Status = changeset.WorkUntracked
		default:
			w.Status = changeset.WorkChanged
			if r.Status == gitlist.Renamed {
				w.OldPath = r.OldRel // "" when it came from outside the root: added here
			}
		}
		wl.Rows = append(wl.Rows, w)
	}
	for _, p := range res.Hollow {
		if r, ok := rel(p); ok {
			wl.Hollow = append(wl.Hollow, r)
		}
	}
	for _, p := range res.CaseOnly {
		if r, ok := rel(p); ok {
			wl.CaseOnly = append(wl.CaseOnly, r)
		}
	}
	for _, d := range slices.Sorted(maps.Keys(res.Unreadable)) {
		if r, ok := rel(d); ok {
			why := res.Unreadable[d] // the OS's words ("Permission denied"), as the walk's
			if why != "" {
				why = strings.ToLower(why[:1]) + why[1:]
			}
			wl.Rows = append(wl.Rows, changeset.WorkRow{Path: r, Status: changeset.WorkUnreadable, Detail: why})
		}
	}
	return wl, nil
}

// seen holds, by root, the top and prefix the last List found: the
// calls after a load (a save's) skip asking git for them again.
var seen = struct {
	sync.Mutex
	at map[string][2]string
}{at: map[string][2]string{}}

func open(ctx context.Context, dir string) (*gitlist.Lister, error) {
	seen.Lock()
	at, ok := seen.at[dir]
	seen.Unlock()
	if ok {
		return gitlist.NewAt(ctx, dir, at[0], at[1], gitlist.Options{})
	}
	return gitlist.New(ctx, dir, gitlist.Options{})
}

// Hash asks git for the blob ids of files below dir.
func (source) Hash(ctx context.Context, dir string, paths []string) ([]string, error) {
	l, err := open(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	top := make([]string, len(paths))
	for i, p := range paths {
		top[i] = l.Prefix() + p
	}
	return l.Hash(ctx, top)
}

// Converts asks git whether it changes the bytes of each file below dir
// on their way in (attributes and config: no filter is run).
func (source) Converts(ctx context.Context, dir string, paths []string) ([]bool, error) {
	l, err := open(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	top := make([]string, len(paths))
	for i, p := range paths {
		top[i] = l.Prefix() + p
	}
	conv, _, err := l.Conversions(ctx, top)
	return conv, err
}

// Submodules asks git status about the submodules at paths below dir.
func (source) Submodules(ctx context.Context, dir string, paths []string) (map[string]string, error) {
	l, err := gitlist.New(ctx, dir, gitlist.Options{}) // its private index copy needs the index's path
	if err != nil {
		return nil, err
	}
	defer l.Close()
	top := make([]string, len(paths))
	for i, p := range paths {
		top[i] = l.Prefix() + p
	}
	got, err := l.Submodules(ctx, top)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for p, said := range got {
		out[strings.TrimPrefix(p, l.Prefix())] = said
	}
	return out, nil
}

// Repos asks git which of the folders at paths below dir it takes for
// repositories of their own, or leaves out by its ignore rules.
func (source) Repos(ctx context.Context, dir string, paths []string) (map[string]bool, error) {
	l, err := open(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	top := make([]string, len(paths))
	for i, p := range paths {
		top[i] = l.Prefix() + p + "/"
	}
	got, err := l.Repos(ctx, top)
	out := map[string]bool{}
	for p, no := range got {
		if no {
			out[strings.TrimSuffix(strings.TrimPrefix(p, l.Prefix()), "/")] = true
		}
	}
	return out, err
}

type errPanic struct{ r any }

func (e errPanic) Error() string { return "git's ignored listing: internal error" }

// treeChanged reports whether git's list failed on a file of the working
// tree that changed under it (changeset.ErrTreeChanged): git (Kind Failed,
// never a Timeout: ours, or NotRepo: the folder) said, on any line of its
// error output (warnings come first), "fatal: stat '<path>'"
// with ENOENT or ENOTDIR (the file removed, or a folder above it), or "short
// read while indexing" (rewritten shorter), or died by SIGBUS (a file
// truncated under its mmap). The words are git's and the C library's,
// untranslated: git runs under LC_ALL=C (review/gitguard). "cannot change
// to" (the folder gone: NotRepo), "index file open failed" (a broken index)
// and "Permission denied" are real failures and do not match.
func treeChanged(err error) bool {
	var e *gitlist.Error
	if !errors.As(err, &e) || e.Kind != gitlist.Failed {
		return false
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGBUS {
			return true
		}
	}
	for line := range strings.SplitSeq(e.Output, "\n") { // any line: git warns first
		line = strings.TrimSpace(line)
		gone := strings.HasPrefix(line, "fatal: stat '") &&
			(strings.HasSuffix(line, "': No such file or directory") || strings.HasSuffix(line, "': Not a directory"))
		if gone || strings.HasPrefix(line, "error: short read while indexing") {
			return true
		}
	}
	return false
}

// changed is git's error, its words unchanged, matching
// changeset.ErrTreeChanged.
type changed struct{ error }

func (c changed) Is(target error) bool { return target == changeset.ErrTreeChanged }
func (c changed) Unwrap() error        { return c.error }
