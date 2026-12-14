// Package claim is the one place that puts into words what a change set can
// claim (rulings R22.2, R23): the base and where it came from, the target,
// each with any name resolved through refs, and what is outside the claim.
// review/reviewdoc's base row and the editor's review pane take their words
// from here.
//
// There are two forms. Short is one line for a pane that has room for one:
// it names the source (a commit from the repository) and the limit of the
// promise, and nothing else. Long is the full statement: ids in full,
// paths, what is not compared. Neither promises anything against a hostile
// agent (ruling R25: the bar is an honest but careless agent): a base from
// the repository holds "only as far as the repository is honest" and names
// a ref it went through.
//
// Every string that came from outside (ids, paths, ref names) passes
// through the caller's escaping function, so each caller keeps its own
// printer (see internal/display for the family and why it is several).
// Build functions are generic over the caller's string type so that a
// caller with a typed printer gets that type back without a conversion.
//
// The claim is line-structured (Short is one line; Lines are "base: ",
// "target: ", "outside the claim: "), so no word may break a line: the
// caller's function should keep each word on one line (ui passes
// display.SafeLine, not display.Safe), and oneLine holds the structure
// even when it does not.
package claim

import (
	"strconv"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Worktree is the one sentence that says what no review of one working tree
// can see (ruling R25): Short ends with it and LongForm's last "outside the
// claim" line starts with it, so every output that states what a review
// covers says it, in these words and no others.
const Worktree = "changes outside this worktree are invisible to this review"

// What a review document promises, and what it only hints (rulings R36,
// R81), in the only words for them. They are never one: Shown is what the
// review is built to do, and the one run-time test of it (every changed hunk
// in exactly one item) says NotCovered when it fails; Ordered is a set of
// hints, and a hint that misses moves an item and hides nothing.
const (
	// Shown: every change of the change set is in exactly one item, shown
	// in full (the only fold is a reviewed item the person can open);
	// content over the size bound is named by its SHA-256 and never marked.
	Shown = "every change is shown in full, in exactly one item; content the review does not hold is named and cannot be marked"
	// Ordered is a set of hints and does not claim more.
	Ordered = "ordered important-first by hints, which may miss: a missed hint moves an item down and hides nothing"
	// NotCovered is the one warning line when the run-time test fails.
	// Nothing is blocked (rulings R55, R81); a tick is a tick (R115).
	NotCovered = "Check failed: this review may be missing or misstating changes."
)

// The claim holds of the working tree as the load read it (ruling R61).
// ChangedSinceLoaded replaces the verdict once a look at the tree by names
// and stats finds it moved, and Withdrawn heads the claim's own lines then;
// Unconfirmed while such a look is under way (or after one cancelled);
// NotChecked after one that ended without an answer (an error, its time
// bound), and NotCheckedReload heads the claim's own lines then, until a
// look or a reload returns.
// The reload key named is the editor's in every keymap it ships
// (ctrl-alt-L); ChangedReload and WithdrawnReload name another (a host's).
const (
	ChangedShort       = "changed since loaded"
	ChangedSinceLoaded = ChangedShort + ": ctrl-alt-L reloads"
	Withdrawn          = "WITHDRAWN (" + ChangedSinceLoaded + "): reflects state when loaded"
	Unconfirmed        = "checking for changes…"
	NotChecked         = "not checked"
)

// NotCheckedReload heads the claim's lines after a look at the tree ended
// without an answer, with key the reload key.
func NotCheckedReload(key string) string {
	return "NOT CHECKED (changes since loaded unknown: " + key + " reloads): reflects state when loaded"
}

// ChangedReload is ChangedSinceLoaded with key the reload key.
func ChangedReload(key string) string { return ChangedShort + ": " + key + " reloads" }

// WithdrawnReload is Withdrawn with key the reload key.
func WithdrawnReload(key string) string {
	return "WITHDRAWN (" + ChangedReload(key) + "): reflects state when loaded"
}

// Unsaved heads a review text read from disk while open files hold text
// that is not saved: names (safe, sorted), the first five by name.
func Unsaved(names []string) string {
	list := strings.Join(names[:min(len(names), 5)], ", ")
	if len(names) > 5 {
		list += " and " + strconv.Itoa(len(names)-5) + " more"
	}
	return "UNSAVED (edits in " + list + " are not in this answer): reflects what is saved on disk"
}

// The pane's plain words and short status lines; in full behind More (R77).
const (
	More             = "More"
	Less             = "Less"
	NoChanges        = "No changes yet."
	NoChangesFull    = "No changes against the session base yet."
	NotReloadedShort = "not reloaded"
	NotReloaded      = NotReloadedShort + ": showing last loaded review"
	TornShort        = "Files changed during load; incomplete"
)

// Since says in everyday words what the tree is compared with (R77).
func Since[T ~string](c Claim, esc func(string) T) T {
	id := c.Base.ID
	if c.Base.Source == changeset.SourceRepository {
		host := T("")
		if c.Base.ReadByHost {
			host = " (base read by host)"
		}
		if id == gitobj.SHA1.EmptyTree() || id == gitobj.SHA256.EmptyTree() {
			return "Changes since before the first commit" + host
		}
		kind := T("commit ")
		if id == c.Base.Tree {
			kind = "tree "
		}
		return "Changes since " + kind + oneLine(esc)(prefix(id)) + host
	}
	return "Changes since an unknown starting point"
}

// LapsedShort heads the listed lapsed marks in the default view.
func LapsedShort(n int) string {
	return "Lapsed marks (" + strconv.Itoa(n) + "):"
}

// NotReloadedWhy is Withdrawn's like while a load since has failed (R61).
func NotReloadedWhy(why string) string {
	return "WITHDRAWN (" + NotReloadedShort + ": " + why + "): reflects last loaded review"
}

// Status is a file's status as a head of the pane says it.
func Status(s changeset.Status) string {
	if s == changeset.WorktreeOnly {
		return "listed only" // true of each: permissions, nested, not examined
	}
	return s.String()
}

// Internals is the one line every output says of a .git unit (ruling B-a):
// "nothing is hidden" covers the worktree's files, and repository
// internals are not reviewed content. Such a unit is named, never marked,
// not counted toward what is reviewed, and does not make a command fail.
const Internals = ".git internals are not reviewed, marked, or counted"

// NotExamined is why an untracked nested repository, or a .git git does
// not take for a repository, cannot be marked: shown, never read, and
// outside the count. While any is shown the review is not done (the
// fallback, review lead 2026-12-08: a submodule's lifecycle can hide a
// change behind such a row; KNOWN-LIMITS).
const NotExamined = "not examined, not counted"

// NotExaminedCount is the review header's part for such items, "not done:
// 2 not examined".
func NotExaminedCount(n int) string { return "not done: " + Count(n) + " not examined" }

// NotExaminedWayOut is the wide header's part for such items, with the way
// out: "2 not examined: nested repository; ignore or remove".
func NotExaminedWayOut(n int) string {
	return Count(n) + " not examined: nested repository; ignore or remove"
}

// Marks counts a review's items by their marks, e.g. "12 reviewed · 4
// open": reviewed are items ticked (a tick is a tick, R115); open, items
// with no mark that applies. Items that cannot be marked and lapsed marks
// are named when there are any.
func Marks(reviewed, open, unmarkable, lapsed int) string {
	s := strconv.Itoa(reviewed) + " reviewed · " + strconv.Itoa(open) + " open"
	if unmarkable > 0 {
		s += " · " + strconv.Itoa(unmarkable) + " not markable"
	}
	if lapsed > 0 {
		s += " · " + strconv.Itoa(lapsed) + " lapsed"
	}
	return s
}

// HiddenWord ends FilesHidden.
const HiddenWord = " hidden"

// FilesHidden says how many of the review's files a hidden section holds,
// "6 files hidden": they are in the review, counted and open, and not
// shown (the editor's Show/Hide commands). Never "reviewed" or "shown".
func FilesHidden(n int) string {
	if n == 1 {
		return "1 file" + HiddenWord
	}
	return Count(n) + " files" + HiddenWord
}

// ChangedSinceTick heads the line under an item whose tick lapsed: the
// item's text changed since it was ticked (R115).
const ChangedSinceTick = "changed since tick"

// Promises returns the two promises as the lines every statement of a
// review's claim carries: "promise: " and "order: ".
func Promises() []string {
	return []string{"promise: " + Shown, "order: " + Ordered}
}

// Claim is what a change set can claim, as fields.
type Claim struct {
	// Base and Target are the change set's sides; Base.Source is the
	// source (zero: none stated).
	Base, Target changeset.Rev
	// Dir is the working tree the change set was loaded from.
	Dir string
	// Unclaimed counts the .git units below the top that a repository
	// base cannot hold; UnclaimedNames names some or all of them.
	Unclaimed      int
	UnclaimedNames []string
}

// Of returns the claim of cs.
func Of(cs *changeset.ChangeSet) Claim {
	return Claim{Base: cs.Base, Target: cs.Target, Dir: cs.Dir, Unclaimed: len(cs.Unclaimed), UnclaimedNames: cs.Unclaimed}
}

// Label names the base as the review's header and Short say it, in editor
// speak (R77): "base 1a2b3c4d5e6f · HEAD", its Age when over two weeks
// ("· 4 months old"), "· read by host" when the host
// read it, or "base X" (its name) with no source stated. It is no verdict
// and never a proof word (ruling R81): what is wrong is said apart, only
// when it is.
func Label[T ~string](c Claim, esc func(string) T) T {
	esc = oneLine(esc)
	if c.Base.Source == changeset.SourceRepository {
		s := "base " + esc(prefix(c.Base.ID))
		if c.Base.ByName && c.Base.Spec != prefix(c.Base.ID) { // a name not resolved yet is its id
			s += " · " + esc(c.Base.Spec)
		}
		if a := Age(c.Base.Time, time.Now()); a != "" {
			s += " · " + T(a)
		}
		if c.Base.ReadByHost {
			s += " · read by host"
		}
		return s
	}
	return "base " + esc(c.Base.String()) // no source stated: the base as it is named
}

// Age is how old a base committed at unix time t is at now, as Label says
// it when over two weeks: "2 weeks old", "4 months old", "1 year old"; one
// unit, rounded down. "" for two weeks or less, a commit dated after now
// (clock skew), or an unknown time (0).
func Age(t int64, now time.Time) string {
	days := (now.Unix() - t) / 86400
	if t <= 0 || days <= 14 {
		return ""
	}
	n, unit := days/7, "week"
	if m := days * 12 / 365; m >= 12 {
		n, unit = m/12, "year"
	} else if m >= 1 {
		n, unit = m, "month"
	}
	if n != 1 {
		unit += "s"
	}
	return strconv.FormatInt(n, 10) + " " + unit + " old"
}

// WorktreeShort is Worktree as Short says it.
const WorktreeShort = "this worktree only"

// shortID is the length of an id in the short form.
const shortID = 12

// ShortID returns the first 12 characters of id (or id if shorter), as the
// header, claim and notices show commit ids.
func ShortID(id string) string { return prefix(id) }

func prefix(s string) string {
	if len(s) > shortID {
		return s[:shortID]
	}
	return s
}

// Short is the claim on one line, in the header's words (Label), e.g.
//
//	base 0123456789ab · HEAD · this worktree only
//
// LongForm says the rest in full (the source, refs, what is outside).
func Short[T ~string](c Claim, esc func(string) T) T {
	esc = oneLine(esc)
	s := Label(c, esc)
	if !c.Target.IsWorktree() {
		s += " · target " + esc(prefix(c.Target.ID))
		if c.Target.ByName {
			s += " · " + esc(c.Target.Spec)
		}
	}
	return s + " · " + WorktreeShort
}

// BaseName names the claim's base in the words of Short, without the
// promise: "commit 0123456789ab (via refs HEAD)". It is how a comment on
// removed lines says which base they are from (comments.BaseSide.Label), so
// the pane, the prompt and the CLI name a base alike.
func BaseName[T ~string](c Claim, esc func(string) T) T {
	esc = oneLine(esc)
	if c.Base.Source == changeset.SourceRepository {
		return "commit " + esc(prefix(c.Base.ID)) + viaRefs(c.Base, esc)
	}
	return esc(c.Base.String())
}

func viaRefs[T ~string](r changeset.Rev, esc func(string) T) T {
	if !r.ByName {
		return ""
	}
	return " (via refs " + esc(r.Spec) + ")"
}

// Long is the full claim: Base and Target are the texts after "base: " and
// "target: ", Outside each text after "outside the claim: ".
type Long[T ~string] struct {
	Base, Target T
	Outside      []T
}

// LongForm returns the full claim. Its words are fixed by rulings R22.2,
// R23 and R25: the base line names the source as source=B|none, a commit's
// full id, and a name resolved through refs as spec=NAME.
func LongForm[T ~string](c Claim, esc func(string) T) Long[T] {
	esc = oneLine(esc)
	var l Long[T]
	refs := func(r changeset.Rev) T {
		if !r.ByName {
			return ""
		}
		return "; spec=" + esc(r.Spec) + " was resolved through refs, which the reviewed agent can rewrite"
	}
	switch c.Base.Source {
	case changeset.SourceRepository:
		spec := T("")
		if !c.Base.ByName && c.Base.Spec != "" && c.Base.Spec != c.Base.ID {
			spec = " spec=" + esc(c.Base.Spec)
		}
		if c.Base.ReadByHost {
			l.Base = "commit=" + esc(c.Base.ID) + " tree=" + esc(c.Base.Tree) + spec + " from the repository at " + esc(c.Dir) +
				" (source=B, base read by host): only as far as the host and repository are honest, and not against a hostile agent" + refs(c.Base)
		} else {
			l.Base = "commit=" + esc(c.Base.ID) + " tree=" + esc(c.Base.Tree) + spec + " from the repository at " + esc(c.Dir) +
				" (source=B), read with kaagaz's object reader: only as far as the repository is honest, and not against a hostile agent" + refs(c.Base)
		}
		l.Outside = append(l.Outside, "the top's own .git (hooks, config, refs, objects) is not compared")
		if c.Unclaimed > 0 {
			units := T(strconv.Itoa(c.Unclaimed)) + " .git units below the top, which a base from the repository cannot hold, are not compared"
			if c.Unclaimed == 1 {
				units = "1 .git unit below the top, which a base from the repository cannot hold, is not compared"
			}
			for i, n := range c.UnclaimedNames {
				if i == 0 {
					units += ": "
				} else {
					units += ", "
				}
				if i == 10 {
					units += "…"
					break
				}
				units += esc(n)
			}
			l.Outside = append(l.Outside, units)
		}
	default:
		l.Base = "rev=" + esc(c.Base.String()) + " (source=none): no source stated; only as far as whoever built the change set is honest"
	}
	l.Outside = append(l.Outside, Worktree+" (another worktree, another machine, the harness's own state)")
	if c.Target.IsWorktree() {
		l.Target = "working tree " + esc(c.Dir)
	} else {
		l.Target = "commit=" + esc(c.Target.ID) + " tree=" + esc(c.Target.Tree) + " from the repository, read like the base (source B)" + refs(c.Target)
	}
	return l
}

// Lines returns the long form as lines: "base: ", "target: ", then each
// "outside the claim: ".
func (l Long[T]) Lines() []T {
	out := []T{"base: " + l.Base, "target: " + l.Target}
	for _, o := range l.Outside {
		out = append(out, "outside the claim: "+o)
	}
	return out
}

// oneLine wraps the caller's escaping function so that no word can start a
// line of its own: a word whose escaped form still holds a line break (the
// caller's function keeps newlines) is escaped again from its Go quoted
// form, which has none. A path holding "\noutside the claim: ..." would
// otherwise forge a line of the claim.
func oneLine[T ~string](esc func(string) T) func(string) T {
	return func(s string) T {
		if t := esc(s); !strings.ContainsAny(string(t), "\n\r\v\f\u0085  ") {
			return t
		}
		return esc(strconv.Quote(s))
	}
}
