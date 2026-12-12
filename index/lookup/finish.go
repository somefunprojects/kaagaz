package lookup

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/classify"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// finish is the one pass over gopls's locations (§5): guard, External,
// fence, freshness and class, coverage, cut, all against snap, the snapshot
// gopls was fed from.
func (s *service) finish(ctx context.Context, r Request, at Pos, outside bool, snap *workspace.Snapshot, ans Answer) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res := &Result{Workspace: snap.ID, Kind: r.Kind, Layer: index.LayerLanguageServer, Build: ans.Build, Checked: snap.Checked}
	res.Asked = r.Dirty[at.Path]

	fence, err := snap.Fence()
	if err != nil {
		if errors.Is(err, workspace.ErrWorkspaceChanged) {
			return changed(res, index.NoteChanged), nil
		}
		return nil, err
	}
	defer fence.Close()
	if d := fence.Moved(); d != "" {
		return changed(res, index.NoteBoundary+": "+d+" no longer holds a .git and is not a registered worktree; refresh"), nil
	}

	// The asked name: the token at Pos, or the last element of Name (§5.4a).
	asked := index.IdentAt(snap, at.Path, at.Line, at.Col)
	if outside { // no snapshot holds it: its line as read now (no one edits it)
		asked = index.IdentLine([]byte(diskLine(at.Path, at.Line)), at.Col)
	}
	env := s.env
	if ans.GoRoot != "" || ans.ModCache != "" {
		env = goEnv{goroot: ans.GoRoot, gomodcache: ans.ModCache, version: ans.GoVersion}
	}
	if r.Name != "" {
		asked = r.Name[strings.LastIndexByte(r.Name, '.')+1:]
	}

	if ans.Unfed > 0 || ans.UnfedDirs > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%s (%s)", NoteUnfed, unfedHere(ans.Unfed, ans.UnfedDirs)))
	}
	// Dirty comes from the editor's feed (lookup/serve), which gave gopls
	// that text right before asking.
	nDirty := 0
	for p, rev := range r.Dirty {
		if strings.HasSuffix(p, ".go") && rev > 0 { // -1: changed, not fed (gopls read disk)
			nDirty++
		}
	}
	if nDirty > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d unsaved Go files: gopls answered from their unsaved text; hits in them are not checked against disk", nDirty))
	}
	drops := map[string]int{}
	var hits []Hit
	// gopls reads the disk itself, which may have moved on from snap: a
	// location is trusted only in a file whose bytes are still snap's
	// (R64: by content, never by time). Else a line moved under it could
	// hold another identifier, or the same name of another thing.
	same := map[string]bool{}
	onDisk := func(rel string) bool {
		ok, seen := same[rel]
		if !seen {
			b, err := diskguard.ReadFile(filepath.Join(s.root, filepath.FromSlash(rel)))
			ok = err == nil && workspace.Blob(sha256.Sum256(b)) == snap.Files[rel]
			same[rel] = ok
		}
		return ok
	}
	others := map[string]bool{} // another editor's unsaved text, which gopls read
	for _, p := range ans.Others {
		if rel, ok := s.name(p); ok {
			others[rel] = true
		}
	}
	mixed := !outside && others[at.Path] // asked in another editor's text: the name there may be another
	stale := 0
	lines := index.NewLines(snap) // each hit file's line starts found once
	type named struct {
		rel string
		in  bool
	}
	names := map[string]named{} // s.name once per path: it walks the path on disk (13k hits, 2.7k files)
	for _, l := range ans.Locs {
		nm, seen := names[l.Path]
		if !seen {
			nm.rel, nm.in = s.name(l.Path)
			names[l.Path] = nm
		}
		rel, in := nm.rel, nm.in
		if !in {
			if abs, ok := env.external(l.Path); ok {
				hits = append(hits, externalHit(abs, l, env))
				continue
			}
			drops[droppedOutside]++
			continue
		}
		if _, ok := snap.Files[rel]; !ok {
			if abs, ok := env.external(l.Path); ok { // a GOROOT or module cache inside the root, not the worktree's files (gitignored)
				h := externalHit(abs, l, env)
				if others[rel] { // another editor's unsaved text of it (an editor may open any file of the root)
					h.Stale, h.Fed = true, FedMoved
					stale++
				}
				hits = append(hits, h)
				continue
			}
			drops[s.missingReason(snap, fence, rel)]++
			continue
		}
		if ok, d := fence.Inside(rel); !ok {
			return changed(res, index.NoteBoundary+": "+d+" now holds a .git or is a registered worktree (another worktree); refresh"), nil
		}
		if others[rel] || mixed { // counted in text no one here can check: refused as changed
			h := s.staleHit(lines, rel, l)
			h.Fed = FedMoved
			hits = append(hits, h)
			stale++
			continue
		}
		_, dirty := r.Dirty[rel]
		name := asked
		if r.Kind == KindImpl { // another name: whatever one identifier is there
			name = lines.IdentAt(rel, l.Line, l.Col)
		}
		if !dirty && !onDisk(rel) { // its line is in bytes the snapshot (and the editor's checks) never saw
			h := s.staleHit(lines, rel, l)
			h.Fed = FedMoved // the editor refuses it as changed, at the landing and at an excerpt's bind
			hits = append(hits, h)
			stale++
			continue
		}
		if !dirty && l.Unconverted && r.Kind == KindDef && rel == at.Path {
			if fresh, pkg := importSpec(snap, rel, l.Line, l.Col, name); fresh || pkg {
				h := s.staleHit(lines, rel, l) // as the walk lands it: its line, the column unchecked
				h.Stale, h.PkgName = !fresh, pkg
				hits = append(hits, h)
				if pkg {
					stale++
				}
				continue
			}
		}
		if !dirty && !l.Unconverted && wholeIdent(lines, rel, l.Line, l.Col, name) {
			if h, ok := lines.HitAt(rel, l.Line, l.Col); ok && h.Token == classify.TokenCode {
				hits = append(hits, Hit{Hit: h})
				continue
			}
		}
		hits = append(hits, s.staleHit(lines, rel, l))
		stale++
	}
	for i := range hits {
		if mixed && hits[i].External && hits[i].Fed != FedMoved { // an External place of a name read in other text
			hits[i].Stale, hits[i].Fed = true, FedMoved
			stale++
		}
	}
	if stale > 0 {
		res.Stale = true
		res.Notes = append(res.Notes, fmt.Sprintf("%d hits not proved fresh (the name at the location differs, or columns unchecked)", stale))
	}
	for _, reason := range slices.Sorted(maps.Keys(drops)) {
		res.Dropped += drops[reason]
		res.Notes = append(res.Notes, fmt.Sprintf("%d dropped: %s", drops[reason], reason))
	}
	res.Outside = drops[droppedOutside]
	if res.Dropped > 0 {
		res.Partial = true
		if r.Kind == KindDef && len(hits) == 0 {
			res.Notes = append(res.Notes, "the definition is outside this worktree's files")
		}
	}
	if r.Kind == KindRefs {
		s.coverage(snap, ans.Build, res)
	}

	sortHits(hits)
	for _, h := range hits {
		res.Counts[h.Group]++
	}
	res.Hits, res.Truncated = cut(hits, r.Limit, res.Counts, false)
	stamp(snap, res.Hits)
	for i := range res.Hits {
		if res.Hits[i].Fed == 0 {
			res.Hits[i].Fed = r.Dirty[res.Hits[i].Path]
		}
	}
	return res, nil
}

