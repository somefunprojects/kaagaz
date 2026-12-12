package reviewdoc

// The rules for what an honest but careless agent does (ruling R25), and
// the Go declaration rules (note 02 B2, B4), as reasons on items. Every one
// only adds a suspicion or points (R14): a fact that is missing or wrong can
// only fail to promote. They are hints: one that misses moves an item
// down and hides nothing (ruling R81).

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// The careless-agent signals, by name. A reader (the review pane) may
// match on these; they are stable.
const (
	SignalUntracked       = "created and never added to git"
	SignalUntrackedNamed  = "not added to git, but named in the task or summary"
	SignalIgnored         = "ignored file changed: git will not commit or push it" // no longer produced (R104: ignored paths are no items)
	SignalGenerated       = "generated file changed (regenerate rather than edit)"
	SignalHandEdited      = "generated file hand-edited: nothing else in its directory changed, so its input did not"
	SignalOutsideTask     = "outside the stated task (approximate)"
	SignalInTask          = "in the stated task (approximate)"
	SignalGoBroken        = "Go file does not parse; shown as hunks"
	SignalGoUnsplit       = "Go declarations not read; shown as hunks"
	SignalGoShared        = "Go declaration shared with another item (the change set was not split by declaration); Go rules not applied"
	taskWordChars         = "_./-"
	generatedHeaderReason = `has the line "// Code generated ... DO NOT EDIT."`
)

// TaskLink is how an item relates to the stated task (Options.Task and
// Options.Summary), by a cheap rule that uses no list of names (ruling
// R36): a path or declaration name of the item is a word of the task text,
// or the item uses, in Go's own spelling, a declaration of the change set
// that the text names (linkTask). A hint: a word can name something else,
// and an edit can belong to the task without naming anything. Nil when no
// task text was given.
type TaskLink struct {
	// Outside is set when nothing links the item to the task text; the
	// item then carries the suspicion SignalOutsideTask.
	Outside bool
	// Word is the word of the task text that names the item (Hops 0).
	Word string
	// Via is the name, declared by the item From and named by the text,
	// that the item uses (Hops 1).
	Via  string
	From ContentID
	Hops int
}

// facts is what derive knows about every item before it classifies them.
type facts struct {
	file  *changeset.FileChange
	unit  gounits.Unit
	goOK  bool     // the Go rules ran on the item
	names []string // path names and declaration names (the task index)
	// bare: the identifiers of the item's changed lines that no "." comes
	// before; qual: "a.b" for each identifier b right after "a.".
	bare, qual map[string]bool
	dir        string   // the directory of the item's file
	pkgs       []string // what its package is called: the clause's name, the directory's
	extra      []Reason
}

// taskWords splits text into the words a path or identifier can be.
func taskWords(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(text, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r > 0x7F || strings.ContainsRune(taskWordChars, r))
	}) {
		w = strings.Trim(w, "./-")
		if w != "" {
			out[w] = true
		}
	}
	return out
}

// pathNames are the words that name a file: its path, base name, base name
// without extension, directory and the directory's last element.
func pathNames(p string) []string {
	if p == "" {
		return nil
	}
	base := path.Base(p)
	out := []string{p, base}
	if stem := strings.TrimSuffix(base, path.Ext(base)); stem != "" && stem != base {
		out = append(out, stem)
	}
	if d := path.Dir(p); d != "." {
		out = append(out, d)
		if db := path.Base(d); db != d {
			out = append(out, db)
		}
	}
	return out
}

// identifiers puts the identifiers of b into bare (no "." right before)
// and, as "a.b", into qual (b right after "a.").
func identifiers(b []byte, bare, qual map[string]bool) {
	start, prev := -1, ""
	prevEnd := -1
	for i := 0; i <= len(b); i++ {
		c := byte(0)
		if i < len(b) {
			c = b[i]
		}
		word := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		switch {
		case word && start < 0:
			start = i
		case !word && start >= 0:
			w := string(b[start:i])
			if w[0] < '0' || w[0] > '9' {
				dotted := start > 0 && b[start-1] == '.'
				if !dotted {
					bare[w] = true
				} else if prevEnd == start-1 {
					qual[prev+"."+w] = true
				}
				prev, prevEnd = w, i
			}
			start = -1
		}
	}
}

