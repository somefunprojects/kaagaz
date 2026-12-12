package changeset

import (
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// Ignored paths are left out of a load, as git leaves them out of what it
// reports (rulings R104, R61 as amended): git's listing (Options.Git) names
// them, and a path an ignore rule matches and git does not track is not
// read, hashed or compared. It is named (IgnoredPath) so that the review can
// say how many paths it does not show; an ignored directory is named once,
// as a folder, and nothing below it is listed.

// IgnoredPath is a path a load left out because an ignore rule matches it
// and git does not track it.
type IgnoredPath struct {
	// Path is the path; a directory, whose content was not listed, ends in
	// "/".
	Path string
	// Group is the topmost ignored directory holding Path ("build/"), or
	// Path itself for such a directory, or "" for a file outside any
	// ignored directory.
	Group string
}

// NestedRepoDetail is the detail of a directory, absent from the base and
// from the index, that holds its own .git (a nested repository, a stale
// worktree, a submodule never registered): one change, never read inside,
// whatever it holds. It amends R22.3 ("nested repositories are directories
// of files") for untracked ones: git status shows such a directory as one
// entry too.
const NestedRepoDetail = "its own git repository; not shown"

// localRulesChangedSince reports whether a file of rules outside the tree
// (info/exclude, core.excludesFile) was modified after since, by its
// modification time alone (one stat each, following a symlink as git
// does; nothing is read), at the second (a commit's time is in seconds).
// A missing or unreadable one says nothing; a zero since says nothing.
// info/exclude no later than the repository's description file (within
// 2 s) is the one git init or clone wrote from its template: a clone made
// after the base commit does not count as a change.
func (src ignoreSources) localRulesChangedSince(since time.Time) bool {
	if since.IsZero() {
		return false
	}
	since = since.Truncate(time.Second)
	for _, p := range src.local {
		fi, err := diskguard.Stat(p)
		if err != nil || !fi.Mode().IsRegular() || !fi.ModTime().Truncate(time.Second).After(since) {
			continue
		}
		if p == src.info {
			if t, err := diskguard.Stat(src.template); err == nil && !fi.ModTime().After(t.ModTime().Add(2*time.Second)) {
				continue // the template's, as made
			}
		}
		return true
	}
	return false
}
