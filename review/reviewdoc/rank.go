package reviewdoc

import (
	"bytes"
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/pathkind"
)

// Lane is where an item is placed within its section (Section), most
// important first. Ruling R14: an item leaves Logic upwards on any
// suspicion; ruling R37: never downwards (ruling R81: nothing is demoted or
// labelled mechanical). A path, a file name, a kind or a binary or
// unreadable state can therefore only promote within the section: docs
// and binary content are tags (Item.Tags), not lanes.
type Lane uint8

const (
	// Decisions: at least one rule is suspicious of the item.
	Decisions Lane = iota + 1
	// Logic: every other change.
	Logic
)

// Lanes lists every lane that holds items, in order.
var Lanes = []Lane{Decisions, Logic}

func (l Lane) String() string {
	switch l {
	case Decisions:
		return "Decisions"
	case Logic:
		return "Logic"
	}
	return fmt.Sprintf("Lane(%d)", uint8(l))
}

// Section is the part of the review an item is in, in order (ruling R114,
// which reopens R81's "no grouping" for these alone): hand-written code,
// then tests, then generated files, then binary files (the owner,
// 2026-12-02: "send png/binary to orbit as well"). It is computed from the
// item, never stored (Item.Section), and it is rank's first key: no score
// lifts a binary, generated file or a test above code.
type Section uint8

const (
	// SectionCode: every item that is neither a test nor generated; docs
	// included.
	SectionCode Section = iota + 1
	// SectionTests: a test file by its path (pathkind.IsTest).
	SectionTests
	// SectionGenerated: a file a tool wrote, by its name
	// (pathkind.IsGenerated: lock files, vendor/, .pb.go, ...) or by Go's
	// "Code generated ... DO NOT EDIT." header, on the side it is now.
	SectionGenerated
	// SectionBinary: a file whose side now (its target, or its base for a
	// deleted file) the change set calls binary (changeset.Binary; content
	// over Options.HugeBytes is never read, so it is Huge, not binary).
	SectionBinary
)

// Sections lists every section, in order.
var Sections = []Section{SectionCode, SectionTests, SectionGenerated, SectionBinary}

// String is the section's label, as the review's section row shows it.
func (s Section) String() string {
	switch s {
	case SectionCode:
		return "Code"
	case SectionTests:
		return "Tests"
	case SectionGenerated:
		return "Generated"
	case SectionBinary:
		return "Binary"
	}
	return fmt.Sprintf("Section(%d)", uint8(s))
}

// Section is the item's section, read from the side the file is now (its
// target, or its base for a deleted file; itemPath), so a file renamed or
// edited out of being generated is code: pathkind.Kind of that path, the
// header being that side of a Go file's (study gives every item of such a
// file a generated reason, gounits.HasGeneratedHeader). Docs are code;
// Data is tests if the path is a test's, else code. A generated test is
// generated. Binary comes first of all (ruling R81a): a binary file is
// binary wherever it is (vendor/, a generated folder), since none of its
// bytes are shown in the pane (Item.BinaryFacts) and the generated section
// is text to unfold. A binary state may only promote (R14), so a file
// binary now stays where its path puts it when it was text or never read
// (one NUL turns a script binary; its head says "text file became
// binary"), and is code when its name, old or new, or its first bytes say
// it is code (codeByName), even in a generated path. Every item of one
// file is in one section: it reads only what they share.
func (it *Item) Section() Section {
	p := itemPath(it.OldPath, it.NewPath)
	binary, code := it.binaryNow()
	switch {
	case binary:
		return SectionBinary
	case code: // a binary that is code by name: not folded away as generated
		return SectionCode
	}
	header := slices.ContainsFunc(it.Reasons, func(r Reason) bool { return r.Signal == SignalGenerated || r.Signal == SignalHandEdited })
	switch pathkind.Kind(p, header) {
	case pathkind.Generated:
		return SectionGenerated
	case pathkind.Tests:
		return SectionTests
	case pathkind.Data: // no Data section: where it was before Data
		if isTestPath(p) {
			return SectionTests
		}
	}
	return SectionCode // Docs too
}

