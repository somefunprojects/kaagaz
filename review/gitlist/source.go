package gitlist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// The review's change list comes from List (R117 B piece 3); these are
// the two more questions it asks git.

// Hash returns the blob id git would store for each file at paths (below
// the top), as `git add` would: filters and line-end conversion applied
// (hash-object --stdin-paths; nothing is written). Each path goes in
// C-quoted, since git unquotes a line that starts with a quote (a file
// named "q" is not q). A file git cannot hash gets "" and the rest their
// ids: when the call fails, each is asked alone. The caller passes only
// regular files it has just read (hash-object would block on a FIFO).
func (l *Lister) Hash(ctx context.Context, paths []string) ([]string, error) {
	ids, err := l.hash(ctx, paths)
	var e *Error
	if err == nil || len(paths) < 2 || !errors.As(err, &e) || e.Kind != Failed {
		return ids, err
	}
	ids = make([]string, len(paths))
	for i, p := range paths {
		one, err := l.hash(ctx, []string{p})
		if errors.As(err, &e) && e.Kind == Failed {
			continue
		}
		if err != nil {
			return nil, err
		}
		ids[i] = one[0]
	}
	return ids, nil
}

func (l *Lister) hash(ctx context.Context, paths []string) ([]string, error) {
	ids := make([]string, len(paths))
	if len(paths) == 0 {
		return ids, nil
	}
	var in strings.Builder
	for _, p := range paths {
		in.WriteString(quoteC(p))
		in.WriteByte('\n')
	}
	var out []byte
	_, err := l.r.run(ctx, call{name: "git hash-object", args: []string{"hash-object", "--stdin-paths"}, stdin: []byte(in.String())},
		func(t *tokens) (err error) { out, err = readAllCapped(t, len(paths)*65+1); return err })
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != len(paths) {
		return nil, &Error{Kind: BadOutput, Call: "git hash-object", Detail: "not one id a path"}
	}
	for i := range paths {
		if !isOID(lines[i]) {
			return nil, &Error{Kind: BadOutput, Call: "git hash-object", Detail: "not an object id"}
		}
		ids[i] = lines[i]
	}
	return ids, nil
}