// stamp says of each hit the bytes it was checked against.
func stamp(snap *workspace.Snapshot, hits []Hit) {
	for i := range hits {
		hits[i].Disk = snap.Files[hits[i].Path]
	}
}

// NoteUnsavedDef follows the file in the fallback of a by-name lookup whose
// one definition (the index's, on disk) lies in an unsaved file: gopls is
// not asked, the index lists that definition as it is saved.
const NoteUnsavedDef = " is edited and unsaved in the editor: gopls is not asked there; its saved definition is listed by name"

const droppedOutside = "outside the worktree"

// FedMoved is the Fed of a hit counted in a file's disk bytes that moved
// on from the snapshot's during the lookup: in text no one fed or checked.
const FedMoved = -1

// unfedHere is the count NoteUnfed carries: "N here", and the folders not
// looked in, whose Go files are not counted.
func unfedHere(files, dirs int) string {
	var parts []string
	if files > 0 {
		parts = append(parts, fmt.Sprintf("%d here", files))
	}
	switch {
	case dirs == 1:
		parts = append(parts, "1 untracked folder not looked in")
	case dirs > 1:
		parts = append(parts, fmt.Sprintf("%d untracked folders not looked in", dirs))
	}
	return strings.Join(parts, "; ")
}

// NoteUnfed is R49b's narrowed promise, said once per answer when the
// worktree has such files.
const NoteUnfed = "Go files that are gitignored or over the size limit are not fed to gopls; answers may miss edits to them"