// study works out every item's facts: its Go unit, the careless-agent
// reasons and its names. It runs before classify.
func study(l *ledger.Ledger, items []*Item, o Options) []*facts {
	defer o.Analyses.Done() // the load's last user (gounits.Analyses)
	cs := l.ChangeSet
	out := make([]*facts, len(items))
	analyses := map[*changeset.FileChange]*gounits.Analysis{}
	generated := map[*changeset.FileChange]bool{}
	// Directories with a changed file that is not generated: a generated
	// file there may have changed because its input did.
	inputs := map[string]int{}
	for _, f := range cs.Files {
		// Go's own convention, on the side the review places the file by
		// (the target's, or the base's for a deleted file): one rule for
		// this label, the item's section (Item.Section) and its unit
		// (gounits.Whole)
		g := gounits.HeaderNow(f)
		generated[f] = g
		if !g {
			inputs[path.Dir(f.Path())]++
		}
	}
	last := make(map[*changeset.FileChange]int, len(cs.Files)) // each file's last item
	for i, it := range items {
		u, _ := l.Unit(it.Unit)
		last[u.File] = i
	}
	mention := taskWords(o.Task + "\n" + o.Summary)
	hasMention := len(mention) > 0
	var baseOwner map[string]*changeset.FileChange
	if hasMention {
		baseOwner = make(map[string]*changeset.FileChange, len(cs.Files))
		for _, f := range cs.Files {
			for _, q := range [2]string{f.OldPath, f.NewPath} {
				if q == "" {
					continue
				}
				b := path.Base(q)
				if prev, seen := baseOwner[b]; !seen {
					baseOwner[b] = f
				} else if prev != f {
					baseOwner[b] = nil
				}
			}
		}
	}
	for i, it := range items {
		u, _ := l.Unit(it.Unit)
		f := u.File
		x := &facts{file: f}
		if hasMention {
			x.bare = map[string]bool{}
			x.qual = map[string]bool{}
		}
		out[i] = x
		a, ok := analyses[f]
		if !ok {
			a = o.Analyses.Analyze(f)
			analyses[f] = a
		}
		if last[f] == i {
			// this file's last item: its analysis is not needed again (the
			// signals below read only x.unit), so it goes now, not with study
			delete(analyses, f)
		}
		suspect := func(signal string, points int, evidence string) {
			x.extra = append(x.extra, Reason{Signal: signal, Lane: Decisions, Points: points, Evidence: evidence})
		}
		aboutFile := func(signal string, points int, evidence string) {
			x.extra = append(x.extra, Reason{Signal: signal, Lane: Decisions, Points: points, Evidence: evidence, About: AboutFile})
		}
		hasLines := false
		for _, e := range it.Excerpts {
			for _, pt := range e.Parts {
				if hasMention {
					identifiers(pt.Old, x.bare, x.qual)
					identifiers(pt.New, x.bare, x.qual)
				}
				hasLines = hasLines || pt.Lines
			}
		}
		if a != nil && hasLines {
			if a.Problem != "" {
				if a.NewProblem {
					suspect(SignalGoBroken, 60, clip(a.Problem))
				} else {
					x.extra = append(x.extra, Reason{Signal: SignalGoUnsplit, Points: 10, Evidence: clip(a.Problem)})
				}
			} else {
				x.unit = a.Unit(hunksOf(l, it), isTestPath(itemPath(it.OldPath, it.NewPath)))
				x.goOK = true
				it.Decls = slices.Clone(x.unit.Decls)
				if f.Status != changeset.Deleted {
					it.Head = a.UnitHead(x.unit.Decls)
				}
				fl := a.Flow(x.unit.Decls)
				it.Flow = &fl
			}
		}
		if hasMention {
			x.names = append(pathNames(it.NewPath), pathNames(it.OldPath)...)
			x.names = append(x.names, x.unit.Names...)
			x.dir = path.Dir(itemPath(it.OldPath, it.NewPath))
			x.pkgs = []string{a.Package(), path.Base(x.dir)}
			x.names = append(x.names, qualifiedNames(x.unit.Decls, x.pkgs...)...)
		}
		if generated[f] {
			// A label, not a suspicion (ruling R114): the item's section is
			// Generated (Item.Section reads this reason), below all code.
			sig := SignalGenerated
			if inputs[path.Dir(f.Path())] == 0 {
				sig = SignalHandEdited
			}
			x.extra = append(x.extra, Reason{Signal: sig, Evidence: generatedHeaderReason, About: AboutFile})
		}
		// A path new in the target, however the ledger reads its history:
		// added, or the new side of a rename or copy it inferred (an mv or
		// cp never added to git looks like a rename; git itself would see
		// the old path deleted and this one untracked).
		newPath := f.Status == changeset.Added || f.Status == changeset.Renamed || f.Status == changeset.Copied
		if p := it.NewPath; o.Facts != nil && p != "" && newPath {
			if tracked, known := o.Facts.Tracked(p); known && !tracked {
				w := ""
				if hasMention {
					ub := ""
					if b := path.Base(p); baseOwner[b] == f {
						ub = b
					}
					w = firstWord(mention, p, ub)
				}
				if w != "" {
					x.extra = append(x.extra, Reason{Signal: SignalUntrackedNamed, Evidence: clip(w)})
				} else {
					ev := "the index does not hold " + clip(p) + "; the task and summary do not name it"
					if it.OldPath != "" && it.OldPath != p {
						ev = "the index does not hold " + clip(p) + " (read as " + f.Status.String() + " from " + clip(it.OldPath) + "); the task and summary do not name it"
					}
					aboutFile(SignalUntracked, 70, ev)
				}
			}
		}
	}
	// The Go rules compare whole declarations, so they speak for an item
	// only when no other item has hunks in its declarations: a change set
	// split by review/gounits always gives that. Otherwise the item says so
	// and stays where its other reasons put it.
	owners := map[*changeset.FileChange]map[string]int{}
	for _, x := range out {
		if !x.goOK {
			continue
		}
		if owners[x.file] == nil {
			owners[x.file] = map[string]int{}
		}
		for _, k := range x.unit.Decls {
			owners[x.file][k]++
		}
	}
	for _, x := range out {
		if !x.goOK {
			continue
		}
		shared := ""
		for _, k := range x.unit.Decls {
			if owners[x.file][k] > 1 {
				shared = k
				break
			}
		}
		if shared != "" {
			x.unit.Signals = nil
			x.extra = append(x.extra, Reason{Signal: SignalGoShared, Points: 10, Evidence: clip(shared)})
			continue
		}
		for _, s := range x.unit.Signals {
			r := Reason{Signal: s.Signal, Points: s.Points, Evidence: clip(s.Evidence)}
			if s.Suspect {
				r.Lane = Decisions
			}
			x.extra = append(x.extra, r)
		}
	}
	if o.Task != "" || o.Summary != "" {
		linkTask(items, out, mention)
	}
	return out
}

