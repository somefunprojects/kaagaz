package changeset

import (
	"path"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/review/gitobj"
	"golang.org/x/text/unicode/norm"
)

// Ignore rules decide what a load leaves out (R104: the review shows what
// git reports; skipignored.go): a path they match that git does not track
// is not walked, read or compared, only named (ChangeSet.Ignored), and the
// review counts the names on one line. The rules are taken from the
// .gitignore files the walk reads (each directory's before its entries)
// and git's own sources outside the tree (info/exclude, core.excludesFile:
// ignoresrc.go). The agent under review can write them: the worst a rule
// can do is move a new file from a row to the count.
//
// The matcher follows gitignore's documented rules (last matching pattern
// wins, nearer files win, then info/exclude, then core.excludesFile; "!"
// negates, a trailing "/" matches directories only, a pattern with a slash
// is anchored, "**"; core.ignorecase folds ASCII case). It is our own
// implementation, checked against git check-ignore (zz_ignoresrc_test.go):
// where it differs from git, a label differs.

type ignorePattern struct {
	source  string // as shown: ".gitignore", "src/.gitignore", ".git/info/exclude", ...
	line    int
	text    string // the pattern as written
	glob    string
	negate  bool
	dirOnly bool
	// anchored: the glob is matched against the path relative to base;
	// otherwise against the last path element only.
	anchored bool
	base     string // directory of the ignore file, "" for the top
}

type ignoreMatcher struct {
	perDir map[string][]ignorePattern // .gitignore of each directory
	global []ignorePattern            // core.excludesFile, then info/exclude: the last match wins
	above  []ignoreList               // .gitignore files above the walked directory, deepest first
	fold   bool                       // core.ignorecase: ASCII case is ignored
	nfc    bool                       // core.precomposeUnicode: names are composed before matching
	prefix string                     // the walked directory below the top, "" or ending in "/"
	notes  []string                   // sources skipped, one line each
	memo   map[string]ignoreResult    // directory -> whether it is ignored
	kids   map[string][]string        // directory -> its memoized subdirectories, so Add forgets a subtree in its size
	b      *gitobj.Budget
	steps  int64
	// ops counts the matcher's work whatever the budget: pattern tests,
	// verdicts asked and forgotten, bytes of rules parsed. Growth tests
	// compare it per input across sizes (load-independent, unlike a clock).
	ops int64
	off bool // the work limit was passed: nothing more is labelled
}

// Limits of the ignore matcher. It only labels, so its work is cut off
// early: past maxIgnoreSteps nothing more is labelled ignored and the
// load's budget is marked used up, which the change set reports.
const (
	maxIgnoreSteps   = 1 << 31
	maxIgnorePattern = 1024 // a longer pattern line is not a pattern
)

// spend charges matcher work to its own limit and to the load's budget.
func (m *ignoreMatcher) spend(n int64) bool {
	m.ops += n
	if m.off {
		return false
	}
	m.steps += n
	if m.steps > maxIgnoreSteps {
		m.b.Exhaust()
	}
	if m.b.Spend(n) != nil {
		m.off = true
	}
	return !m.off
}

type ignoreResult struct {
	ignored bool
	rule    string
}

// maxIgnoreFile bounds an ignore file; a larger one is not read.
const maxIgnoreFile = 4 << 20

func parseIgnore(data []byte, source, base string) []ignorePattern {
	var out []ignorePattern
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if i == 0 {
			line = strings.TrimPrefix(line, "\xef\xbb\xbf")
		}
		line = trimTrailingSpaces(line)
		if line == "" || line[0] == '#' || len(line) > maxIgnorePattern {
			continue
		}
		p := ignorePattern{source: source, line: i + 1, text: line, base: base}
		if line[0] == '!' {
			p.negate = true
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			p.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if strings.Contains(line, "/") {
			p.anchored = true
			line = strings.TrimPrefix(line, "/")
		}
		if line == "" {
			continue
		}
		p.glob = line
		out = append(out, p)
	}
	return out
}

// trimTrailingSpaces drops the spaces ending line unless the first of them
// is escaped, as git's trim_trailing_spaces: a backslash escapes the byte
// after it ("\\ " is an escaped backslash and a space that goes), and a
// line ending in a lone backslash is kept whole.
func trimTrailingSpaces(line string) string {
	last := -1
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			if last < 0 {
				last = i
			}
		case '\\':
			i++
			if i >= len(line) {
				return line
			}
			last = -1
		default:
			last = -1
		}
	}
	if last >= 0 {
		return line[:last]
	}
	return line
}

