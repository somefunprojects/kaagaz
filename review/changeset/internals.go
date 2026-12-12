package changeset

import (
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Internal is one entry of a .git unit where git keeps what it runs or
// obeys: config, config.worktree, hooks/ and info/, and the same inside each
// submodule's git directory under modules/. Path is below the unit, slashed;
// a directory's ends in "/".
type Internal struct {
	Path  string
	Size  int64
	MTime time.Time
}

// maxInternalsVisit bounds the entries Internals looks at in one unit.
const maxInternalsVisit = 2000

// Internals lists those entries of the .git unit at full by name, size and
// time only (ruling B-d: bytes inside .git are never read). It is a hint
// and best-effort: what cannot be listed is left out, a .git file (a linked
// worktree's) has none, and it never fails.
func Internals(b *gitobj.Budget, full string) (out []Internal) {
	if fi, err := diskguard.Lstat(full); err != nil || !fi.IsDir() {
		return nil
	}
	seen := 0
	queue := []string{""}
	for len(queue) > 0 && seen < maxInternalsVisit {
		dir := queue[0]
		queue = queue[1:]
		names, err := listDir(b, filepath.Join(full, filepath.FromSlash(dir)))
		if err != nil {
			continue
		}
		for _, name := range names {
			if seen++; seen > maxInternalsVisit {
				break
			}
			rel := path.Join(dir, name)
			fi, err := diskguard.Lstat(filepath.Join(full, filepath.FromSlash(rel)))
			if err != nil {
				continue
			}
			if watchedInternal(rel) {
				p := rel
				if fi.IsDir() {
					p += "/"
				}
				out = append(out, Internal{Path: p, Size: fi.Size(), MTime: fi.ModTime()})
			} else if fi.IsDir() && (name == "objects" || name == "refs" || name == "logs" || name == "lfs") {
				continue // large, and nothing git runs
			}
			if fi.IsDir() {
				queue = append(queue, rel)
			}
		}
	}
	return out
}

// watchedInternal reports whether rel, below a .git unit, is under hooks/
// or info/ or is a config or config.worktree, read below the innermost
// modules/<name> when there is one.
func watchedInternal(rel string) bool {
	parts := strings.Split(rel, "/")
	for i := len(parts) - 2; i >= 0; i-- {
		if parts[i] == "modules" {
			parts = parts[i+1:]
			break
		}
	}
	for i, part := range parts {
		switch {
		case part == "hooks" || part == "info":
			return true
		case (part == "config" || part == "config.worktree") && i == len(parts)-1:
			return true
		}
	}
	return false
}
