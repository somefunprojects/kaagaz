package gitlist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// gitConfig is what List reads of git's configuration (every scope).
type gitConfig struct {
	// drivers are the filter drivers whose last clean or process value
	// is not empty: the ones git runs on a diff.
	drivers []string
	// autocrlf is core.autocrlf's last value as git reads it: "true",
	// "input" or "" (false or unset).
	autocrlf string
	// ignorecase is core.ignorecase (git sets it on a case-insensitive
	// file system, the Mac's by default).
	ignorecase bool
	// precompose is core.precomposeunicode (git sets it on a Mac).
	precompose bool
	// hooksPath is core.hooksPath's last value, as written.
	hooksPath string
	// watched are the settings that change what git does here that no
	// diff shows, "key=value" in git's order: core.hooksPath,
	// core.excludesFile and every filter.* (R117 B 3b, the front's
	// ruling on .git/config: values, not the file's stat).
	watched []string
}

// autocrlfValue reads core.autocrlf as git does: "input", or a boolean
// (a key with no value, true/yes/on, or a non-zero integer, is true).
func autocrlfValue(value string, hasValue bool) string {
	if !hasValue {
		return "true"
	}
	v := strings.ToLower(strings.TrimSpace(value))
	switch v {
	case "input":
		return "input"
	case "true", "yes", "on":
		return "true"
	case "", "false", "no", "off":
		return ""
	}
	if n, err := strconv.ParseInt(v, 0, 64); err == nil && n != 0 {
		return "true"
	}
	return ""
}

func (c gitConfig) isDriver(name string) bool { return name != "" && slices.Contains(c.drivers, name) }

// config reads filter drivers and core.autocrlf in one call. Values are
// read in git's order (system, user, repository, command line), so the
// last one for a key is the one in force; an empty clean or process
// turns that command off.
func (l *Lister) config(ctx context.Context) (gitConfig, error) {
	var c gitConfig
	last := map[string]string{} // "name\x00var" -> value
	var order []string
	_, err := l.r.run(ctx, call{name: "git config", okExit: []int{1},
		args: []string{"config", "-z", "--get-regexp", `^filter\.|^core\.autocrlf$|^core\.ignorecase$|^core\.precomposeunicode$|^core\.hookspath$|^core\.excludesfile$`}}, func(t *tokens) error {
		for {
			tok, err := t.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			key, value, hasValue := strings.Cut(tok, "\n")
			if lk := strings.ToLower(key); lk == "core.hookspath" || lk == "core.excludesfile" || strings.HasPrefix(lk, "filter.") {
				c.watched = append(c.watched, key+"="+value)
			}
			if strings.EqualFold(key, "core.excludesfile") {
				continue
			}
			if strings.EqualFold(key, "core.autocrlf") {
				c.autocrlf = autocrlfValue(value, hasValue)
				continue
			}
			if strings.EqualFold(key, "core.hookspath") {
				c.hooksPath = value
				continue
			}
			if strings.EqualFold(key, "core.ignorecase") {
				c.ignorecase = autocrlfValue(value, hasValue) == "true"
				continue
			}
			if strings.EqualFold(key, "core.precomposeunicode") {
				c.precompose = autocrlfValue(value, hasValue) == "true"
				continue
			}
			if len(key) <= len("filter.") || !strings.EqualFold(key[:len("filter.")], "filter.") {
				continue
			}
			rest := key[len("filter."):]
			dot := strings.LastIndexByte(rest, '.')
			if dot <= 0 {
				continue
			}
			v := strings.ToLower(rest[dot+1:])
			if v != "clean" && v != "process" {
				continue
			}
			name := rest[:dot] // the subsection keeps its case
			if !slices.Contains(order, name) {
				order = append(order, name)
			}
			last[name+"\x00"+v] = value
		}
	})
	for _, name := range order {
		if strings.TrimSpace(last[name+"\x00clean"]) != "" || strings.TrimSpace(last[name+"\x00process"]) != "" {
			c.drivers = append(c.drivers, name)
		}
	}
	slices.Sort(c.drivers)
	return c, err
}

// attrSet is one path's attributes as check-attr gives them ("" for
// unspecified).
type attrSet struct {
	filter, text, eol, crlf, encoding, ident string
}

var attrNames = []string{"filter", "text", "eol", "crlf", "working-tree-encoding", "ident"}

// converts reports whether git may change the file's bytes on the way
// into the object store, following git's convert.c: a configured filter
// driver; ident; a working-tree-encoding; or line endings. For line
// endings the text attribute decides when it is given (set or auto:
// converted; -text: not), else the old crlf attribute (-crlf: not),
// else eol (lf or crlf: converted), else core.autocrlf (true or input:
// converted). A symlink or submodule is never converted.
func (a attrSet) converts(mode uint32, c gitConfig) bool {
	if mode == 0o120000 || mode == 0o160000 {
		return false
	}
	if c.isDriver(a.filter) || a.ident == "set" || a.encoding != "" && a.encoding != "unset" && a.encoding != "set" {
		return true
	}
	var binary bool
	switch {
	case a.text != "":
		binary = a.text == "unset"
	case a.crlf != "":
		binary = a.crlf == "unset"
	case a.eol == "lf" || a.eol == "crlf":
		return true
	default:
		return c.autocrlf != ""
	}
	return !binary
}