// newIgnoreMatcher parses the .gitignore files the walk read, by the
// directory holding each ("" for the top), with git's sources outside the
// tree read from src.
func newIgnoreMatcher(b *gitobj.Budget, files map[string][]byte, src ignoreSources, prefix string) *ignoreMatcher {
	m := &ignoreMatcher{perDir: map[string][]ignorePattern{}, memo: map[string]ignoreResult{}, kids: map[string][]string{}, b: b,
		global: src.global, above: src.above, fold: src.fold, nfc: src.nfc, notes: src.notes}
	if prefix = strings.Trim(prefix, "/"); prefix != "" {
		m.prefix = prefix + "/"
	}
	for dir, data := range files {
		m.add(dir, data)
	}
	return m
}

// forget drops the memoized verdicts of the directories below dir (not
// dir's own: its .gitignore governs its entries, not itself). The work is
// the number of verdicts dropped, so a walk that adds every directory's
// file costs time linear in the directories (review: scanning the whole
// memo per Add was quadratic).
func (m *ignoreMatcher) forget(dir string) {
	dir = m.norm(dir) // memo and kids are keyed by the composed spelling, as perDir
	if dir == "" {
		clear(m.memo)
		clear(m.kids)
		return
	}
	stack := m.kids[dir]
	delete(m.kids, dir)
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		m.ops++
		delete(m.memo, d)
		stack = append(stack, m.kids[d]...)
		delete(m.kids, d)
	}
}

// add records the .gitignore of dir.
func (m *ignoreMatcher) add(dir string, data []byte) {
	if dir == "." {
		dir = ""
	}
	m.ops += int64(len(data)/64 + 1)
	m.perDir[m.norm(dir)] = parseIgnore(data, path.Join(dir, ".gitignore"), m.norm(dir))
}

// norm is the spelling of a walked name the patterns are matched against:
// composed (NFC) when git composes names (core.precomposeUnicode on macOS).
func (m *ignoreMatcher) norm(p string) string {
	if !m.nfc {
		return p
	}
	for i := 0; i < len(p); i++ {
		if p[i] >= 0x80 {
			return norm.NFC.String(p)
		}
	}
	return p
}

// matchList returns the verdict of the last pattern of ps matching p.
func (m *ignoreMatcher) matchList(ps []ignorePattern, p string, isDir bool) (ignorePattern, bool) {
	for i := len(ps) - 1; i >= 0; i-- {
		if !m.spend(1) {
			return ignorePattern{}, false
		}
		x := ps[i]
		if x.dirOnly && !isDir {
			continue
		}
		rel := p
		if x.base != "" {
			var ok bool
			if rel, ok = strings.CutPrefix(p, x.base+"/"); !ok {
				continue
			}
		}
		var ok bool
		var steps int64
		if x.anchored {
			ok, steps = wildmatchSteps(x.glob, rel, true, m.fold)
		} else {
			ok, steps = wildmatchSteps(x.glob, path.Base(rel), false, m.fold)
		}
		if !m.spend(steps) {
			return ignorePattern{}, false
		}
		if ok {
			return x, true
		}
	}
	return ignorePattern{}, false
}

// matchOutside matches p (relative to the walked directory) against the
// patterns kept relative to the top: the .gitignore files above the walked
// directory (deeper first), then info/exclude and core.excludesFile.
func (m *ignoreMatcher) matchOutside(p string, isDir bool) (ignorePattern, bool) {
	for _, l := range m.above {
		if x, ok := m.matchList(l.pats, m.prefix+p, isDir); ok {
			return x, true
		}
	}
	if len(m.global) == 0 {
		return ignorePattern{}, false
	}
	return m.matchList(m.global, m.prefix+p, isDir)
}

// self reports whether the rules themselves ignore p, its parents aside.
func (m *ignoreMatcher) self(p string, isDir bool) ignoreResult {
	p = m.norm(p)
	for d := path.Dir(p); ; d = path.Dir(d) {
		if d == "." {
			d = ""
		}
		if x, ok := m.matchList(m.perDir[d], p, isDir); ok {
			return ignoreResult{!x.negate, x.source + ":" + strconv.Itoa(x.line) + ":" + x.text}
		}
		if d == "" {
			break
		}
	}
	if x, ok := m.matchOutside(p, isDir); ok {
		return ignoreResult{!x.negate, x.source + ":" + strconv.Itoa(x.line) + ":" + x.text}
	}
	return ignoreResult{}
}

