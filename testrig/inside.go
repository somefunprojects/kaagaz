package testrig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// inside returns root joined with name, a slash-separated path from a
// scenario (a file section, or a FILE argument), when that path stays inside
// root: relative, no "..", not empty, and no existing symbolic link on the way
// that resolves outside root (a dangling one is refused), and no part named
// .git in any case (the loop's workspace repository is the rig's). Scenarios are data,
// possibly from an untrusted reviewer (R57), yet the rig writes and opens
// files by these names; every such name goes through here.
func inside(root, name string) (string, error) {
	n := filepath.FromSlash(name)
	if !filepath.IsLocal(n) {
		return "", fmt.Errorf("path %q is not inside the scenario's directory (absolute, .. or empty)", name)
	}
	if gitPart(n) {
		return "", fmt.Errorf("path %q names a .git directory (the rig's own metadata)", name)
	}
	rr, err := filepath.EvalSymlinks(root)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", err
		}
		rr = root // not made yet: nothing under it can be a link
	}
	cur := root
	for _, c := range strings.Split(n, string(filepath.Separator)) {
		cur = filepath.Join(cur, c)
		fi, err := os.Lstat(cur)
		if err != nil {
			break // absent: nothing below it exists either
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			continue
		}
		t, err := filepath.EvalSymlinks(cur)
		if err != nil {
			return "", fmt.Errorf("path %q: %s is a dangling link", name, cur)
		}
		if rel, err := filepath.Rel(rr, t); err != nil || !filepath.IsLocal(rel) {
			return "", fmt.Errorf("path %q: %s links outside the scenario's directory", name, cur)
		}
	}
	return filepath.Join(root, n), nil
}

// gitPart reports whether any part of the relative path n is .git, in any
// case (APFS and NTFS fold case).
func gitPart(n string) bool {
	for _, c := range strings.Split(n, string(filepath.Separator)) {
		if strings.EqualFold(c, ".git") {
			return true
		}
	}
	return false
}