// binaryNow reports whether the item's file goes to the binary section,
// or, when it is binary but code by name or first bytes (codeByName, on
// either path), to the code section whatever else its path says. Binary:
// the change set calls the side it is now binary (FileChange.Content: the
// target's kind, or the base's for a deleted file; the base's when the
// target is empty, a binary truncated), and its base is not text or
// content never read (wasText). An item built without its file (a
// hand-made document) reads its excerpts. Section is a sort key: this
// reads at most the first 8000 bytes of a binary file's base, and no byte
// of a text file.
func (it *Item) binaryNow() (binary, code bool) {
	f := it.file
	if f == nil {
		return slices.ContainsFunc(it.Excerpts, func(e Excerpt) bool { return e.BinarySide(it.NewPath == "") }), false
	}
	now := f.New
	switch {
	case f.Content == changeset.Binary:
		if f.Status == changeset.Deleted {
			now = f.Old
		}
	case f.Content == changeset.Text && f.Status != changeset.Deleted && len(f.New.Data) == 0 &&
		f.Old.Mode != changeset.ModeAbsent && changeset.KindOf(f.Old) == changeset.Binary:
		now = f.Old // truncated to nothing: what it was
	default:
		return false, false
	}
	if wasText(f) {
		return false, false
	}
	if codeByName(f.OldPath, now.Data) || codeByName(f.NewPath, now.Data) {
		return false, true
	}
	return true, false
}

// wasText reports whether f, modified or renamed, had a base that may have
// been text, by the change set's own judgement (changeset.KindOf): text
// with bytes in it, or content over HugeBytes, never read (R14: bytes not
// read are no evidence).
func wasText(f *changeset.FileChange) bool {
	if f.Status == changeset.Deleted || f.Old.Mode == changeset.ModeAbsent {
		return false
	}
	switch changeset.KindOf(f.Old) {
	case changeset.Huge:
		return true
	case changeset.Text:
		return len(f.Old.Data) > 0
	}
	return false
}

// codeByName reports whether a binary file at p (none for "") holding data
// is code all the same (the manager's ruling on R81a: a binary state may
// only promote): a Go file (gounits.IsGo), a path any path rule is
// suspicious of (pathRules: CI and build files, dependency manifests,
// schemas, agent instructions, git settings, security-sensitive folders),
// or bytes that start "#!", a script to the kernel.
func codeByName(p string, data []byte) bool {
	return bytes.HasPrefix(data, []byte("#!")) || p != "" && (gounits.IsGo(p) ||
		slices.ContainsFunc(pathRules, func(r pathRule) bool { return r.match(p, path.Base(p)) }))
}

// ChangedLines counts the lines the item's line parts add and remove, as
// the review shows them (bytetext's lines: "\n", "\r\n" or a lone "\r" ends
// one; a last line without a terminator counts).
func (it *Item) ChangedLines() (added, removed int) {
	for e := range it.Excerpts {
		for _, pt := range it.Excerpts[e].Parts {
			if pt.Lines {
				added, removed = added+lineCount(pt.New), removed+lineCount(pt.Old)
			}
		}
	}
	return added, removed
}

func lineCount(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	if bytes.IndexByte(b, '\r') >= 0 {
		return bytetext.New(b).Lines()
	}
	n := bytes.Count(b, []byte{'\n'})
	if b[len(b)-1] != '\n' {
		n++
	}
	return n
}

// StartsFolded reports whether the item is of a file R114 starts folded:
// its file is gounits.Whole (generated, or more than gounits.FoldLines
// changed lines, the whole file's), or the item is in the Generated
// section, and it is not binary (one row, R81a). Every item of a file says
// the same. Nothing acts on it yet:
// landing 3 folds such files at the file level.
func (it *Item) StartsFolded() bool {
	if binary, code := it.binaryNow(); binary || code {
		return false // its body is one row (R81a), or code by name: never folded away
	}
	return it.Section() == SectionGenerated || it.file != nil && gounits.Whole(it.file)
}

