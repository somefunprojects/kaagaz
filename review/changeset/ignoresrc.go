package changeset

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Git's own ignore sources outside the tree: the repository's
// info/exclude and the user's core.excludesFile, and the two settings that
// change how patterns match (core.ignorecase, core.precomposeUnicode).
// gitignore(5): patterns from .gitignore files (the deeper file first) win
// over info/exclude, which wins over core.excludesFile.
//
// They are read as plain files with the same safe read as every other
// label source (gitobj.ReadRegular: no FIFO, socket or device is opened
// for reading, every read is under a time limit and a size cap). Nothing
// is run. A source that cannot be read is skipped and named in the notes;
// a missing one is silent, as in git.
//
// The configuration reader understands what git's does for the keys read
// here: sections and subsections, case-insensitive section and key names,
// quoting, the escapes \" \\ \n \t \b, line continuation, comments, keys
// without a value, include.path (relative to the including file, "~/"
// expanded, at most maxConfigDepth deep), GIT_CONFIG_GLOBAL, worktree
// configuration (extensions.worktreeConfig). Not supported, on purpose:
// the system configuration (its place depends on how git was built),
// includeIf, "~user/" and "%(prefix)/" paths, GIT_CONFIG_COUNT and -c
// settings in the environment. A file git would refuse as malformed is
// skipped whole and noted (git itself stops there).

// IgnoreRepo says where a working tree's git keeps its own ignore sources.
// The zero value means no repository: only .gitignore files apply.
type IgnoreRepo struct {
	// Top is the top of the working tree (absolute).
	Top string
	// GitDir is the working tree's git directory; CommonDir the
	// repository's (they differ for a linked worktree; "" means GitDir).
	GitDir, CommonDir string
	// Prefix is the walked directory's path below Top, slash separated,
	// "" when the walk starts at Top. Patterns of info/exclude and
	// core.excludesFile are relative to Top; the .gitignore files of the
	// directories between Top and the walked one are read too.
	Prefix string
}

// ignoreSources is what was read from git's sources outside the tree.
type ignoreSources struct {
	global []ignorePattern // core.excludesFile, then info/exclude: the last match wins
	above  []ignoreList    // .gitignore files of the directories above the walked one, deepest first
	fold   bool            // match ignoring ASCII case (core.ignorecase)
	nfc    bool            // compose names before matching (core.precomposeUnicode, macOS)
	fsFold bool            // the file system ignores case: ".GITIGNORE" is read as git reads ".gitignore"
	notes  []string
	// local are the files of rules outside the tree that no diff shows:
	// core.excludesFile (or git's default one) and info/exclude.
	local []string
	// template is a file git init or clone writes with info/exclude
	// (info/exclude's sibling description): an info/exclude no later than
	// it is the template's, untouched since the repository was made.
	template, info string
}

const (
	maxConfigFile  = 1 << 20 // a larger configuration file is not read
	maxConfigDepth = 10      // include depth, as git's
	maxConfigFiles = 64      // configuration files read for one matcher
)

