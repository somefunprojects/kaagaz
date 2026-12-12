package claim

import (
	"strconv"
	"strings"
)

// The words for what a review built from git's own list can claim (ruling
// R104, amending R22 and R61): what git reports, not what the editor
// proved. review/gitlist puts them on its results; nothing else words them.

// AsGitReports is the limit of a list that came from git: git's index
// trusts file stats, skips ignored files, honours assume-unchanged and
// skip-worktree, and reads configuration an agent can write.
const AsGitReports = "the file list is as git reports it"

// NoCommits is said of a list made in a repository with no commit yet:
// every file is compared with nothing.
const NoCommits = "this repository has no commit yet: every file is listed as added or untracked"

// AttrsCut is said when git's attributes were read for only some listed
// files (its answer was cut at the output cap, or it failed): which files
// use a filter or have their text converted is then not all known.
const AttrsCut = "git's attributes were read for only some listed files"

// BlobsMissing is said when the clone lacks base blobs the line counts
// need (a partial clone, which the review never fetches into).
const BlobsMissing = "this clone lacks some base blobs (a partial clone): files whose blobs are missing have no line counts"

// AndMore ends a list cut at its cap: "and 12 more" when git's output was
// read to the end, "and at least 12 more" when the reading stopped first.
func AndMore(n int, atLeast bool) string {
	if atLeast {
		return "and at least " + strconv.Itoa(n) + " more"
	}
	return "and " + strconv.Itoa(n) + " more"
}

// Uncounted says n listed files have no line counts (git's output was cut
// before it gave them).
func Uncounted(n int) string {
	if n == 1 {
		return "1 listed file has no line counts"
	}
	return strconv.Itoa(n) + " listed files have no line counts"
}

func driverNames[T ~string](drivers []string, esc func(string) T) string {
	one := oneLine(esc)
	names := make([]string, len(drivers))
	for i, d := range drivers {
		names[i] = string(one(d))
	}
	return "git configuration names filter drivers (" + strings.Join(names, ", ") + ")"
}

func files(n int) string {
	if n == 1 {
		return "1 listed file uses one"
	}
	return strconv.Itoa(n) + " listed files use one"
}

// GitFilters is the one sentence for a repository whose configuration
// names filter drivers (a clean or process command git runs on file
// content). drivers are the drivers' names, escaped by esc; used is how
// many listed tracked files an attribute assigns to one of them (by the
// working or the base path), or -1 when that is not known. Such a file's
// base blob holds the filtered form (an LFS pointer, say), not the bytes
// on disk, and git compared it through the filter.
func GitFilters[T ~string](drivers []string, used int, esc func(string) T) T {
	head := driverNames(drivers, esc)
	switch {
	case used < 0:
		return T(head + "; which listed files use them is not known: git compared any that do through the filter")
	case used == 0:
		return T(head + "; no listed file uses one")
	case used == 1:
		return T(head + "; 1 listed file uses one: git compared it through the filter, and its base blob holds the filtered form, not the bytes on disk")
	}
	return T(head + "; " + files(used) + ": git compared them through the filter, and their base blobs hold the filtered form, not the bytes on disk")
}

// GitFiltersFailed replaces GitFilters when a required filter's command
// failed and git compared the files it filters by their bytes on disk
// (used as in GitFilters; -1 unknown).
func GitFiltersFailed[T ~string](drivers []string, used int, esc func(string) T) T {
	head := driverNames(drivers, esc) + "; a required filter failed, so git compared "
	switch {
	case used < 0:
		return T(head + "the listed files that use one by their bytes on disk, while their base blobs hold the filtered form")
	case used == 1:
		return T(head + "the 1 listed file that uses one by its bytes on disk, while its base blob holds the filtered form")
	}
	return T(head + "the " + strconv.Itoa(used) + " listed files that use one by their bytes on disk, while their base blobs hold the filtered form")
}