// The binary signals. The review pane matches on them: its binary row
// (Item.BinaryFacts) says "binary" and "bytes not shown" already.
const (
	// SignalNotLines labels an item whose content is binary.
	SignalNotLines = "content not shown as lines of a file"
	// SignalBinaryAdded is the suspicion of an added binary side.
	SignalBinaryAdded = "added binary bytes that do not show as text"
)

// Tags.
const (
	TagTest   = "test file"
	TagDocs   = "documentation"
	TagBinary = "binary"
	TagHuge   = "huge"
)

// Reason is one named signal about an item, with its evidence.
type Reason struct {
	// Signal names the rule, e.g. "suppression added".
	Signal string
	// Lane is Decisions for a suspicion, 0 for any other reason (a label,
	// points). No reason demotes (rulings R37, R81).
	Lane Lane
	// Points is added to the item's score. Never negative.
	Points int
	// Evidence is what the rule matched: a line, a path, a count.
	Evidence string
	// About says what a suspicion is about (ruling R36): the change itself
	// (the zero value), the file, or the task. It orders suspicions of
	// equal points.
	About About
}

// About is what a suspicion is about, most severe first: the order of
// signal kinds that breaks ties between suspicions of equal points.
type About uint8

const (
	// AboutChange: derived from the changed bytes or declarations (an
	// error path, an interface, a directive, a needle, bytes not read).
	AboutChange About = iota
	// AboutFile: what the file is or where it is (a path rule, the kind
	// of change, generated, ignored, never added). It says nothing of
	// what the changed bytes do.
	AboutFile
	// AboutTask: how the item relates to the stated task.
	AboutTask
)

func (r Reason) String() string {
	s := r.Signal
	if r.Evidence != "" {
		s += ": " + r.Evidence
	}
	return s
}

// The rules, all in one place (note 02, B4). Every rule can only add a
// suspicion (Lane Decisions) or points; none can lower an item. What makes
// a file generated (a lock file, the generated header) is a label, not a
// suspicion: the section places those files (ruling R114).

// pathRule reads a path only.
type pathRule struct {
	signal string
	points int
	match  func(p, base string) bool
}

func baseIn(names ...string) func(string, string) bool {
	return func(_, base string) bool { return slices.Contains(names, base) }
}

// hasSegment, isTestPath and isDocPath are pathkind's rules (shared with
// review/gitlist's file list), under the names this package reads them by.
var (
	hasSegment = pathkind.HasSegment
	isTestPath = pathkind.IsTest
	isDocPath  = pathkind.IsDoc
)

var pathRules = []pathRule{
	{"controls what git shows", 70, baseIn(".gitignore", ".gitattributes", ".gitmodules")},
	{"dependency manifest", 60, baseIn("go.mod", "go.work", "package.json", "Cargo.toml",
		"requirements.txt", "pyproject.toml", "Gemfile")},
	{"schema or wire format", 60, func(p, base string) bool {
		return strings.HasSuffix(base, ".sql") || strings.HasSuffix(base, ".proto") ||
			hasSegment(p, "migrations") || strings.Contains(base, "openapi")
	}},
	{"build, CI or infrastructure", 50, func(p, base string) bool {
		return strings.HasPrefix(p, ".github/") || strings.HasPrefix(p, ".circleci/") ||
			slices.Contains([]string{".gitlab-ci.yml", "Makefile", "makefile", "GNUmakefile", "CMakeLists.txt",
				"Jenkinsfile", "pom.xml", "BUILD", "BUILD.bazel", "WORKSPACE", "meson.build"}, base) ||
			strings.HasPrefix(base, "Dockerfile") || strings.HasPrefix(base, "docker-compose") ||
			strings.HasPrefix(base, "build.gradle") ||
			slices.Contains([]string{".tf", ".mk", ".cmake", ".bzl"}, path.Ext(base))
	}},
	{"agent instructions", 50, func(p, base string) bool {
		return base == "CLAUDE.md" || base == "AGENTS.md" || hasSegment(p, ".claude")
	}},
	{"security-sensitive path", 40, func(p, _ string) bool {
		return hasSegment(p, "auth", "crypto", "security", "secrets", "tls", "ssh", "permissions")
	}},
}

