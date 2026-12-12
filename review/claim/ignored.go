package claim

import (
	"strconv"
	"strings"
	"time"
)

// IgnoredGroup is one group of the paths a review leaves out because an
// ignore rule matches them and git does not track them: the topmost
// ignored folder holding them, or (Name "") the ignored files outside any
// ignored folder.
type IgnoredGroup struct {
	// Name is the folder ("build/"), "" for files outside any ignored
	// folder.
	Name string
	// Whole: the folder itself was left out; nothing in it was listed, so
	// what it holds is not counted.
	Whole bool
	// Files counts the files of the group left out one by one; Folders the
	// ignored folders inside it left out whole (their content not
	// counted).
	Files, Folders int
}

// IgnoredNotShown is the one line a review says of the ignored paths it
// leaves out (ruling R104: the review shows what git reports): n paths in
// all (a folder left out whole is one path; what it holds is not counted,
// and the line says so whenever one was), and the first max of groups,
// escaped by esc. "" when n is 0: nothing is said.
//
// asOf, when not zero, is when the paths were named (the last load: they
// are refreshed only by a load): " as of 15:04" in local time.
//
// rulesChanged adds that git's local settings changed (LocalRulesChanged).
func IgnoredNotShown[T ~string](n int, groups []IgnoredGroup, max int, asOf time.Time, rulesChanged bool, esc func(string) T) T {
	if n <= 0 {
		if rulesChanged {
			return T(esc(LocalRulesChanged))
		}
		return ""
	}
	var b strings.Builder
	if n == 1 {
		b.WriteString("1 ignored path is not shown")
	} else {
		b.WriteString(Count(n) + " ignored paths are not shown")
	}
	uncounted := false
	for _, g := range groups {
		uncounted = uncounted || g.Whole || g.Folders > 0
	}
	if !asOf.IsZero() {
		b.WriteString(" as of " + asOf.Local().Format("15:04"))
	}
	if uncounted {
		b.WriteString(" (ignored folders not counted)")
	}
	one := oneLine(esc)
	for i, g := range groups {
		if i == max {
			b.WriteString(", " + AndMore(len(groups)-max, false))
			break
		}
		if i == 0 {
			b.WriteString(": ")
		} else {
			b.WriteString(", ")
		}
		b.WriteString(IgnoredGroupText(g, one))
	}
	if rulesChanged {
		b.WriteString("; " + LocalRulesChanged)
	}
	return T(b.String())
}

// LocalRulesChanged ends the ignored line (or is the line, with nothing
// ignored) when git's local settings changed: .git/info/exclude or the
// file core.excludesFile names since the base, or those, the hooks folder
// or the repository's config since the session's first load (R117 B):
// what hides paths or runs here, and no diff shows.
const LocalRulesChanged = "local git settings changed"

// IgnoredGroupText is one group as IgnoredNotShown and the opened line's
// list say it: "build/ (folder)", "logs/ (12)", "out/ (12 and 2
// folders)", "3 other files".
func IgnoredGroupText[T ~string](g IgnoredGroup, esc func(string) T) string {
	if g.Name == "" {
		if g.Files == 1 {
			return "1 other file"
		}
		return Count(g.Files) + " other files"
	}
	name := string(oneLine(esc)(g.Name))
	switch {
	case g.Whole:
		return name + " (folder)"
	case g.Folders == 0:
		return name + " (" + Count(g.Files) + ")"
	case g.Folders == 1:
		return name + " (" + Count(g.Files) + " and 1 folder)"
	}
	return name + " (" + Count(g.Files) + " and " + Count(g.Folders) + " folders)"
}

// Count writes n with thousands separated by commas: 4,812.
func Count(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}