// loadIgnoreSources reads git's ignore sources for repo. env reads the
// environment (os.Getenv in production).
func loadIgnoreSources(b *gitobj.Budget, repo IgnoreRepo, env func(string) string) ignoreSources {
	var s ignoreSources
	if repo.GitDir == "" {
		return s
	}
	common := repo.CommonDir
	if common == "" {
		common = repo.GitDir
	}
	cr := &configReader{b: b, env: env}
	if g := env("GIT_CONFIG_GLOBAL"); g != "" {
		cr.file(g, 0)
	} else {
		if x := env("XDG_CONFIG_HOME"); x != "" {
			cr.file(filepath.Join(x, "git", "config"), 0)
		} else if h := env("HOME"); h != "" {
			cr.file(filepath.Join(h, ".config", "git", "config"), 0)
		}
		if h := env("HOME"); h != "" {
			cr.file(filepath.Join(h, ".gitconfig"), 0)
		}
	}
	cr.file(filepath.Join(common, "config"), 0)
	if v, ok := cr.last("extensions.worktreeconfig"); ok && configBool(v) {
		cr.file(filepath.Join(repo.GitDir, "config.worktree"), 0)
	}
	s.notes = cr.notes

	s.fsFold = caseInsensitiveFS(b, repo.Top)
	// Unset is false, as in git (manager's ruling, fix round 1): git init
	// and clone write true on a file system that ignores case.
	if v, ok := cr.last("core.ignorecase"); ok {
		s.fold = configBool(v)
	}
	if v, ok := cr.last("core.precomposeunicode"); ok && runtime.GOOS == "darwin" {
		s.nfc = configBool(v)
	}

	// core.excludesFile, or git's default under XDG_CONFIG_HOME.
	var ex, exShown string
	if v, ok := cr.lastPath("core.excludesfile"); ok {
		ex, exShown = v.path, v.raw
		if v.err != "" {
			s.notes = append(s.notes, "core.excludesFile "+quoteNote(v.raw)+" ("+v.from+"): "+v.err+"; not read")
			ex = ""
		} else if ex != "" && !filepath.IsAbs(ex) {
			ex = filepath.Join(repo.Top, ex) // git runs at the top of the working tree
		}
	} else if x := env("XDG_CONFIG_HOME"); x != "" {
		ex = filepath.Join(x, "git", "ignore")
		exShown = ex
	} else if h := env("HOME"); h != "" {
		ex = filepath.Join(h, ".config", "git", "ignore")
		exShown = ex
	}
	if ex != "" && ex != os.DevNull {
		s.local = append(s.local, ex)
	}
	if ex != "" {
		if data, ok := readSource(b, ex, maxIgnoreFile, "core.excludesFile "+quoteNote(exShown), &s.notes); ok {
			s.global = append(s.global, parseIgnore(data, exShown, "")...)
		}
	}
	info := filepath.Join(common, "info", "exclude")
	shown := info
	if rel, err := filepath.Rel(repo.Top, info); err == nil && !strings.HasPrefix(rel, "..") {
		shown = filepath.ToSlash(rel)
	}
	s.local = append(s.local, info)
	s.info, s.template = info, filepath.Join(common, "description")
	if data, ok := readSource(b, info, maxIgnoreFile, shown, &s.notes); ok {
		s.global = append(s.global, parseIgnore(data, shown, "")...)
	}
	// A walk below the top (Options.Confine, a snapshot of a subdirectory)
	// has not read the .gitignore files between the top and it; git has.
	// Not followed if a symlink, as git does not for .gitignore.
	if pre := strings.Trim(repo.Prefix, "/"); pre != "" {
		parts := strings.Split(pre, "/")
		for i := len(parts) - 1; i >= 0; i-- {
			dir := strings.Join(parts[:i], "/")
			shown := path.Join(dir, ".gitignore")
			data, err := gitobj.ReadRegular(b, filepath.Join(repo.Top, filepath.FromSlash(dir), ".gitignore"), maxIgnoreFile, false)
			if err != nil {
				// Missing, or not a regular file (a directory, a symlink):
				// git reads no rules from it and says nothing, as the walks.
				if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) &&
					!errors.Is(err, gitobj.ErrNotRegular) && !errors.Is(err, syscall.ELOOP) && !errors.Is(err, syscall.EISDIR) {
					s.notes = append(s.notes, shown+": "+err.Error()+"; not read")
				}
				continue
			}
			s.above = append(s.above, ignoreList{dir: dir, pats: parseIgnore(data, shown, dir)})
		}
	}
	s.notes = dedupe(s.notes)
	return s
}