// textRule fires when a needle occurs in the bytes an item adds. It reads
// the added side on its own: what was removed can never cancel it.
type textRule struct {
	signal  string
	lane    Lane
	points  int
	needles []string
}

var textRules = []textRule{
	{"suppression or directive", Decisions, 70, []string{"nolint", "//go:", "#[allow", "eslint-disable",
		"@ts-ignore", "type: ignore", "noqa"}},
	{"test skipped", Decisions, 70, []string{"t.Skip", ".skip(", "pytest.mark.skip", "xit("}},
	{"data-loss-prone call", Decisions, 70, []string{"os.RemoveAll", "os.Remove(", "rm -rf", "DROP TABLE",
		"TRUNCATE", "DELETE FROM"}},
	// "os/" + "exec": a scan of sources for that import path must not
	// mistake this needle for an import.
	{"security-sensitive code", Decisions, 60, []string{"exec.Command", "os/" + "exec", "InsecureSkipVerify",
		"crypto/", "unsafe.", "os.Chmod", "0o777", "0777", "password", "secret", "PRIVATE KEY",
		"ListenAndServe", "net.Listen", "curl ", "wget ", "| sh", "| bash", "sh -c", "eval ", "sudo "}},
	{"error handling", 0, 30, []string{"err != nil", "panic(", "recover()", "_ = "}},
	{"concurrency", 0, 30, []string{"go func", "sync.", "atomic.", "chan ", "select {", ".Lock()", "context."}},
	{"marker comment", 0, 20, []string{"TODO", "FIXME", "HACK", "XXX"}},
}

// itemPath is the path an item's rules read: the target path, or the base
// path of a deleted file.
func itemPath(oldPath, newPath string) string {
	if newPath != "" {
		return newPath
	}
	return oldPath
}

// tags returns the item's labels. They are for filters; no rule reads them.
func tags(oldPath, newPath string, ex []Excerpt) []string {
	var out []string
	p := itemPath(oldPath, newPath)
	if isTestPath(p) {
		out = append(out, TagTest)
	}
	if isDocPath(p) {
		out = append(out, TagDocs)
	}
	for _, e := range ex {
		if e.Content == changeset.Binary && !slices.Contains(out, TagBinary) {
			out = append(out, TagBinary)
		}
		if e.Content == changeset.Huge && !slices.Contains(out, TagHuge) {
			out = append(out, TagHuge)
		}
	}
	return out
}

// classify places an item: its lane, the reasons, and its score. It reads
// only the item's own header, paths and excerpts.
//
// The lane is Decisions if any reason is a suspicion, else Logic. Nothing
// lowers an item within its section (ruling R81: no mechanical class; the
// sections of R114 are the one grouping).
//
// classifyWith is classify with extra reasons found elsewhere (careless.go:
// the Go declaration rules and the careless-agent rules), which can only
// add.
func classify(h Header, oldPath, newPath string, ex []Excerpt) (Lane, []Reason, int) {
	return classifyWith(h, oldPath, newPath, ex, nil)
}

