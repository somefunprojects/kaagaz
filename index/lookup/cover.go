package lookup

import (
	"bufio"
	"bytes"
	"fmt"
	"go/build/constraint"
	"path"
	"strings"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// coverage counts the snapshot's Go files gopls does not load by rule
// (§5.5): build constraints false for build, testdata/ and _ or .
// directories, nested modules the root's go.work does not use. Any makes
// the result Partial, one note per rule.
func (s *service) coverage(snap *workspace.Snapshot, build string, res *Result) {
	sat := satisfier(build)
	uses := workUses(snap)
	var nBuild, nDir, nMod int
	for _, p := range snap.Paths() {
		if path.Ext(p) != ".go" {
			continue
		}
		mod, inMod := module(snap, p)
		switch {
		case skippedDir(p):
			nDir++
		case inMod && !uses[mod] && (uses != nil || mod != "."):
			nMod++
		default:
			src, _ := snap.Content(p)
			if !buildOK(p, src, sat) {
				nBuild++
			}
		}
	}
	res.NotCovered = nBuild + nDir + nMod
	if res.NotCovered == 0 {
		return
	}
	res.Partial = true
	if nBuild > 0 {
		if build == "" {
			res.Notes = append(res.Notes, fmt.Sprintf("gopls did not say its build configuration; %d files with build constraints not searched", nBuild))
		} else {
			res.Notes = append(res.Notes, fmt.Sprintf("gopls: %s only; %d files not searched", build, nBuild))
		}
	}
	if nDir > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d files in testdata/ or _ or . directories not searched", nDir))
	}
	if nMod > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d files in nested modules outside go.work not searched", nMod))
	}
}

func skippedDir(p string) bool {
	parts := strings.Split(p, "/")
	for _, d := range parts[:len(parts)-1] {
		if d == "testdata" || strings.HasPrefix(d, "_") || strings.HasPrefix(d, ".") {
			return true
		}
	}
	return false
}

// module is the directory of the nearest go.mod above p.
func module(snap *workspace.Snapshot, p string) (string, bool) {
	for d := path.Dir(p); ; d = path.Dir(d) {
		if _, ok := snap.Files[path.Join(d, "go.mod")]; ok {
			return d, true
		}
		if d == "." {
			return "", false
		}
	}
}

// workUses reads the root go.work's use directives (cleaned, relative);
// nil without a go.work.
func workUses(snap *workspace.Snapshot) map[string]bool {
	src, ok := snap.Content("go.work")
	if !ok {
		return nil
	}
	uses := map[string]bool{}
	block := false
	sc := bufio.NewScanner(bytes.NewReader(src))
	for sc.Scan() {
		l := sc.Text()
		if i := strings.Index(l, "//"); i >= 0 {
			l = l[:i]
		}
		f := strings.Fields(l)
		switch {
		case len(f) == 0:
		case block && f[0] == ")":
			block = false
		case block:
			uses[path.Clean(strings.Trim(f[0], `"`))] = true
		case f[0] == "use" && len(f) >= 2 && f[1] == "(":
			block = true
		case f[0] == "use" && len(f) >= 2:
			uses[path.Clean(strings.Trim(f[1], `"`))] = true
		}
	}
	return uses
}

// satisfier: the tags true for gopls's view, from Build
// ("GOOS/GOARCH[ tags=a,b]"); nil when unknown.
func satisfier(build string) func(string) bool {
	f := strings.Fields(build)
	if len(f) == 0 {
		return nil
	}
	goos, goarch, ok := strings.Cut(f[0], "/")
	if !ok {
		return nil
	}
	tags := map[string]bool{goos: true, goarch: true, "gc": true, "cgo": true}
	if unixOS[goos] {
		tags["unix"] = true
	}
	for _, x := range f[1:] {
		if v, ok := strings.CutPrefix(x, "tags="); ok {
			for _, t := range strings.Split(v, ",") {
				tags[t] = true
			}
		}
	}
	return func(t string) bool { return tags[t] || strings.HasPrefix(t, "go1.") }
}

// buildOK: p's file-name suffix and //go:build line hold under sat; with
// sat nil, only unconstrained files do.
func buildOK(p string, src []byte, sat func(string) bool) bool {
	name := strings.TrimSuffix(path.Base(p), ".go")
	name = strings.TrimSuffix(name, "_test")
	parts := strings.Split(name, "_")
	var sufOS, sufArch string
	if n := len(parts); n >= 2 {
		switch {
		case n >= 3 && knownOS[parts[n-2]] && knownArch[parts[n-1]]:
			sufOS, sufArch = parts[n-2], parts[n-1]
		case knownOS[parts[n-1]]:
			sufOS = parts[n-1]
		case knownArch[parts[n-1]]:
			sufArch = parts[n-1]
		}
	}
	expr := buildLine(src)
	if sat == nil {
		return sufOS == "" && sufArch == "" && expr == nil
	}
	if sufOS != "" && !sat(sufOS) || sufArch != "" && !sat(sufArch) {
		return false
	}
	return expr == nil || expr.Eval(sat)
}

// buildLine finds the //go:build line in the header (before the package
// clause).
func buildLine(src []byte) constraint.Expr {
	sc := bufio.NewScanner(bytes.NewReader(src))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(l, "package ") || strings.HasPrefix(l, "package\t") {
			return nil
		}
		if constraint.IsGoBuild(l) {
			if e, err := constraint.Parse(l); err == nil {
				return e
			}
		}
	}
	return nil
}

// The GOOS and GOARCH names of go/build (Go 1.26), for file-name suffixes.
var knownOS = set("aix android darwin dragonfly freebsd hurd illumos ios js linux nacl netbsd openbsd plan9 solaris wasip1 windows zos")
var knownArch = set("386 amd64 amd64p32 arm armbe arm64 arm64be loong64 mips mipsle mips64 mips64le mips64p32 mips64p32le ppc ppc64 ppc64le riscv riscv64 s390 s390x sparc sparc64 wasm")
var unixOS = set("aix android darwin dragonfly freebsd hurd illumos ios linux netbsd openbsd solaris")

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Fields(s) {
		m[f] = true
	}
	return m
}