// warnings are the notes as a person reads them: one line each, once.
func (s ignoreSources) warnings() []string {
	out := make([]string, len(s.notes))
	for i, n := range s.notes {
		out[i] = "ignore rules: " + n + " (labels and search may differ from git)"
	}
	return out
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	out := xs[:0]
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// ignoreList is one .gitignore file's patterns, by the directory holding it
// (slash path from the top).
type ignoreList struct {
	dir  string
	pats []ignorePattern
}

// getenv reads the environment for git's sources (HOME, XDG_CONFIG_HOME,
// GIT_CONFIG_GLOBAL): not a file system call.
var getenv = os.Getenv

func quoteNote(s string) string { return fmt.Sprintf("%q", s) }

// readSource reads a source file, following symlinks as git does for
// these. A missing file is silent; anything else unreadable is noted.
func readSource(b *gitobj.Budget, p string, max int64, shown string, notes *[]string) ([]byte, bool) {
	if p == os.DevNull {
		return nil, false // the usual way to say "none"; git reads it as empty
	}
	data, err := gitobj.ReadRegular(b, p, max, true)
	if err == nil {
		return data, true
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) { // git: missing
		return nil, false
	}
	why := err.Error()
	switch {
	case errors.Is(err, gitobj.ErrNotRegular):
		why = "not a regular file"
	case errors.Is(err, fs.ErrPermission):
		why = "permission denied"
	}
	if fi, serr := diskguard.Stat(p); serr == nil && fi.IsDir() {
		why = "a directory"
	}
	*notes = append(*notes, shown+": "+why+"; not read")
	return nil, false
}

// caseInsensitiveFS reports whether the file system holding top finds a
// name spelled in the other case: top/.GIT is top/.git, or failing a .git,
// top's own name with its case swapped is top.
func caseInsensitiveFS(b *gitobj.Budget, top string) bool {
	if top == "" {
		return false
	}
	ok, _ := gitobj.GuardValue(b, func() (bool, error) {
		same := func(a, c string) bool {
			fa, err := diskguard.Lstat(a)
			if err != nil {
				return false
			}
			fc, err := diskguard.Lstat(c)
			return err == nil && os.SameFile(fa, fc)
		}
		if _, err := diskguard.Lstat(filepath.Join(top, ".git")); err == nil {
			return same(filepath.Join(top, ".git"), filepath.Join(top, ".GIT")), nil
		}
		base := filepath.Base(top)
		if sw := swapASCIICase(base); sw != base {
			return same(top, filepath.Join(filepath.Dir(top), sw)), nil
		}
		return false, nil
	})
	return ok
}

func swapASCIICase(s string) string {
	b := []byte(s)
	for i, c := range b {
		switch {
		case c >= 'a' && c <= 'z':
			b[i] = c - 32
		case c >= 'A' && c <= 'Z':
			b[i] = c + 32
		}
	}
	return string(b)
}

// configBool is git's boolean: true, yes, on, a non-zero number, or a key
// without a value ("" from configEntry.value with hasValue false is passed
// as "true" by the reader).
func configBool(v string) bool {
	switch strings.ToLower(v) {
	case "true", "yes", "on":
		return true
	case "false", "no", "off", "":
		return false
	}
	n, err := strconv.ParseInt(strings.TrimRight(strings.ToLower(v), "kmg"), 10, 64)
	return err == nil && n != 0 // git refuses any other word; it is taken as false
}

type configEntry struct {
	key      string // section[.subsection].name: section and name in lower case
	value    string
	hasValue bool
	from     string // the file it was read from
}

// configReader reads configuration files in git's order, following
// include.path.
type configReader struct {
	b       *gitobj.Budget
	env     func(string) string
	entries []configEntry
	notes   []string
	files   int
}

func (cr *configReader) file(p string, depth int) {
	if cr.files >= maxConfigFiles {
		if cr.files == maxConfigFiles {
			cr.notes = append(cr.notes, fmt.Sprintf("more than %d configuration files; the rest not read", maxConfigFiles))
		}
		cr.files++
		return
	}
	cr.files++
	data, ok := readSource(cr.b, p, maxConfigFile, p, &cr.notes)
	if !ok {
		return
	}
	ents, err := parseGitConfig(data)
	if err != nil {
		cr.notes = append(cr.notes, p+": "+err.Error()+"; not read")
		return
	}
	for _, e := range ents {
		e.from = p
		cr.entries = append(cr.entries, e)
		if e.key != "include.path" {
			continue
		}
		if !e.hasValue || e.value == "" {
			// git stops reading configuration here with an error; the
			// rest is read and a person is told.
			cr.notes = append(cr.notes, "include.path without a value ("+p+"): git refuses this configuration; the rest of it was read")
			continue
		}
		inc, err := expandConfigPath(e.value, cr.env)
		if err != "" {
			cr.notes = append(cr.notes, "include.path "+quoteNote(e.value)+" ("+p+"): "+err+"; not read")
			continue
		}
		if !filepath.IsAbs(inc) {
			inc = filepath.Join(filepath.Dir(p), inc)
		}
		if depth+1 > maxConfigDepth {
			cr.notes = append(cr.notes, "include.path "+quoteNote(e.value)+" ("+p+"): included more than 10 deep; not read")
			continue
		}
		cr.file(inc, depth+1)
	}
}

// last returns the last value of key.
func (cr *configReader) last(key string) (string, bool) {
	for i := len(cr.entries) - 1; i >= 0; i-- {
		if e := cr.entries[i]; e.key == key {
			if !e.hasValue {
				return "true", true
			}
			return e.value, true
		}
	}
	return "", false
}

type configPath struct {
	raw, path, from, err string
}

// lastPath returns the last value of a path-valued key, expanded.
func (cr *configReader) lastPath(key string) (configPath, bool) {
	for i := len(cr.entries) - 1; i >= 0; i-- {
		e := cr.entries[i]
		if e.key != key {
			continue
		}
		if !e.hasValue {
			return configPath{raw: "", from: e.from, err: "no value"}, true
		}
		p, err := expandConfigPath(e.value, cr.env)
		return configPath{raw: e.value, path: p, from: e.from, err: err}, true
	}
	return configPath{}, false
}

// expandConfigPath expands a path value as git does for the forms
// supported: ":(optional)" dropped (a missing file is silent anyway),
// "~/" is $HOME. "~user/" and "%(prefix)/" are not supported.
func expandConfigPath(v string, env func(string) string) (string, string) {
	v = strings.TrimPrefix(v, ":(optional)")
	switch {
	case v == "~" || strings.HasPrefix(v, "~/"):
		h := env("HOME")
		if h == "" {
			return "", "HOME is not set"
		}
		return filepath.Join(h, strings.TrimPrefix(v[1:], "/")), ""
	case strings.HasPrefix(v, "~"):
		return "", "~user paths are not supported"
	case strings.HasPrefix(v, "%(prefix)/"):
		return "", "%(prefix) paths are not supported"
	}
	return v, ""
}

// parseGitConfig parses a configuration file as git's config.c does. A
// file git would refuse is an error.
func parseGitConfig(data []byte) ([]configEntry, error) {
	s := string(data)
	s = strings.TrimPrefix(s, "\xef\xbb\xbf")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var out []configEntry
	section := ""
	line := 1
	i := 0
	bad := func() ([]configEntry, error) { return nil, fmt.Errorf("bad configuration line %d", line) }
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\v' || c == '\f' || c == '\r' }
	isAlpha := func(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
	isAlnum := func(c byte) bool { return isAlpha(c) || c >= '0' && c <= '9' }
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\n':
			line++
			i++
		case isSpace(c):
			i++
		case c == '#' || c == ';':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '[':
			i++
			start := i
			for i < len(s) && (isAlnum(s[i]) || s[i] == '-' || s[i] == '.') {
				i++
			}
			name := strings.ToLower(s[start:i])
			if i >= len(s) {
				return bad()
			}
			if s[i] == ']' {
				if name == "" {
					return bad()
				}
				// Legacy [section.sub]: all lower case.
				section = name
				i++
				continue
			}
			if !isSpace(s[i]) || name == "" || strings.Contains(name, ".") {
				return bad()
			}
			for i < len(s) && isSpace(s[i]) {
				i++
			}
			if i >= len(s) || s[i] != '"' {
				return bad()
			}
			i++
			var sub strings.Builder
			for {
				if i >= len(s) || s[i] == '\n' {
					return bad()
				}
				if s[i] == '"' {
					i++
					break
				}
				if s[i] == '\\' {
					i++
					if i >= len(s) || s[i] == '\n' {
						return bad()
					}
				}
				sub.WriteByte(s[i])
				i++
			}
			if i >= len(s) || s[i] != ']' {
				return bad()
			}
			i++
			section = name + "." + sub.String()
		case isAlpha(c):
			start := i
			for i < len(s) && (isAlnum(s[i]) || s[i] == '-') {
				i++
			}
			key := strings.ToLower(s[start:i])
			for i < len(s) && isSpace(s[i]) {
				i++
			}
			if section == "" {
				return bad()
			}
			e := configEntry{key: section + "." + key}
			if i >= len(s) || s[i] == '\n' {
				out = append(out, e)
				continue
			}
			if s[i] != '=' {
				return bad()
			}
			i++
			var v strings.Builder
			quote, comment := false, false
			var space strings.Builder // whitespace outside quotes: kept as written between words (git 2.54)
		value:
			for {
				if i >= len(s) {
					if quote {
						return bad()
					}
					break
				}
				c := s[i]
				i++
				if c == '\n' {
					if quote {
						return bad()
					}
					i-- // the newline ends the entry
					break
				}
				if comment {
					continue
				}
				if !quote {
					if isSpace(c) {
						space.WriteByte(c)
						continue
					}
					if c == ';' || c == '#' {
						comment = true
						continue
					}
				}
				if space.Len() > 0 {
					if v.Len() > 0 {
						v.WriteString(space.String())
					}
					space.Reset()
				}
				switch c {
				case '\\':
					if i >= len(s) {
						return bad()
					}
					c = s[i]
					i++
					switch c {
					case '\n':
						line++
						continue value
					case 't':
						c = '\t'
					case 'b':
						c = '\b'
					case 'n':
						c = '\n'
					case '\\', '"':
					default:
						return bad()
					}
					v.WriteByte(c)
				case '"':
					quote = !quote
				default:
					v.WriteByte(c)
				}
			}
			e.value, e.hasValue = v.String(), true
			out = append(out, e)
		default:
			return bad()
		}
	}
	return out, nil
}
