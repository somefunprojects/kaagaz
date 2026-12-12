package changeset

import "strings"

// ignoredNamed reports whether p (a directory with its "/") is named in
// cs.Ignored, itself or under a folder named there.
func ignoredNamed(cs *ChangeSet, p string) bool {
	for _, x := range cs.Ignored {
		if x.Path == p || strings.HasSuffix(x.Path, "/") && strings.HasPrefix(p, x.Path) {
			return true
		}
	}
	return false
}

// statusOf is p's status in cs, with Ignored (no longer a row's status)
// for a path named in cs.Ignored, and 255 for a path absent from both.
func statusOf(cs *ChangeSet, p string) Status {
	if ignoredNamed(cs, p) {
		return Ignored
	}
	for _, f := range cs.Files {
		if f.Path() == p {
			return f.Status
		}
	}
	return 255
}

// nestedRow reports whether dir (with its "/") is one change saying it is
// its own git repository, not shown, and nothing below it is a change.
func nestedRow(cs *ChangeSet, dir string) bool {
	one := false
	for _, f := range cs.Files {
		switch {
		case f.Path() == dir:
			one = len(f.Changes) == 1 && f.Changes[0].Kind == KindUnexamined && f.Changes[0].Detail == NestedRepoDetail
		case strings.HasPrefix(f.Path(), dir):
			return false
		}
	}
	return one
}