func firstWord(words map[string]bool, names ...string) string {
	for _, n := range names {
		if words[n] {
			return n
		}
	}
	return ""
}

// declNamesOfKey: the names a key declares; for a method's key ("func (T)
// M") none that an identifier can equal, so a method links nothing by its
// name (linkTask).
func declNamesOfKey(k string) []string {
	k, _, _ = strings.Cut(k, "#")
	_, rest, ok := strings.Cut(k, " ")
	if !ok {
		return nil
	}
	return strings.Split(rest, ",")
}

// uniqueBase is p's base name when no other path of the change set has
// that base name, else "": a word excuses a file only when it picks out
// that one path (review of M3: "main.go" in a summary means the tracked
// cmd/app/main.go, not a tools/scratch/main.go left behind).
func uniqueBase(cs *changeset.ChangeSet, p string) string {
	b := path.Base(p)
	for _, f := range cs.Files {
		if f.NewPath == p || f.OldPath == p {
			continue // p's own file, renamed or not
		}
		for _, q := range []string{f.OldPath, f.NewPath} {
			if q != "" && path.Base(q) == b {
				return ""
			}
		}
	}
	return b
}

// qualifiedNames are the names Go programmers and go doc give the
// declarations of keys: T.M for a method, and pkg.N, pkg.T.M, pkg.M with the
// package clause's name and the directory's (when they differ).
func qualifiedNames(keys []string, pkgs ...string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, k := range keys {
		k, _, _ = strings.Cut(k, "#")
		var names []string
		switch {
		case strings.HasPrefix(k, "func ("):
			recv, name, ok := strings.Cut(strings.TrimPrefix(k, "func ("), ") ")
			if !ok {
				continue
			}
			add(recv + "." + name)
			names = append(names, recv+"."+name, name) // go doc pkg.Method too
		case strings.HasPrefix(k, "func "):
			names = append(names, strings.TrimPrefix(k, "func "))
		case strings.HasPrefix(k, "type "):
			names = append(names, strings.Split(strings.TrimPrefix(k, "type "), ",")...)
		}
		for _, p := range pkgs {
			if p == "" || p == "." || p == "/" {
				continue
			}
			for _, n := range names {
				add(p + "." + n)
			}
		}
	}
	return out
}

// hunksOf returns the hunks of an item's changes.
func hunksOf(l *ledger.Ledger, it *Item) (hs []diffcore.Hunk) {
	for _, id := range it.Atoms {
		if a, ok := l.Atom(id); ok && a.Change.Kind == changeset.KindHunk {
			hs = append(hs, a.Change.Hunks...)
		}
	}
	return hs
}