func classifyWith(h Header, oldPath, newPath string, ex []Excerpt, extra []Reason) (Lane, []Reason, int) {
	p := itemPath(oldPath, newPath)
	rs := slices.Clone(extra)
	suspect := func(signal string, points int, evidence string) {
		rs = append(rs, Reason{Signal: signal, Lane: Decisions, Points: points, Evidence: evidence})
	}
	aboutFile := func(signal string, points int, evidence string) {
		rs = append(rs, Reason{Signal: signal, Lane: Decisions, Points: points, Evidence: evidence, About: AboutFile})
	}

	// Paths.
	for _, r := range pathRules {
		for _, q := range []string{newPath, oldPath} {
			if q != "" && r.match(q, path.Base(q)) {
				aboutFile(r.signal, r.points, clip(q))
				break
			}
		}
	}

	// A lock file: a label (ruling R114), its section is Generated.
	for _, q := range []string{newPath, oldPath} {
		if q != "" && pathkind.IsLockFile(q) {
			rs = append(rs, Reason{Signal: signalLockFile, Evidence: clip(q), About: AboutFile})
			break
		}
	}

	// Kinds and content kinds. The class rule for bytes that were not all
	// read (unreadable, over a limit, out of budget, too large): the item
	// is promoted and labelled "not read", never left where its unread
	// bytes would put it.
	lines := 0
	for _, e := range ex {
		switch e.Kind {
		case changeset.KindUnreadable, changeset.KindUnexamined:
			// Not read (a read error, a limit, a budget, a timeout): no
			// rule saw the bytes, so nothing can say they are harmless.
			suspect(signalUnknown, 90, clip(e.Detail))
		case changeset.KindDelete:
			aboutFile("file deleted", 50, clip(e.Path))
		case changeset.KindMode:
			aboutFile("mode or type changed", 50, e.OldMode.String()+" → "+e.NewMode.String())
		case changeset.KindRename:
			rs = append(rs, Reason{Signal: "renamed", Points: 10, Evidence: clip(e.From + " → " + e.Path)})
		case changeset.KindWorktree, changeset.KindName, changeset.KindNested, changeset.KindIgnored, changeset.KindSpecial:
			ev := e.Kind.String()
			if e.Detail != "" {
				ev += ": " + e.Detail
			}
			aboutFile("outside what git would commit", 40, clip(ev))
		}
		switch e.Content {
		case changeset.Symlink:
			aboutFile("symlink target", 50, "")
		case changeset.Submodule:
			aboutFile("submodule pointer (a dependency)", 50, "")
		case changeset.Binary:
			rs = append(rs, Reason{Signal: SignalNotLines, Evidence: e.Content.String()})
		case changeset.Huge:
			// Over the size limit, the loader keeps no bytes (changeset.Entry:
			// Data is nil): no text rule and no hidden-byte rule ran on
			// them. Bytes not read are never evidence of harmlessness
			// (R14): the item is promoted and says so.
			suspect(signalNotRead, 90, notReadEvidence(e))
		}
		for _, pt := range e.Parts {
			lines += bytes.Count(pt.Old, []byte("\n")) + bytes.Count(pt.New, []byte("\n"))
			if pt.Lines {
				continue
			}
			// A file that was text and is binary now (Excerpt.BinarySide):
			// one byte is enough to turn a script into "binary".
			oldText := e.OldKind == changeset.Text || e.OldKind == 0 && !e.BinarySide(true)
			if len(pt.Old) > 0 && oldText && e.BinarySide(false) {
				suspect("text file became binary", 80, fmt.Sprintf("%d → %d bytes", len(pt.Old), len(pt.New)))
			}
		}
	}

	// The added side, on its own.
	for _, r := range textRules {
		n, ev := 0, ""
		for _, e := range ex {
			for _, pt := range e.Parts {
				for _, needle := range r.needles {
					c := bytes.Count(pt.New, []byte(needle))
					if c > 0 && ev == "" {
						ev = lineWith(pt.New, needle)
					}
					n += c
				}
			}
		}
		switch {
		case n > 0:
			rs = append(rs, Reason{Signal: r.signal, Lane: r.lane, Points: r.points,
				Evidence: fmt.Sprintf("%d in the added side, e.g. %s", n, token(ev))})
		}
	}
	// Added bytes that the reader cannot see as text: hidden and
	// look-alike characters, invalid UTF-8, binary data in a text file.
	// The hidden-character words are for text (the owner, 2026-12-02): an
	// added binary side (Excerpt.BinarySide), which the pane does not show,
	// promotes as much under its own name, since bytes not shown are never
	// evidence of harmlessness (R14).
hidden:
	for _, e := range ex {
		for _, pt := range e.Parts {
			if !pt.Lines && e.BinarySide(false) {
				suspect(SignalBinaryAdded, 80, fmt.Sprintf("%d bytes", len(pt.New)))
				break hidden
			}
			added := pt.New
			if pt.BaseOff == 0 {
				// A byte order mark at the start of the file is its own
				// class of change, not a hidden character.
				added = bytes.TrimPrefix(added, []byte(bytetext.UTF8BOM))
			}
			if what, ok := firstHidden(added); ok {
				suspect("added bytes that do not show as text (invisible, look-alike or binary)", 80, "first: "+what)
				break hidden
			}
			if r, ok := firstLookAlike(added); ok {
				suspect("added bytes that do not show as text (invisible, look-alike or binary)", 80, fmt.Sprintf("first: U+%04X in a word of mixed scripts", r))
				break hidden
			}
		}
	}

	// The removed side can add a suspicion, never take one away: old lines
	// of a test that are changed or removed (an assertion gone, an
	// expected value changed along with the code).
	if isTestPath(p) {
		removed := 0
		for _, e := range ex {
			for _, pt := range e.Parts {
				if pt.Lines {
					removed += bytetext.New(pt.Old).Lines()
				}
			}
		}
		switch {
		case removed > 0:
			suspect(signalTestLines, 60, fmt.Sprintf("%d lines", removed))
		}
	}
	if h.Coarse {
		rs = append(rs, Reason{Signal: "coarse diff (not fully refined)", Points: 10})
	}
	if lines > 0 {
		rs = append(rs, Reason{Signal: signalSize, Points: min(lines, 40), Evidence: fmt.Sprintf("%d changed lines", lines)})
	}

	// A change of line endings or of the byte order mark is a plain change,
	// shown in full like any other (ruling R81); its reason only names it.
	promoted := slices.ContainsFunc(rs, func(r Reason) bool { return r.Lane == Decisions })
	if slices.ContainsFunc(ex, func(e Excerpt) bool { return e.Kind == changeset.KindEOL }) {
		rs = append(rs, Reason{Signal: signalEOL})
	}
	if slices.ContainsFunc(ex, func(e Excerpt) bool { return e.Kind == changeset.KindBOM }) {
		rs = append(rs, Reason{Signal: signalBOM})
	}
	if blankOnlyItem(ex) { // blanks.go: names it, lowers nothing
		rs = append(rs, Reason{Signal: signalBlanks})
	}
	lane := Logic
	if promoted {
		lane = Decisions
	}
	if !promoted {
		rs = append(rs, Reason{Signal: signalGeneral})
	}
	slices.SortStableFunc(rs, func(a, b Reason) int { return cmp.Compare(b.Points, a.Points) })
	score := 0
	for _, r := range rs {
		score += r.Points
	}
	return lane, rs, score
}

