package lookup

import (
	"bufio"
	"bytes"
	"cmp"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/classify"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/fileid"
)

// goEnv is the External roots, real paths, each "" when unusable, and
// the Go version of the GOROOT: as the gopls that answered reports them
// (Answer), or a test's (SetGoEnv).
type goEnv struct{ goroot, gomodcache, version string }

// realRoot: a value is used only if non-empty, absolute and resolvable.
func realRoot(p string) string {
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	r, err := diskguard.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return r
}

// under: p lies below root by whole path components.
func under(p, root string) bool {
	return root != "" && strings.HasPrefix(p, root+string(filepath.Separator))
}

// external returns the realpath of a target under GOROOT or GOMODCACHE
// that is a regular file, below the root spelled as its directories spell
// it (a case-variant spelling on macOS is one file, one name).
func (e goEnv) external(p string) (string, bool) {
	real, err := diskguard.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	root := e.goroot
	if !under(real, root) {
		root = e.gomodcache
	}
	if !under(real, root) {
		return "", false
	}
	if n, err := fileid.New(root).Name(real); err == nil {
		real = filepath.Join(root, filepath.FromSlash(n))
	}
	fi, err := diskguard.Stat(real)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	return real, true
}

// external is the service's own roots' (tests).
func (s *service) external(p string) (string, bool) { return s.env.external(p) }

func externalHit(abs string, l Loc, e goEnv) Hit {
	h := index.Hit{Path: abs, Line: l.Line, Col: l.Col, Token: classify.TokenCode, Lang: "Go", Group: index.GroupCode, Text: diskLine(abs, l.Line)}
	return Hit{Hit: h, External: true, Unconverted: l.Unconverted, Lib: e.where(abs)}
}

// where is where abs (under a root) is from, in import-path words: a
// GOROOT file's package directory and the Go version ("net/http ·
// go1.25.1"), a module cache file's module@version and directory
// ("github.com/x/y@v1.2.3/sub", its escaped capitals restored). GOROOT
// first: a toolchain's GOROOT may lie inside the module cache.
func (e goEnv) where(abs string) string {
	dir := filepath.Dir(abs)
	switch {
	case dir == e.goroot || under(dir, e.goroot):
		rel, _ := filepath.Rel(e.goroot, dir)
		rel = filepath.ToSlash(rel)
		if p, ok := strings.CutPrefix(rel, "src/"); ok {
			rel = p
		} else if rel == "src" {
			rel = "std"
		}
		return rel + " · " + cmp.Or(e.version, "go")
	case under(dir, e.gomodcache):
		rel, _ := filepath.Rel(e.gomodcache, dir)
		return unescapeMod(filepath.ToSlash(rel))
	}
	return ""
}

// unescapeMod undoes the module cache's case escaping ("!x" is "X").
func unescapeMod(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '!' && i+1 < len(p) && p[i+1] >= 'a' && p[i+1] <= 'z' {
			b.WriteByte(p[i+1] - 'a' + 'A')
			i++
			continue
		}
		b.WriteByte(p[i])
	}
	return b.String()
}

// diskLine is line of the file at abs as read now ("" if unreadable).
func diskLine(abs string, line int) string {
	f, err := diskguard.Open(abs)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, workspace.MaxFile))
	return lineOf(b, line)
}

// lineOf returns the 1-based line of b without its line ending, cut to
// index.MaxExcerpt bytes.
func lineOf(b []byte, line int) string {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, workspace.MaxFile+1)
	for n := 1; sc.Scan(); n++ {
		if n == line {
			t := bytes.TrimRight(sc.Bytes(), "\r")
			if len(t) > index.MaxExcerpt {
				n := index.MaxExcerpt
				for n > 0 && !utf8.RuneStart(t[n]) {
					n--
				}
				t = t[:n]
			}
			return string(t)
		}
	}
	return ""
}
