package gitlist

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// The review's own index.
//
// `git diff` against the working tree refreshes stat-dirty entries (same
// bytes, newer mtime): it re-hashes them, then writes .git/index under
// index.lock. --no-optional-locks and GIT_OPTIONAL_LOCKS=0 do not stop
// that write (Apple git 2.54, notes/experiments/racy-index-2026-12-04.md
// on branch t3/racy-index-review-probe), and an agent's `git commit` in
// that window fails with "index.lock exists". So every List writes a copy
// of the index into a temp folder of its own and runs all its git calls
// with GIT_INDEX_FILE set to the copy (guards): git refreshes and writes
// the copy, and the person's index and index.lock are never touched.
//
// A fresh copy for each List, removed when it returns; lists never share
// one, and nothing is kept between lists. The copy keeps the mtime of
// the index it came from: git calls an entry racy when its file's mtime
// is not older than the index file's, and re-reads such a file's bytes.
// A newer mtime would make git trust stat data the index does not vouch
// for (a file rewritten in the index's second with the same size would
// look unchanged).
//
// The cost, accepted: while files are stat-dirty (touched, same bytes)
// every list hashes them again (3.9k files: ~480 ms a list), where git's
// write of .git/index used to make the next list fast. The person's own
// next `git status` (or any git that writes the index) ends it.

// privateIndexKey carries the path of a List's index copy in its context;
// guards gives it to every call made under that context.
type privateIndexKey struct{}

// withPrivateIndex writes this List's copy of the index into a new temp
// folder and returns a context whose git calls use it, and a func that
// removes the folder. A context already done is its error (Timeout),
// before the index is read. With no index (a repository with no commit
// and nothing added) there is no copy either, which git reads as an
// empty index. The person's index is opened once and read whole; its
// mtime is taken from that open file, so an index replaced while we read
// gives the old or the new one whole, never a mix.
func (l *Lister) withPrivateIndex(ctx context.Context) (context.Context, func(), error) {
	if err := ctxError(ctx, "the copy of the index", time.Now()); err != nil {
		return nil, nil, err
	}
	tmp, err := ownTempDir()
	if err != nil {
		return nil, nil, indexCopyError(err)
	}
	path := tmp + "/index"
	if err := copyIndex(l.index, path); err != nil {
		os.RemoveAll(tmp)
		return nil, nil, indexCopyError(err)
	}
	return context.WithValue(ctx, privateIndexKey{}, path), func() { os.RemoveAll(tmp) }, nil
}

func copyIndex(src, dst string) error {
	f, err := diskguard.Open(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	body, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	// The folder is new and ours (MkdirTemp, mode 0700).
	if err := diskguard.WriteFile(dst, body, 0o600); err != nil {
		return err
	}
	return diskguard.Chtimes(dst, fi.ModTime(), fi.ModTime())
}

// ownTempDir is a new folder of our own for a temporary index, as an
// absolute path: git runs with -C top and would read a relative
// GIT_INDEX_FILE from there (a relative TMPDIR).
func ownTempDir() (string, error) {
	tmp, err := os.MkdirTemp("", "kaagaz-gitlist-")
	if err != nil {
		return "", err
	}
	abs, err := diskguard.Abs(tmp)
	if err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	return abs, nil
}

func indexCopyError(err error) error {
	return &Error{Kind: Failed, Call: "the copy of the index", Exit: -1, Stderr: err.Error(), err: err}
}

// indexPath is the absolute path of the working tree's index as git
// names it (`rev-parse --path-format=absolute --git-path index`:
// .git/index, or a linked worktree's own under .git/worktrees/).
// GIT_INDEX_FILE from whoever started us is not in the runner's
// environment (gitEnv), so this is the repository's own index.
func indexPath(ctx context.Context, r *runner) (string, error) {
	p, err := revParseLine(ctx, r, "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(p, "/") {
		return "", &Error{Kind: BadOutput, Call: "git rev-parse", Detail: "the index's path is not absolute"}
	}
	return p, nil
}