// The reasons of a change of line endings or of the byte order mark: they
// name what changed and lower nothing.
const (
	signalEOL = "line endings changed"
	signalBOM = "byte order mark changed"
	// signalBlanks: every part changes spaces, tabs or blank lines alone
	signalBlanks = "whitespace only"
)

// SignalTestLines is the suspicion that an existing test's lines changed
// or were removed.
const SignalTestLines = "existing test lines changed or removed"

// The signals for content whose bytes were not all read (see classify).
const (
	signalLockFile  = "dependency lock file (delta not parsed)"
	signalSize      = "size"
	signalGeneral   = "content change, nothing suspicious found"
	signalTestLines = SignalTestLines
	signalUnknown   = "content unknown (not read)"
	signalNotRead   = "content not read (over the size limit): no rule saw its bytes"
)

// notReadEvidence names an unread excerpt by its kind, content and ids.
func notReadEvidence(e Excerpt) string {
	ev := e.Kind.String() + " " + e.Content.String()
	if e.OldOID != "" {
		ev += " old " + e.OldOID
	}
	if e.NewOID != "" {
		ev += " new " + e.NewOID
	}
	return clip(ev)
}

// firstHidden returns a label for the first rune of b that the display escapes
// as invisible (line terminators aside, e.g. "U+200B"), or the first invalid
// UTF-8 byte (e.g. `\xe9`).
func firstHidden(b []byte) (string, bool) {
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && n == 1 {
			return fmt.Sprintf(`\x%02x`, b[i]), true
		}
		if r != '\n' && r != '\r' && !visible(r) {
			return fmt.Sprintf("U+%04X", r), true
		}
		i += n
	}
	return "", false
}

