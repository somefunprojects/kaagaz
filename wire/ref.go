package wire

import (
	"regexp"
	"strconv"
	"strings"
)

// MaxRefs bounds how many references one request may carry or one text may
// yield; the rest are dropped and the answer's last item says so.
const MaxRefs = 500

// ParseRef reads PATH, PATH:LINE or PATH:LINE-LINE (1-based, inclusive).
// A suffix that is not a line number is part of the path.
func ParseRef(s string) (Ref, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Ref{}, Errorf(CodeBadRequest, "an empty reference")
	}
	i := strings.LastIndexByte(s, ':')
	if i <= 0 {
		return Ref{Path: s}, nil
	}
	spec := s[i+1:]
	a, b, ok := strings.Cut(spec, "-")
	from, err1 := strconv.Atoi(a)
	if err1 != nil {
		return Ref{Path: s}, nil
	}
	to := from
	if ok {
		var err error
		if to, err = strconv.Atoi(b); err != nil {
			return Ref{}, Errorf(CodeBadRequest, "%q: the end of the line range is not a number", s)
		}
	}
	if from < 1 || to < from {
		return Ref{}, Errorf(CodeBadRequest, "%q: lines are 1-based and the range must not run backwards", s)
	}
	return Ref{Path: s[:i], Lines: &LineRange{From: from, To: to}}, nil
}

// String writes r the way ParseRef reads it.
func (r Ref) String() string {
	s := r.Path
	if s == "" {
		s = r.Symbol
	}
	if r.Lines != nil {
		s += ":" + strconv.Itoa(r.Lines.From)
		if r.Lines.To != r.Lines.From {
			s += "-" + strconv.Itoa(r.Lines.To)
		}
	}
	return s
}

// refPattern is the strict tier (note 11 addendum): a path with a slash or an
// extension, then :LINE or :LINE-LINE. Nothing fuzzy.
var refPattern = regexp.MustCompile(`(?:^|[\s(\[` + "`" + `"'])((?:[A-Za-z0-9_.\-]+/)*[A-Za-z0-9_\-][A-Za-z0-9_.\-]*\.[A-Za-z0-9]+|(?:[A-Za-z0-9_.\-]+/)+[A-Za-z0-9_.\-]+):([0-9]+)(?:-([0-9]+))?`)

// RefAt is the reference, as ExtractRefs finds them, that text has at byte
// at (in it, or at either of its ends), and the bytes [from, to) it takes
// there: never a piece of a longer one.
func RefAt(text string, at int) (r Ref, from, to int, ok bool) {
	for _, m := range refPattern.FindAllStringSubmatchIndex(text, -1) {
		if from, to = m[2], m[1]; at < from || at > to {
			continue
		}
		if r, err := ParseRef(text[from:to]); err == nil && r.Lines != nil {
			return r, from, to, true
		}
	}
	return Ref{}, 0, 0, false
}

// ExtractRefs finds PATH:LINE[-LINE] references in text, in order, each
// once, at most MaxRefs. It reports whether more were found than kept.
func ExtractRefs(text string) (refs []Ref, more bool) {
	seen := map[string]bool{}
	for _, m := range refPattern.FindAllStringSubmatch(text, -1) {
		from, err := strconv.Atoi(m[2])
		if err != nil || from < 1 {
			continue
		}
		to := from
		if m[3] != "" {
			if to, err = strconv.Atoi(m[3]); err != nil || to < from {
				continue
			}
		}
		r := Ref{Path: m[1], Lines: &LineRange{From: from, To: to}}
		if seen[r.String()] {
			continue
		}
		if len(refs) == MaxRefs {
			return refs, true
		}
		seen[r.String()] = true
		refs = append(refs, r)
	}
	return refs, false
}
