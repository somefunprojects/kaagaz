package gitlist

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"golang.org/x/text/unicode/norm"
)

// The one place this package looks at the disk itself (manager's ruling S,
// 2026-11-26): is a path the base has, and the index does not, there? A
// deleted row and a rename's source are asked; nothing is read or walked,
// one Lstat each, through internal/diskguard (R102: never on a UI
// thread; List runs off it, and each Lstat goes through the guard's
// Touch).

// statWorkers is the fixed pool that does the Lstats.
const statWorkers = 8

// onDisk reports which of paths (below the top) are on disk under that
// exact name as a file or a link (dangling or not): for those the base's
// file is there, untracked. It is onDiskNames with names compared in NFC
// on a Mac (whose disks find a name in either form) and byte for byte
// elsewhere.
func (l *Lister) onDisk(ctx context.Context, paths []string) (map[string]bool, error) {
	return l.onDiskNames(ctx, paths, runtime.GOOS == "darwin")
}

// onDiskNames decides from folder listings, not by looking a name up: a
// disk that ignores case (or normalization) would find "Foo.txt" when only
// "foo.txt" is there, and git, with core.ignorecase false, holds those as
// two paths. So every part of the path must be in its folder's listing
// under its own spelling (in NFC when nfc, never case-folded), each
// folder a real folder (a symbolic link to one is not: git does not
// follow it; bun's Zig→Rust change has such paths), and the last part a
// regular file or a link. A folder there is the hidden-folder case; a
// FIFO, socket or device is not a file git can track (the row stays
// Deleted, manager's ruling, round 4); none is ever opened. Each folder is
// listed once (internal/diskguard), whatever the number of paths in it; a
// fixed pool does the work off the caller's goroutine and stops at ctx's
// end or the call's time limit, and onDiskNames returns once every worker
// has ended.
func (l *Lister) onDiskNames(ctx context.Context, paths []string, nfc bool) (map[string]bool, error) {
	out := map[string]bool{}
	if len(paths) == 0 {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, l.opt.Timeout)
	defer cancel()
	start := time.Now()
	name := func(s string) string {
		if nfc {
			return norm.NFC.String(s)
		}
		return s
	}
	type listing struct {
		once  sync.Once
		types map[string]os.FileMode // entry name (NFC when nfc) -> type bits
	}
	var listings sync.Map // folder below top ("" for the top) -> *listing
	list := func(dir string) map[string]os.FileMode {
		v, _ := listings.LoadOrStore(dir, &listing{})
		ls := v.(*listing)
		ls.once.Do(func() {
			full := l.top
			if dir != "" {
				full += "/" + dir
			}
			ents, err := diskguard.ReadDir(full)
			if err != nil {
				return // no folder there (or unreadable): nothing in it counts
			}
			ls.types = make(map[string]os.FileMode, len(ents))
			for _, e := range ents {
				ls.types[name(e.Name())] = e.Type()
			}
		})
		return ls.types
	}
	split := func(p string) (string, string) {
		if i := strings.LastIndexByte(p, '/'); i >= 0 {
			return p[:i], p[i+1:]
		}
		return "", p
	}
	var dirs sync.Map // folder below top -> bool: a real folder, all the way up, spelled so
	var realDir func(d string) bool
	realDir = func(d string) bool {
		if d == "" {
			return true
		}
		if v, ok := dirs.Load(d); ok {
			return v.(bool)
		}
		parent, base := split(d)
		ok := realDir(parent)
		if ok {
			t, there := list(parent)[name(base)]
			ok = there && t&os.ModeDir != 0
		}
		dirs.Store(d, ok)
		return ok
	}
	found := make([]bool, len(paths))
	var next atomic.Int64
	var failed atomic.Value // error
	var wg sync.WaitGroup
	for range min(statWorkers, len(paths)) {
		wg.Add(1)
		safego.Go("gitlist lstat", func(_ string, r any, _ []byte) {
			failed.CompareAndSwap(nil, error(&Error{Kind: Failed, Call: "lstat", Exit: -1, Stderr: "internal error: " + anyString(r)}))
		}, func() {
			defer wg.Done()
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(paths) {
					return
				}
				dir, base := split(paths[i])
				if !realDir(dir) {
					continue
				}
				t, there := list(dir)[name(base)]
				found[i] = there && (t.IsRegular() || t&os.ModeSymlink != 0)
			}
		})
	}
	done := make(chan struct{})
	safego.Go("gitlist lstat wait", safego.Unowned, func() { wg.Wait(); close(done) })
	// Return only once every worker has ended (each looks at ctx before
	// each path, so a cancel ends them within one listing).
	<-done
	if err := ctxError(ctx, "lstat", start); err != nil {
		return nil, err
	}
	if v := failed.Load(); v != nil {
		return nil, v.(error)
	}
	for i, p := range paths {
		if found[i] {
			out[p] = true
		}
	}
	return out, nil
}

// stdinName is p as git is to read it on stdin: in NFC where git
// precomposes the names it reads from disk (core.precomposeunicode, a
// Mac), for it does not precompose what it reads on stdin. Every path
// read from disk that goes to git on stdin goes through here.
func (l *Lister) stdinName(ctx context.Context, p string) string {
	if !l.precomposes(ctx) {
		return p
	}
	return norm.NFC.String(p)
}

// precomposes: git precomposes the names it reads from disk here (macOS
// and core.precomposeunicode); one git config read, unless List's did.
func (l *Lister) precomposes(ctx context.Context) bool {
	l.precompose.once.Do(func() {
		if runtime.GOOS != "darwin" {
			return
		}
		_, _ = l.r.run(ctx, call{name: "git config", okExit: []int{1},
			args: []string{"config", "-z", "--type=bool", "core.precomposeunicode"}}, func(t *tokens) error {
			v, err := t.next()
			l.precompose.on = err == nil && strings.TrimSpace(v) == "true"
			return nil
		})
	})
	return l.precompose.on
}

// ignoredAmong is which of paths (on disk, not in the index) git's ignore
// rules match, by one `git check-ignore --stdin --no-index` (no index
// read: the paths are not in it, and a sparse index is left alone).
// check-ignore takes its paths as pathspecs and refuses
// --literal-pathspecs, so each goes in as "./path": a name like
// ":(glob)x" is then a name, not magic. git answers with the "./".
// A folder (a path ending in "/") goes in without its slash: git lstats
// it and tests it as a folder, as its own listing does; with the slash,
// out/* matches out/ itself ("*" matching nothing), though git does not
// ignore out/ and lists what it holds.
func (l *Lister) ignoredAmong(ctx context.Context, paths []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(paths) == 0 {
		return out, nil
	}
	var in []byte
	back := map[string][]string{} // the name sent -> the caller's paths
	for _, p := range paths {
		s := l.stdinName(ctx, strings.TrimSuffix(p, "/"))
		if back[s] == nil {
			in = append(append(append(in, "./"...), s...), 0)
		}
		back[s] = append(back[s], p)
	}
	res, err := l.r.run(ctx, call{name: "git check-ignore", stdin: in, okExit: []int{1}, notLiteral: true,
		args: []string{"check-ignore", "-z", "--stdin", "--no-index"}}, func(t *tokens) error {
		for {
			p, err := t.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			for _, o := range back[strings.TrimPrefix(p, "./")] {
				out[o] = true
			}
		}
	})
	if err == nil && res.over {
		err = &Error{Kind: BadOutput, Call: "git check-ignore", Detail: "its answer passed the output cap"}
	}
	return out, err
}