// lineEndsOnly: no filter driver, ident or working-tree-encoding; what
// git converts of such a file is its line ends.
func (a attrSet) lineEndsOnly(c gitConfig) bool {
	return !c.isDriver(a.filter) && a.ident != "set" && (a.encoding == "" || a.encoding == "unset" || a.encoding == "set")
}

// attributes asks check-attr for every listed path (and old path) in one
// call. cut: git's answer stopped at the output cap, so some rows have
// none.
func (l *Lister) attributes(ctx context.Context, rows []Row) (map[string]attrSet, bool, error) {
	var in []byte
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			in = append(append(in, p...), 0)
		}
	}
	for i := range rows {
		if rows[i].IsDir() {
			continue
		}
		add(rows[i].Path)
		add(rows[i].OldPath)
	}
	out := make(map[string]attrSet, len(seen))
	if len(in) == 0 {
		return out, false, nil
	}
	args := append([]string{"check-attr", "-z", "--stdin"}, attrNames...)
	res, err := l.r.run(ctx, call{name: "git check-attr", stdin: in, args: args}, func(t *tokens) error {
		for {
			p, err := t.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			attr, err := t.mustNext("an attribute")
			if err != nil {
				return err
			}
			v, err := t.mustNext("a value")
			if err != nil {
				return err
			}
			if v == "unspecified" {
				v = ""
			}
			a := out[p]
			switch attr {
			case "filter":
				a.filter = v
			case "text":
				a.text = v
			case "eol":
				a.eol = v
			case "crlf":
				a.crlf = v
			case "working-tree-encoding":
				a.encoding = v
			case "ident":
				a.ident = v
			}
			out[p] = a
		}
	})
	if err != nil {
		return nil, true, err
	}
	return out, res.over, nil
}

// indexEntries is which of paths the index holds as an entry (a file,
// a link, a submodule), by `git cat-file --batch-check` on ":0:path"
// (the index's stage 0). One line per path in, one out, in order.
func (l *Lister) indexEntries(ctx context.Context, paths []string) (map[string]bool, error) {
	var in strings.Builder
	for _, p := range paths {
		in.WriteString(":0:" + p + "\n")
	}
	out := map[string]bool{}
	_, err := l.r.run(ctx, call{name: "git cat-file", stdin: []byte(in.String()),
		args: []string{"cat-file", "--batch-check"}}, func(t *tokens) error {
		br := t.br
		for i := 0; ; i++ {
			line, err := br.ReadString('\n')
			if errors.Is(err, io.EOF) && line == "" {
				if i != len(paths) {
					return fmt.Errorf("%d answers for %d paths", i, len(paths))
				}
				return nil
			}
			if err != nil {
				return err
			}
			if i >= len(paths) {
				return fmt.Errorf("more answers than paths")
			}
			if strings.TrimSuffix(line, "\n") != ":0:"+paths[i]+" missing" {
				out[paths[i]] = true
			}
		}
	})
	return out, err
}

// tempIndexConfig is the configuration for every call on the temporary
// index: no split index (its shared part would go in .git), no untracked
// cache, no sparse index, the plain index format, no many-files preset.
var tempIndexConfig = [][2]string{{"core.splitIndex", "false"}, {"core.untrackedCache", "false"},
	{"index.sparse", "false"}, {"index.skipHash", "false"}, {"index.version", "2"}, {"feature.manyFiles", "false"},
	{"core.sparseCheckout", "false"}}

// LineCounts are git's numstat for one file: lines added and deleted, or
// Binary.
type LineCounts struct {
	Added, Deleted int
	Binary         bool
}

// countAgainstBase counts the lines of files no longer tracked against
// their base blobs. git does the counting: a temporary index (in a
// folder of our own, never the repository's) holds just those base
// entries, and `git diff --numstat` compares it with the files on disk.
// A path git does not name is the same as its base.
func (l *Lister) countAgainstBase(ctx context.Context, rows []*Row) (map[string]LineCounts, error) {
	tmp, err := ownTempDir()
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	// Nothing about the temporary index may be written next to the
	// repository's: a split index keeps its shared part in .git
	// (sharedindex.*), and the many-files preset turns that and other
	// index features on (tempIndexConfig, set by guards).
	idx := tmp + "/index"
	var in []byte
	for _, r := range rows {
		in = fmt.Appendf(in, "%o %s\t%s\x00", r.OldMode, r.BaseID, r.Path)
	}
	if _, err := l.r.run(ctx, call{name: "git update-index", stdin: in, tempIndex: idx,
		args: []string{"update-index", "-z", "--index-info"}}, nil); err != nil {
		return nil, err
	}
	out := map[string]LineCounts{}
	_, err = l.r.run(ctx, call{name: "git diff", tempIndex: idx,
		args: []string{"diff", "--numstat", "-z", "--no-renames", "--no-color", "--no-ext-diff", "--no-textconv",
			"--no-relative", "--ignore-submodules=dirty", "--"}}, func(t *tokens) error {
		for {
			tok, err := t.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			a, rest, ok1 := strings.Cut(tok, "\t")
			d, p, ok2 := strings.Cut(rest, "\t")
			if !ok1 || !ok2 {
				return fmt.Errorf("numstat entry %q", truncate(tok))
			}
			if a == "-" && d == "-" {
				out[p] = LineCounts{Binary: true}
				continue
			}
			na, err1 := strconv.Atoi(a)
			nd, err2 := strconv.Atoi(d)
			if err1 != nil || err2 != nil {
				return fmt.Errorf("line counts %q %q", truncate(a), truncate(d))
			}
			out[p] = LineCounts{Added: na, Deleted: nd}
		}
	})
	return out, err
}

