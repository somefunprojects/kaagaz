// Package posixpath normalizes and joins POSIX workspace paths without
// lexically collapsing ".." segments.
//
// In a remote workspace, the client cannot know which path components are
// symlinks on the remote machine. Calling path.Clean or filepath.Join on a
// path such as "escape/../secret.txt" or "inner/../target.txt" would collapse
// the ".." segment away before the remote server evaluates symlinks. Helpers in
// this package strip redundant slashes and "." segments while keeping every
// ".." segment intact so remote confinement always evaluates symlinks before
// "..".
package posixpath

import (
	"path"
	"path/filepath"
	"strings"
)

// Normalize cleans redundant slashes and "." segments from slash-separated
// path p without collapsing any ".." segment. When abs is true, the result
// begins with "/".
func Normalize(p string, abs bool) string {
	var parts []string
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." {
			continue
		}
		parts = append(parts, seg)
	}
	if abs {
		if len(parts) == 0 {
			return "/"
		}
		return "/" + strings.Join(parts, "/")
	}
	return strings.Join(parts, "/")
}

// HasDotDot reports whether slash-separated path p contains any ".." segment.
func HasDotDot(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// Rel converts raw (relative or absolute under root) into a workspace-relative
// POSIX path without lexically collapsing ".." segments.
//
// It rejects NUL bytes, empty paths (unless allowRoot is true), paths naming
// root itself (unless allowRoot is true), absolute paths outside root, and
// paths that lexically escape above root (such as "../x" or "a/../../x").
// Paths like "a/.." are preserved so the remote server evaluates symlink "a"
// before "..".
func Rel(root, raw string, allowRoot bool) (string, bool) {
	if strings.ContainsRune(raw, 0) {
		return "", false
	}
	if raw == "" {
		return "", allowRoot
	}
	cleanRoot := path.Clean(filepath.ToSlash(root))
	sp := filepath.ToSlash(raw)

	var rel string
	if strings.HasPrefix(sp, "/") {
		norm := Normalize(sp, true)
		if norm == cleanRoot {
			return "", allowRoot
		}
		prefix := cleanRoot + "/"
		if cleanRoot == "/" {
			prefix = "/"
		}
		if !strings.HasPrefix(norm, prefix) {
			return "", false
		}
		rel = strings.TrimPrefix(norm, prefix)
	} else {
		rel = Normalize(sp, false)
		if rel == "" {
			return "", allowRoot
		}
	}

	clean := path.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	if clean == "." && !HasDotDot(rel) {
		return "", allowRoot
	}
	return rel, true
}

// Join joins POSIX root and relative POSIX path rel without collapsing "..".
func Join(root, rel string) string {
	cleanRoot := path.Clean(filepath.ToSlash(root))
	rel = strings.TrimPrefix(filepath.ToSlash(rel), "/")
	if rel == "" {
		return cleanRoot
	}
	if cleanRoot == "/" {
		return "/" + rel
	}
	return cleanRoot + "/" + rel
}
