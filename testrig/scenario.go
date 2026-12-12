// Package testrig runs scenarios: plain text files that drive the editor
// in-process, without a display and without an agent in the loop, through
// the surface port on backend/textsurface, and check state and text
// frames. testdata/scenarios/README.md is the format; DECISIONS.md says
// why it is shaped so.
package testrig

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Scenario is one parsed file: the script, then named sections
// ("-- NAME --" lines, as in txtar) holding files and texts.
type Scenario struct {
	Name     string
	Path     string
	Lines    []Line
	Sections map[string]string
	Order    []string // section names in file order
}

// Line is one script line split into words.
type Line struct {
	N     int // 1-based line number in the file
	Raw   string
	Words []string
}

// Parse reads a scenario file.
func Parse(path string) (*Scenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseText(path, string(data))
}

// ParseText parses a scenario's text; path names it in errors.
func ParseText(path, text string) (*Scenario, error) {
	sc := &Scenario{Path: path, Sections: map[string]string{}}
	sc.Name = strings.TrimSuffix(baseName(path), ".txt")
	lines := strings.SplitAfter(text, "\n")
	cur := ""
	var body strings.Builder
	flush := func() {
		if cur != "" {
			sc.Sections[cur] = body.String()
		}
		body.Reset()
	}
	for i, raw := range lines {
		l := strings.TrimRight(raw, "\r\n")
		if name, ok := sectionName(l); ok {
			flush()
			if n := filepath.FromSlash(name); !strings.HasPrefix(name, "@") && (!filepath.IsLocal(n) || gitPart(n)) {
				return nil, fmt.Errorf("%s:%d: section %q is not a path inside the scenario's directory", path, i+1, name)
			}
			if _, dup := sc.Sections[name]; dup {
				return nil, fmt.Errorf("%s:%d: section %q twice", path, i+1, name)
			}
			cur = name
			sc.Sections[name] = ""
			sc.Order = append(sc.Order, name)
			continue
		}
		if cur != "" {
			body.WriteString(raw)
			continue
		}
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		words, err := split(t)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %v", path, i+1, err)
		}
		sc.Lines = append(sc.Lines, Line{N: i + 1, Raw: t, Words: words})
	}
	flush()
	return sc, nil
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func sectionName(l string) (string, bool) {
	if strings.HasPrefix(l, "-- ") && strings.HasSuffix(l, " --") && len(l) > 6 {
		return strings.TrimSpace(l[3 : len(l)-3]), true
	}
	return "", false
}

// split cuts a line into words: blanks separate, a double-quoted word is a
// Go string literal ("a\tb", "\n" and \u escapes work).
func split(s string) ([]string, error) {
	var out []string
	for i := 0; i < len(s); {
		switch {
		case s[i] == ' ' || s[i] == '\t':
			i++
		case s[i] == '"':
			j := i + 1
			for ; j < len(s); j++ {
				if s[j] == '\\' {
					j++
					continue
				}
				if s[j] == '"' {
					break
				}
			}
			if j >= len(s) {
				return nil, fmt.Errorf("unterminated string: %s", s[i:])
			}
			w, err := strconv.Unquote(s[i : j+1])
			if err != nil {
				return nil, fmt.Errorf("bad string %s: %v", s[i:j+1], err)
			}
			out = append(out, w)
			i = j + 1
		default:
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '\t' {
				j++
			}
			out = append(out, s[i:j])
			i = j
		}
	}
	return out, nil
}