// countDeleted counts the lines of deleted files (gone from disk) as git
// does, from the base tree against the empty tree, limited to those paths:
// tree to tree, so git never reads the index (a sparse index is never
// expanded, so no tree object is written) and never the disk.
func (l *Lister) countDeleted(ctx context.Context, base string, rows []*Row) (map[string]LineCounts, error) {
	empty, err := l.oneLine(ctx, call{name: "git hash-object", args: []string{"hash-object", "-t", "tree", "--stdin"}, stdin: []byte{}})
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(rows))
	for i, r := range rows {
		paths[i] = r.Path
	}
	out := map[string]LineCounts{}
	for _, chunk := range argChunks(paths) {
		args := append([]string{"diff", "--numstat", "-z", "--no-renames", "--no-color", "--no-ext-diff",
			"--no-textconv", "--no-relative", base, empty, "--"}, chunk...)
		if err := l.numstatInto(ctx, args, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// argPathBytes is how many bytes of paths one command line carries (the
// system's limit for arguments and environment together is 1 MiB on
// macOS); a longer list goes in several calls, one after another.
const argPathBytes = 256 << 10

func argChunks(paths []string) [][]string {
	var out [][]string
	for len(paths) > 0 {
		n, size := 0, 0
		for n < len(paths) && (n == 0 || size+len(paths[n]) < argPathBytes) {
			size += len(paths[n]) + 1
			n++
		}
		out = append(out, paths[:n])
		paths = paths[n:]
	}
	return out
}

// numstatInto runs a numstat call and adds its counts by path to out.
func (l *Lister) numstatInto(ctx context.Context, args []string, out map[string]LineCounts) error {
	res, err := l.r.run(ctx, call{name: "git diff", args: args}, func(t *tokens) error {
		for {
			tok, err := t.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			a, rest, ok1 := strings.Cut(tok, "\t")
			d, p, ok2 := strings.Cut(rest, "\t")
			if !ok1 || !ok2 {
				return fmt.Errorf("numstat entry %q", truncate(tok))
			}
			if p == "" { // a rename (with -M): old and new follow; counted under the new
				if _, err := t.mustNext("a rename's old path"); err != nil {
					return err
				}
				if p, err = t.mustNext("a rename's new path"); err != nil {
					return err
				}
			}
			if a == "-" && d == "-" {
				out[p] = LineCounts{Binary: true}
				continue
			}
			na, err1 := strconv.Atoi(a)
			nd, err2 := strconv.Atoi(d)
			if err1 != nil || err2 != nil {
				return fmt.Errorf("line counts %q %q", truncate(a), truncate(d))
			}
			out[p] = LineCounts{Added: na, Deleted: nd}
		}
	})
	if err == nil && res.over {
		err = &Error{Kind: BadOutput, Call: "git diff", Detail: "the line counts passed the output cap"}
	}
	return err
}

// objectsPresent is which of ids this repository's object store holds,
// by one `git cat-file --batch-check` (lazy fetching is off: a missing
// object of a partial clone is reported missing, never fetched).
func (l *Lister) objectsPresent(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	var in strings.Builder
	for _, id := range ids {
		in.WriteString(id + "\n")
	}
	res, err := l.r.run(ctx, call{name: "git cat-file", stdin: []byte(in.String()),
		args: []string{"cat-file", "--batch-check"}}, func(t *tokens) error {
		for i := 0; ; i++ {
			line, err := t.br.ReadString('\n')
			if errors.Is(err, io.EOF) && line == "" {
				if i != len(ids) {
					return fmt.Errorf("%d answers for %d ids", i, len(ids))
				}
				return nil
			}
			if err != nil {
				return err
			}
			if i >= len(ids) {
				return fmt.Errorf("more answers than ids")
			}
			f := strings.Fields(line)
			if len(f) == 3 && f[0] == ids[i] {
				out[ids[i]] = true
			}
		}
	})
	if err == nil && res.over {
		// A cut answer would call every object after the cut missing:
		// counts for files whose blobs are local would be left out as if
		// they were not. An error instead: nothing is counted on it.
		err = &Error{Kind: BadOutput, Call: "git cat-file", Detail: "its answer passed the output cap"}
	}
	return out, err
}
