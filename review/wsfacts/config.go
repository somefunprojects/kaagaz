package wsfacts

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// config is every value of every key of the configuration files read, in
// the order read: "section.key" or "section.subsection.key", section and
// key in lower case, the subsection as written.
type config map[string][]string

// get returns the last value of key (the one git uses for a single-valued
// key), "" when it is not set.
func (c config) get(key string) string {
	if v := c[key]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}

// all returns every value of key, for multi-valued keys (remote.*.fetch).
func (c config) all(key string) []string { return c[key] }

const maxConfigBytes = 1 << 20

// readConfig reads the repository's config and, when present, the linked
// worktree's config.worktree (which wins). Includes are not followed.
func (g *gatherer) readConfig() config {
	c := config{}
	files := []string{filepath.Join(g.repo.CommonDir, "config")}
	if wt := filepath.Join(g.repo.GitDir, "config.worktree"); filepath.Clean(wt) != filepath.Clean(files[0]) {
		files = append(files, wt)
	}
	for i, path := range files {
		data, err := gitobj.ReadRegular(g.b, path, maxConfigBytes, true)
		if err != nil {
			if i == 0 || !errors.Is(err, fs.ErrNotExist) {
				g.f.problem("The repository configuration %s could not be read (%s): upstreams and the object format are assumed absent.", filepath.Base(path), q(err.Error()))
			}
			continue
		}
		if parseConfig(string(data), c) {
			g.f.problem("The repository configuration %s includes other files, which are not read.", filepath.Base(path))
		}
	}
	return c
}

// parseConfig adds the keys of a git configuration file to c, and reports
// whether it has an [include] or [includeIf] section. It reads the subset
// of the syntax the keys of interest use; a malformed line is skipped.
func parseConfig(text string, c config) (includes bool) {
	section := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			end := strings.LastIndexByte(line, ']')
			if end < 0 {
				section = ""
				continue
			}
			head := strings.TrimSpace(line[1:end])
			name, sub, hasSub := strings.Cut(head, " ")
			name = strings.ToLower(name)
			if name == "include" || name == "includeif" {
				includes = true
			}
			if hasSub {
				sub = strings.TrimSpace(sub)
				if len(sub) < 2 || sub[0] != '"' || sub[len(sub)-1] != '"' {
					section = ""
					continue
				}
				sub = unescapeSub(sub[1 : len(sub)-1])
				section = name + "." + sub
			} else {
				// [section.sub] is the deprecated spelling, lower case.
				section = strings.ToLower(head)
			}
			// A key may follow on the same line.
			line = strings.TrimSpace(line[end+1:])
			if line == "" || line[0] == '#' || line[0] == ';' {
				continue
			}
		}
		if section == "" {
			continue
		}
		k, v, hasV := strings.Cut(line, "=")
		k = strings.ToLower(strings.TrimSpace(k))
		if !hasV {
			v = "true"
		}
		c[section+"."+k] = append(c[section+"."+k], configValue(strings.TrimSpace(v)))
	}
	return includes
}

func unescapeSub(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// configValue removes quotes, escapes and a trailing comment from a value.
func configValue(v string) string {
	var b strings.Builder
	quoted := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '"':
			quoted = !quoted
		case c == '\\' && i+1 < len(v):
			i++
			switch v[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(v[i])
			}
		case !quoted && (c == '#' || c == ';'):
			return strings.TrimSpace(b.String())
		default:
			b.WriteByte(c)
		}
	}
	return strings.TrimSpace(b.String())
}