// root reports whether a directory above the walked one (between the top
// and it) is ignored, by the .gitignore files above it, info/exclude or
// core.excludesFile.
func (m *ignoreMatcher) root() ignoreResult {
	if m.prefix == "" {
		return ignoreResult{}
	}
	if r, ok := m.memo["\x00root"]; ok {
		return r
	}
	var r ignoreResult
	parts := strings.Split(strings.TrimSuffix(m.prefix, "/"), "/")
	saved := m.prefix
	m.prefix = ""
	for i := 1; i <= len(parts) && !r.ignored; i++ {
		if x, ok := m.matchOutside(m.norm(strings.Join(parts[:i], "/")), true); ok {
			r = ignoreResult{!x.negate, x.source + ":" + strconv.Itoa(x.line) + ":" + x.text}
		}
	}
	m.prefix = saved
	m.memo["\x00root"] = r
	return r
}

// dir reports whether directory d is ignored, by itself or by a parent.
func (m *ignoreMatcher) dir(d string) ignoreResult {
	if d == "" || d == "." {
		return m.root()
	}
	// Every key into memo, kids and perDir is the composed spelling (norm),
	// so a name spelled NFD in one call and NFC in another is one directory.
	d = m.norm(d)
	m.ops++
	if r, ok := m.memo[d]; ok {
		return r
	}
	r := m.dir(path.Dir(d))
	if !r.ignored {
		r = m.self(d, true)
	}
	m.memo[d] = r
	parent := path.Dir(d)
	if parent == "." {
		parent = ""
	}
	m.kids[parent] = append(m.kids[parent], d)
	return r
}

// file reports whether the file (or other non-directory) p is ignored.
func (m *ignoreMatcher) file(p string) ignoreResult {
	if r := m.dir(path.Dir(p)); r.ignored {
		return r
	}
	return m.self(p, false)
}

// wildmatchSteps is git's wildmatch, also returning the work done. The match is
// a search over (position in pat, position in name); a position pair that
// failed once is not tried again, so the work is at most len(pat)*len(name)
// pairs however many stars the pattern has (review 4: without that memory,
// k stars against n equal letters cost about C(n, k)). With fold, ASCII
// letters match either case, as git's WM_CASEFOLD (core.ignorecase).
func wildmatchSteps(pat, name string, pathname, fold bool) (bool, int64) {
	var steps int64
	var failed []uint64 // bit (pi*(len(name)+1) + ni): that pair cannot match
	width := len(name) + 1
	if strings.Count(pat, "*") > 1 {
		failed = make([]uint64, ((len(pat)+1)*width+63)/64)
	}
	var m func(pi, ni int) bool
	m = func(pi, ni int) bool {
		key := pi*width + ni
		if failed != nil {
			if failed[key/64]&(1<<(key%64)) != 0 {
				return false
			}
		}
		ok := func() bool {
			for pi < len(pat) {
				steps++
				switch pat[pi] {
				case '*':
					j := pi
					for j < len(pat) && pat[j] == '*' {
						j++
					}
					// "**" is special only as a whole element: at the start or
					// after "/", and at the end or before "/" (git's wildmatch;
					// "d/a**" is "d/a*"). Glued to other text it is a star.
					if pathname && j-pi >= 2 && (pi == 0 || pat[pi-1] == '/') {
						if j == len(pat) {
							return true // a trailing "/**" or a lone "**" matches everything
						}
						if pat[j] == '\\' && j+1 < len(pat) && pat[j+1] == '/' {
							// "**\/": git takes it as "**/" but without the
							// zero-element case: any text, then a "/".
							for k := ni; k < len(name); k++ {
								if name[k] == '/' && m(j, k) {
									return true
								}
							}
							return false
						}
						if pat[j] == '/' {
							// "**/": zero or more leading elements.
							for k := ni; ; {
								if m(j+1, k) {
									return true
								}
								i := strings.IndexByte(name[k:], '/')
								if i < 0 {
									return false
								}
								k += i + 1
							}
						}
						// "**" glued to other text is an ordinary star.
					}
					if j == len(pat) {
						return !pathname || !strings.Contains(name[ni:], "/")
					}
					for k := ni; ; k++ {
						if m(j, k) {
							return true
						}
						if k >= len(name) || pathname && name[k] == '/' {
							return false
						}
					}
				case '?':
					if ni >= len(name) || pathname && name[ni] == '/' {
						return false
					}
					pi, ni = pi+1, ni+1
				case '[':
					if ni >= len(name) || pathname && name[ni] == '/' {
						return false
					}
					ok, rest, valid := matchClass(pat[pi:], name[ni], fold)
					if !valid {
						return false // git: an unclosed "[" matches nothing
					}
					if !ok {
						return false
					}
					pi, ni = len(pat)-len(rest), ni+1
				default:
					escaped := pat[pi] == '\\'
					if escaped {
						if pi+1 == len(pat) {
							return false // git: a trailing backslash matches nothing
						}
						pi++
					}
					if ni >= len(name) {
						return false
					}
					// With fold git lowers the name's byte and the pattern's,
					// but not an escaped one: "\\A" then matches nothing.
					if tc, pc := name[ni], pat[pi]; fold {
						if tc >= 'A' && tc <= 'Z' {
							tc += 32
						}
						if !escaped && pc >= 'A' && pc <= 'Z' {
							pc += 32
						}
						if tc != pc {
							return false
						}
					} else if tc != pc {
						return false
					}
					// "/**" at the end matches everything below.
					if pathname && pat[pi] == '/' && pat[pi+1:] == "**" {
						return len(name)-ni > 1
					}
					pi, ni = pi+1, ni+1
				}
			}
			return ni == len(name)
		}()
		if !ok && failed != nil {
			failed[key/64] |= 1 << (key % 64)
		}
		return ok
	}
	return m(0, 0), steps
}