func changed(res *Result, note string) *Result {
	res.Changed = true
	res.Notes = append(res.Notes, note)
	return res
}

// wholeIdent: the identifier starting exactly at the position is name.
func wholeIdent(lines *index.Lines, rel string, line, col int, name string) bool {
	if name == "" || lines.IdentAt(rel, line, col) != name {
		return false
	}
	src, off, ok := lines.Offset(rel, line, col)
	return ok && off+len(name) <= len(src) && string(src[off:off+len(name)]) == name
}

// importSpec: an import spec in rel's snapshot bytes starts at line, col
// (gopls's UTF-16 column). fresh: it surely names name (its alias, else a
// plain last path element, no /vN), after an ASCII prefix, with no line
// directive in the file. pkg: it has no alias and is not fresh.
func importSpec(snap *workspace.Snapshot, rel string, line, col int, name string) (fresh, pkg bool) {
	src, ok := snap.Content(rel)
	if !ok {
		return false, false
	}
	directive := bytes.Contains(src, []byte("//line ")) || bytes.Contains(src, []byte("/*line ")) // positions as written only
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "", src, parser.ImportsOnly)
	for i := 0; err == nil && i < len(f.Imports); i++ {
		s := f.Imports[i]
		p, _ := strconv.Unquote(s.Path.Value)
		at, word := s.Path.Pos(), p[strings.LastIndexByte(p, '/')+1:]
		if s.Name != nil {
			at, word = s.Name.Pos(), s.Name.Name
		} else if len(word) > 1 && word[0] == 'v' && strings.Trim(word[1:], "0123456789") == "" {
			word = "" // a /vN: the name is not known
		}
		pos := fs.PositionFor(at, false)
		ls := pos.Offset - pos.Column + 1 // the line's start
		if pos.Line != line || ls < 0 || pos.Offset > len(src) || len(utf16.Encode([]rune(string(src[ls:pos.Offset]))))+1 != col {
			continue
		}
		fresh = word == name && token.IsIdentifier(name) && name != "_" && !directive &&
			!bytes.ContainsFunc(src[ls:pos.Offset], func(r rune) bool { return r >= utf8.RuneSelf }) // an ASCII prefix
		return fresh, !fresh && s.Name == nil
	}
	return false, false
}

// importOf is importSpec's fresh.
func importOf(snap *workspace.Snapshot, rel string, line, col int, name string) bool {
	fresh, _ := importSpec(snap, rel, line, col, name)
	return fresh
}

// staleHit: code, unclassified, with the snapshot's line text.
func (s *service) staleHit(lines *index.Lines, rel string, l Loc) Hit {
	h, ok := lines.HitAt(rel, l.Line, l.Col)
	if !ok { // a line past the snapshot's end: no text
		lang, _ := classify.For(rel)
		h = index.Hit{Path: rel, Lang: lang.Name, Test: lang.TestPath != nil && lang.TestPath(rel)}
	}
	h.Line, h.Col = l.Line, l.Col
	h.Token, h.Classified = classify.TokenCode, false
	h.Group = index.GroupOf(h.Test, classify.TokenCode)
	return Hit{Hit: h, Stale: true, Unconverted: l.Unconverted}
}

func (s *service) missingReason(snap *workspace.Snapshot, fence *workspace.Fence, rel string) string {
	if ok, _ := fence.Inside(rel); !ok {
		return droppedOutside
	}
	if snap.Ignored(rel) {
		return "in a gitignored file (or another worktree under one)"
	}
	if _, err := diskguard.Lstat(filepath.Join(s.root, filepath.FromSlash(rel))); err != nil {
		return "not in the worktree's files now (deleted, or new and unsaved?)"
	}
	return "in a file the index skips (another worktree, a symlink, too large or unreadable)"
}

// cut keeps at most limit hits per group (sorted hits in), counts taken
// before the cut.
func cut(hits []Hit, limit int, counts [index.NumGroups]int, already bool) ([]Hit, bool) {
	if limit <= 0 {
		limit = index.DefaultLimit
	}
	var kept []Hit
	var n [index.NumGroups]int
	for _, h := range hits {
		if n[h.Group] < limit {
			kept = append(kept, h)
		}
		n[h.Group]++
	}
	total := 0
	for _, c := range counts {
		total += c
	}
	return kept, already || total > len(kept)
}

func sortHits(h []Hit) {
	slices.SortStableFunc(h, func(a, b Hit) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group), strings.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col))
	})
}