// quoteC is p as a C-style quoted string, as git's unquote_c_style reads
// it: every byte below a space, the quote, the backslash and DEL escaped.
func quoteC(p string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < ' ' || c == 0x7f:
			fmt.Fprintf(&b, "\\%03o", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Conversion says whether git changes the bytes of the regular file at
// path (below the top) on their way into the object store, and whether
// only its line ends (CRLF to LF): from check-attr and git config, which
// run no filter (R104).
func (l *Lister) Conversion(ctx context.Context, path string) (converts, lineEnds bool, err error) {
	cs, le, err := l.Conversions(ctx, []string{path})
	if err != nil {
		return false, false, err
	}
	return cs[0], le[0], nil
}

// Conversions is Conversion for each of paths, with one git config and
// one git check-attr side by side.
func (l *Lister) Conversions(ctx context.Context, paths []string) (converts, lineEnds []bool, err error) {
	var cfg gitConfig
	var cerr error
	done := make(chan struct{})
	safego.Go("gitlist config", func(_ string, rec any, _ []byte) {
		cerr = &Error{Kind: Failed, Call: "git config", Exit: -1, Stderr: "internal error"}
		close(done)
	}, func() {
		cfg, cerr = l.config(ctx)
		close(done)
	})
	rows := make([]Row, len(paths))
	for i, p := range paths {
		rows[i] = Row{Path: p}
	}
	attrs, cut, err := l.attributes(ctx, rows)
	<-done
	switch {
	case err != nil:
		return nil, nil, err
	case cerr != nil:
		return nil, nil, cerr
	case cut:
		return nil, nil, &Error{Kind: BadOutput, Call: "git check-attr", Detail: "output cut"}
	}
	converts, lineEnds = make([]bool, len(paths)), make([]bool, len(paths))
	for i, p := range paths {
		a := attrs[p]
		converts[i] = a.converts(0o100644, cfg)
		lineEnds[i] = converts[i] && a.lineEndsOnly(cfg)
	}
	return converts, lineEnds, nil
}

// Ignored lists the paths below the root that ignore rules leave out and
// git does not track, an ignored folder once (with its slash): one
// `ls-files --others --ignored --exclude-standard --directory`, below the
// top. cut: the output cap stopped it, and more are ignored.
func (l *Lister) Ignored(ctx context.Context) (paths []string, cut bool, err error) {
	var out lsOut
	err = l.lsFiles(ctx, &out, "--ignored", "--directory")
	if err == nil && l.prefix != "" && len(out.paths) == 1 && out.paths[0] == l.prefix {
		return l.ignoredByFirstPart(ctx) // git names the root itself, ignored whole
	}
	if err != nil {
		if whole, werr := l.ignoredWhole(ctx); whole {
			return l.ignoredByFirstPart(ctx)
		} else if werr != nil {
			err = werr
		}
		var e *Error
		if errors.As(err, &e) {
			return nil, false, e
		}
		return nil, false, err
	}
	// git names a folder no rule ignores, holding only ignored files,
	// before those files: the files are the ignored paths, not it
	for i, p := range out.paths {
		if strings.HasSuffix(p, "/") && i+1 < len(out.paths) && strings.HasPrefix(out.paths[i+1], p) {
			continue
		}
		paths = append(paths, p)
	}
	return paths, out.over, nil
}

// ignoredWhole: git's own listing names the root, or a folder above it,
// as one ignored folder (its listing below such a root dies: "directory
// entry not superset of prefix"). One `ls-files --ignored --directory`
// on the root's first folder.
func (l *Lister) ignoredWhole(ctx context.Context) (bool, error) {
	if l.prefix == "" {
		return false, nil
	}
	var out lsOut
	first := l.prefix[:strings.IndexByte(l.prefix, '/')+1]
	args := []string{"ls-files", "-z", "--others", "--exclude-standard", "--ignored", "--directory", "--", first}
	if err := l.lsRun(ctx, &out, args, nil); err != nil {
		return false, err
	}
	for _, p := range out.paths {
		if strings.HasSuffix(p, "/") && strings.HasPrefix(l.prefix, p) {
			return true, nil
		}
	}
	return false, nil
}

// ignoredByFirstPart is Ignored for a root git ignores whole: all it
// holds is ignored, nothing in it is tracked, and each is named by its
// first part below the root (git lists them path by path).
func (l *Lister) ignoredByFirstPart(ctx context.Context) (paths []string, cut bool, err error) {
	var out lsOut
	err = l.lsFiles(ctx, &out, "--ignored")
	seen := map[string]bool{}
	for _, p := range out.paths {
		rest := strings.TrimPrefix(p, l.prefix)
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			rest = rest[:i+1]
		}
		if !seen[rest] {
			seen[rest], paths = true, append(paths, l.prefix+rest)
		}
	}
	return paths, out.over, err
}

// IgnoredGroups maps each of Ignored's paths that lies below a folder
// ignore rules leave out (one git lists path by path, as it tracks a file
// in it) to the topmost such folder, with its slash. One check-ignore.
func (l *Lister) IgnoredGroups(ctx context.Context, paths []string) (map[string]string, error) {
	var dirs []string
	seen := map[string]bool{}
	for _, p := range paths {
		for _, d := range ancestors(p) {
			if !seen[d] {
				seen[d] = true
				dirs = append(dirs, d)
			}
		}
	}
	ign, err := l.ignoredAmong(ctx, dirs)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, p := range paths {
		for _, d := range ancestors(p) {
			if ign[d] {
				out[p] = d
				break
			}
		}
	}
	return out, nil
}

// ancestors are the folders above p, top first, each with its slash.
func ancestors(p string) (out []string) {
	for i, c := range strings.TrimSuffix(p, "/") {
		if c == '/' {
			out = append(out, p[:i+1])
		}
	}
	return out
}

// Submodules says, for each submodule at paths (below the top) whose
// checkout differs from the commit it is at, what git status says of it:
// "modified content", "untracked content", or both ("modified content,
// untracked content"). One `git status --porcelain=v2` on those paths,
// on this Lister's own copy of the index, as List.
func (l *Lister) Submodules(ctx context.Context, paths []string) (map[string]string, error) {
	out := map[string]string{}
	if len(paths) == 0 {
		return out, nil
	}
	ctx, removeIndex, err := l.withPrivateIndex(ctx)
	if err != nil {
		return nil, err
	}
	defer removeIndex()
	parse := func(t *tokens) error {
		for {
			e, err := t.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			// "1 XY Sc.. mH mI mW hH hI path"; a rename ("2 ...") is
			// followed by its old path: skip that token
			f := strings.SplitN(e, " ", 9)
			if len(f) < 9 {
				continue
			}
			if f[0] == "2" {
				if _, err := t.next(); err != nil {
					return err
				}
				f = strings.SplitN(e, " ", 10)
				if len(f) < 10 {
					continue
				}
				f[8] = f[9]
			}
			sub := f[2]
			if f[0] != "1" && f[0] != "2" || len(sub) != 4 || sub[0] != 'S' {
				continue
			}
			var said []string
			if sub[2] == 'M' {
				said = append(said, "modified content")
			}
			if sub[3] == 'U' {
				said = append(said, "untracked content")
			}
			if len(said) > 0 {
				out[f[8]] = strings.Join(said, ", ")
			}
		}
	}
	for _, b := range argvBatches(paths) {
		args := append([]string{"status", "--porcelain=v2", "-z", "--ignore-submodules=none", "--"}, b...)
		if _, err := l.r.run(ctx, call{name: "git status", args: args}, parse); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// argvBatches splits paths into lists that each fit one command line
// with room to spare (64 KiB of names), in order: ls-files has no
// --pathspec-from-file.
func argvBatches(paths []string) [][]string {
	var out [][]string
	for start, n, i := 0, 0, 0; i <= len(paths); i++ {
		if i == len(paths) || n > 0 && n+len(paths[i])+1 > 64<<10 {
			if i > start {
				out = append(out, paths[start:i])
			}
			start, n = i, 0
		}
		if i < len(paths) {
			n += len(paths[i]) + 1
		}
	}
	return out
}

// Repos is which of dirs (folders below the top, with a slash) hold a
// .git that is no row (R117 B hiding #5, front's ruling): those git takes
// for repositories of their own (it prints such a folder as itself:
// `ls-files --directory --no-empty-directory` over them, in batches that
// fit a command line), and those in
// or below a folder ignore rules leave out, as any ignored path (one
// check-ignore of the rest and the folders above them). Git decides.
func (l *Lister) Repos(ctx context.Context, dirs []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, b := range argvBatches(dirs) {
		var ls lsOut
		args := []string{"ls-files", "-z", "--others", "--exclude-standard", "--directory", "--no-empty-directory", "--"}
		if err := l.lsRun(ctx, &ls, append(args, b...), nil); err != nil {
			return nil, err
		}
		for _, p := range ls.paths {
			out[p] = slices.Contains(b, p)
		}
	}
	var ask []string // the rest, and each folder above them
	for _, d := range dirs {
		for i := len(d) - 1; i >= 0 && !out[d]; i = strings.LastIndexByte(d[:i], '/') {
			if !slices.Contains(ask, d[:i+1]) {
				ask = append(ask, d[:i+1])
			}
		}
	}
	ign, err := l.ignoredAmong(ctx, ask)
	for _, d := range dirs {
		for i := len(d) - 1; i >= 0 && !out[d]; i = strings.LastIndexByte(d[:i], '/') {
			out[d] = ign[d[:i+1]]
		}
	}
	return out, err
}