var posixClasses = map[string]func(c byte) bool{
	"alnum": func(c byte) bool { return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z' },
	"alpha": func(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' },
	"blank": func(c byte) bool { return c == ' ' || c == '\t' },
	"cntrl": func(c byte) bool { return c < 0x20 || c == 0x7f },
	"digit": func(c byte) bool { return c >= '0' && c <= '9' },
	"graph": func(c byte) bool { return c > 0x20 && c < 0x7f },
	"lower": func(c byte) bool { return c >= 'a' && c <= 'z' },
	"print": func(c byte) bool { return c >= 0x20 && c < 0x7f },
	"punct": func(c byte) bool {
		return c > 0x20 && c < 0x7f && !(c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z')
	},
	"space":  func(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' },
	"upper":  func(c byte) bool { return c >= 'A' && c <= 'Z' },
	"xdigit": func(c byte) bool { return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f' },
}

// matchClass matches c against the bracket expression at the start of pat
// and returns the pattern after it; valid is false if pat has no closing
// bracket (git then matches nothing). It follows git's wildmatch: a member
// is a byte, an escaped byte, a range lo-hi, or [:name:] (found by the
// first "]"; an unknown name matches nothing, a "[:" without ":]" is a
// plain "["). With fold, c is taken in lower case and a range also matches
// its upper case; single members are compared as written, so with
// core.ignorecase "[A]" matches neither "a" nor "A", as in git.
func matchClass(pat string, c byte, fold bool) (ok bool, rest string, valid bool) {
	if fold && c >= 'A' && c <= 'Z' {
		c += 32
	}
	isLower := c >= 'a' && c <= 'z'
	i := 1
	neg := false
	if i < len(pat) && (pat[i] == '!' || pat[i] == '^') {
		neg = true
		i++
	}
	abort := false
	for first := true; i < len(pat); first = false {
		if pat[i] == ']' && !first {
			if abort {
				return false, pat[i+1:], true
			}
			return ok != neg, pat[i+1:], true
		}
		if pat[i] == '[' && i+1 < len(pat) && pat[i+1] == ':' {
			end := strings.IndexByte(pat[i+2:], ']')
			if end < 0 {
				return false, "", false
			}
			if end >= 1 && pat[i+2+end-1] == ':' {
				name := pat[i+2 : i+2+end-1]
				switch f := posixClasses[name]; {
				case f == nil:
					abort = true // git: a malformed class matches nothing
				case name == "upper":
					ok = ok || f(c) || fold && isLower
				default:
					ok = ok || f(c)
				}
				i += 2 + end + 1
				continue
			}
			// No ":]": the "[" is a member like any other.
		}
		lo := pat[i]
		if lo == '\\' {
			if i+1 >= len(pat) {
				return false, "", false
			}
			i++
			lo = pat[i]
		}
		i++
		if i+1 < len(pat) && pat[i] == '-' && pat[i+1] != ']' {
			hi := pat[i+1]
			i += 2
			if hi == '\\' {
				if i >= len(pat) {
					return false, "", false
				}
				hi = pat[i]
				i++
			}
			if lo <= c && c <= hi || fold && isLower && lo <= c-32 && c-32 <= hi {
				ok = true
			}
			continue
		}
		if c == lo {
			ok = true
		}
	}
	return false, "", false
}