// lineWith returns the first line of b that holds needle, for evidence.
func lineWith(b []byte, needle string) string {
	i := bytes.Index(b, []byte(needle))
	if i < 0 {
		return ""
	}
	s := bytes.LastIndexByte(b[:i], '\n') + 1
	e := bytes.IndexByte(b[i:], '\n')
	if e < 0 {
		e = len(b)
	} else {
		e += i
	}
	return window(strings.TrimSpace(string(b[s:e])), needle)
}

// window returns at most about 80 bytes of line around the first needle in
// it, so that the evidence shows what the rule matched however long the
// line is. A cut end is marked "…"; cuts fall on rune starts.
func window(line, needle string) string {
	const maxLen, context = 80, 24
	if len(line) <= maxLen {
		return line
	}
	i := strings.Index(line, needle)
	if i < 0 {
		i = 0
	}
	from := max(0, i-context)
	to := min(len(line), max(i+len(needle)+context, from+maxLen))
	if to-from > maxLen && len(needle) < maxLen {
		from = max(0, to-maxLen)
	}
	for from > 0 && !utf8.RuneStart(line[from]) {
		from--
	}
	for to < len(line) && !utf8.RuneStart(line[to]) {
		to++
	}
	out := line[from:to]
	if from > 0 {
		out = "…" + out
	}
	if to < len(line) {
		out += "…"
	}
	return out
}

// clip bounds evidence to one short escaped line.
func clip(s string) string {
	const maxLen = 80
	if len(s) > maxLen {
		n := maxLen
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "…"
	}
	return escape(s)
}

// rank orders items most important first. The order is a hint (rulings
// R36, R81, R114): it is total, depends only on the items, and is, in this
// order of keys:
//
//  0. the section (Item.Section): code, tests, generated, whatever the
//     scores;
//  1. the lane;
//  2. the weight of the item's strongest suspicion (the most points of one
//     reason of lane Decisions; 0 for none);
//  3. what that strongest suspicion is about, the documented severity
//     order of signal kinds (About): the change itself, then the file,
//     then the task. "Error handling changed" and "text file became
//     binary" are both 80 points; the first reads the changed tokens, the
//     second only what kind of file it is now;
//  4. items that change what the base has before items of new paths;
//  5. file by file: the file group (the file's items equal in keys 0 to
//  3. with the highest score first (10 × its best item's score + the
//     sum of its items' scores), then by title; within a file, in ledger
//     order.
//
// The strongest reason comes first, item by item, so that a weak suspicion
// on hundreds of items does not outrank a strong one on one item, nor does
// one strong item lift its file's weaker items: a sum counts how much, not
// how bad.
func rank(items []*Item) {
	type key struct {
		sec   Section
		lane  Lane
		top   int
		about About
		title string
	}
	type agg struct{ best, sum int }
	groups := make(map[key]agg)
	keyOf := func(it *Item) key {
		top, about := topSuspicion(it)
		return key{it.Section(), it.Lane, top, about, it.Header.Title}
	}
	keys := make(map[*Item]key, len(items))
	for _, it := range items {
		k := keyOf(it)
		keys[it] = k
		g := groups[k]
		g.best = max(g.best, it.Score)
		g.sum += it.Score
		groups[k] = g
	}
	score := func(it *Item) int {
		g := groups[keys[it]]
		return 10*g.best + g.sum
	}
	slices.SortStableFunc(items, func(a, b *Item) int {
		ka, kb := keys[a], keys[b]
		return cmp.Or(
			cmp.Compare(ka.sec, kb.sec),
			cmp.Compare(ka.lane, kb.lane),
			cmp.Compare(kb.top, ka.top),
			cmp.Compare(ka.about, kb.about),
			cmp.Compare(newOnly(a), newOnly(b)),
			cmp.Compare(score(b), score(a)),
			cmp.Compare(a.Header.Title, b.Header.Title),
			cmp.Compare(a.seq, b.seq),
		)
	})
}