// linkTask sets every item's TaskLink and its reason. An item is in the
// task when the text names it (a path name, a declared name or a qualified
// name of it is a word of the text), or when it uses a declaration of the
// change set that the text names. "Uses" is Go's spelling and nothing
// looser: in the declaration's own directory the bare name, with no "."
// before it; elsewhere the name qualified by the declaring package
// (pkg.Name). A method links nothing by its name: who is called through
// ".Name" takes types to know, and a name alone links err.Error(), any
// order's Validate and a local variable to whatever declares the same
// word (three rounds of review; ruling R36 replaced the list of common
// method names by this rule). Everything else is outside.
func linkTask(items []*Item, fs []*facts, words map[string]bool) {
	links := make([]*TaskLink, len(items))
	type named struct {
		item int
		name string
	}
	var decls []named // declarations the text names, in item and key order
	for i, x := range fs {
		if w := firstWord(words, x.names...); w != "" {
			links[i] = &TaskLink{Word: w}
		}
		for _, k := range x.unit.Decls {
			// A method's key ("func (T) M") declares no bare name here:
			// declNamesOfKey gives none that an identifier can equal.
			// A name is named when the text has it, or has a qualified
			// name of the key that ends in "."+name: the set of what
			// follows each "." of the qualified names the text has, made
			// once per key (a type group of n names is not n² checks).
			after := map[string]bool{}
			for _, q := range qualifiedNames([]string{k}, x.pkgs...) {
				if !words[q] {
					continue
				}
				for i := 0; i < len(q); i++ {
					if q[i] == '.' {
						after[q[i+1:]] = true
					}
				}
			}
			for _, n := range declNamesOfKey(k) {
				if n == "" || n == "_" {
					continue
				}
				if words[n] || after[n] {
					decls = append(decls, named{i, n})
				}
			}
		}
	}
	// An item the text does not name takes the first declaration, in the
	// order of decls, that it uses and whose item the text names (Hops 0:
	// set above, never by the loop below). Indexed, so each item looks up
	// its own identifiers instead of walking every named declaration:
	// byBare by directory and name (the bare use, same directory), byQual
	// by "pkg.Name" (the qualified use, another directory) holding the
	// first declaration and the first from a directory other than its.
	type cand struct {
		idx int
		dir string
	}
	byBare := map[[2]string]int{}
	byQual := map[string][]cand{}
	for idx, d := range decls {
		if l := links[d.item]; l == nil || l.Hops != 0 {
			continue
		}
		from := fs[d.item]
		if _, ok := byBare[[2]string{from.dir, d.name}]; !ok {
			byBare[[2]string{from.dir, d.name}] = idx
		}
		for _, p := range from.pkgs {
			if p == "" {
				continue
			}
			q := p + "." + d.name
			switch c := byQual[q]; {
			case len(c) == 0:
				byQual[q] = []cand{{idx, from.dir}}
			case len(c) == 1 && c[0].dir != from.dir:
				byQual[q] = append(c, cand{idx, from.dir})
			}
		}
	}
	for i, x := range fs {
		if links[i] != nil {
			continue
		}
		best := -1
		for n := range x.bare {
			if idx, ok := byBare[[2]string{x.dir, n}]; ok && (best < 0 || idx < best) {
				best = idx
			}
		}
		for q := range x.qual {
			for _, c := range byQual[q] {
				if c.dir != x.dir {
					if best < 0 || c.idx < best {
						best = c.idx
					}
					break
				}
			}
		}
		if best >= 0 {
			d := decls[best]
			links[i] = &TaskLink{Via: d.name, From: items[d.item].Content, Hops: 1}
		}
	}
	title := map[ContentID]string{}
	for _, it := range items {
		title[it.Content] = it.Header.Title
	}
	for i, it := range items {
		x := fs[i]
		switch l := links[i]; {
		case l == nil:
			it.Task = &TaskLink{Outside: true}
			x.extra = append(x.extra, Reason{Signal: SignalOutsideTask, Lane: Decisions, Points: 40, About: AboutTask,
				Evidence: "no path or declaration of it is named in the task or summary, nor does it use a declaration that is"})
		case l.Hops == 0:
			it.Task = l
			x.extra = append(x.extra, Reason{Signal: SignalInTask, Evidence: "named: " + clip(l.Word)})
		default:
			it.Task = l
			x.extra = append(x.extra, Reason{Signal: SignalInTask,
				Evidence: fmt.Sprintf("uses %s, which the text names, declared in %s", clip(l.Via), title[l.From])})
		}
	}
}