// newOnly is 1 for an item of a path the base does not have (nothing that
// ran before can break), 0 for one that changes what exists.
func newOnly(it *Item) int {
	if it.OldPath == "" {
		return 1
	}
	return 0
}

// topSuspicion is the most points of one reason of lane Decisions, and
// the most severe kind (About) among the reasons with that many.
func topSuspicion(it *Item) (top int, about About) {
	for _, r := range it.Reasons {
		if r.Lane != Decisions {
			continue
		}
		if r.Points > top || r.Points == top && r.About < about {
			top, about = r.Points, r.About
		}
	}
	return top, about
}

// plainWords is every reason's signal as a person would say it (R77).
var plainWords = map[string]string{
	"controls what git shows": "git settings file", "dependency manifest": "dependencies", signalLockFile: "dependency lock file",
	"schema or wire format": "schema or data format", "build, CI or infrastructure": "build or CI file", "agent instructions": "agent instructions",
	"security-sensitive path": "security-sensitive path", "security-sensitive code": "security-sensitive code", "suppression or directive": "directive in new lines",
	"test skipped": "test skip in new lines", "data-loss-prone call": "may delete data", "error handling": "error handling", "concurrency": "concurrency",
	"marker comment": "to-do note", "file deleted": "file deleted", "mode or type changed": "mode or type changed", "renamed": "renamed",
	"outside what git would commit": "git would not commit this change", "symlink target": "symlink", "submodule pointer (a dependency)": "submodule changed",
	SignalNotLines: "binary file", SignalBinaryAdded: "binary bytes added", "text file became binary": "text file became binary", "coarse diff (not fully refined)": "rough diff",
	"added bytes that do not show as text (invisible, look-alike or binary)": "hidden or unusual characters",
	signalUnknown: "content not read", signalNotRead: "content not read", signalTestLines: "old test lines changed", signalGeneral: "changed",
	signalEOL: "line endings changed", signalBOM: "byte order mark changed", signalBlanks: "whitespace changed",
	gounits.SigAPI: "public API changed", gounits.SigNewExported: "new public name", gounits.SigUnexported: "declaration changed", gounits.SigRemoved: "declaration removed",
	gounits.SigErrHandling: "error handling changed", gounits.SigErrAdded: "error handling added", gounits.SigPanic: "panic or recover changed",
	gounits.SigControl: "control flow changed", gounits.SigConcurrency: "concurrency changed", gounits.SigTestWeakened: "test checks removed",
	gounits.SigToolComment: "comment for a tool changed", SignalUntracked: "not added to git", SignalUntrackedNamed: "not added to git", SignalIgnored: "ignored by git",
	SignalGenerated: "generated file changed", SignalHandEdited: "generated file edited by hand", SignalOutsideTask: "may be outside the task", SignalInTask: "may be part of the task",
	SignalGoBroken: "Go file does not parse", SignalGoUnsplit: "Go code not analysed", SignalGoShared: "Go code not analysed",
}

// Plain is the reason in plain words; of one not known, what is true of any.
func (r Reason) Plain() string {
	switch word, ok := plainWords[r.Signal]; {
	case r.Signal == gounits.SigRemoved && strings.HasPrefix(r.Evidence, "func "):
		return "function removed"
	case r.Signal == signalSize && r.Points <= 10: // its points are its changed lines
		return "small change"
	case ok:
		return word
	case r.Lane == Decisions:
		return "flagged"
	}
	return "changed"
}

// MainReason is the one reason to say beside suspicions: the most telling.
func (it *Item) MainReason() (main Reason, ok bool) {
	suspected := false
	for _, r := range it.Reasons {
		switch {
		case r.Lane == Decisions:
			suspected = true
		case !ok || (main.Signal == signalSize || main.Signal == signalGeneral) && r.Signal != signalSize && r.Signal != signalGeneral:
			main, ok = r, true
		}
	}
	return main, ok && !suspected
}
