// Package changesettest generates git repositories with random histories
// for tests of change sets, ledgers and views. Every edit is made both on
// disk and in an exact in-memory model of the working tree, and records the
// file status a correct loader must report, so tests have an oracle that does
// not depend on git or on the code under test.
//
// The edits cover every edge case a change set must represent: text edits
// with any line terminators, byte order marks, invalid UTF-8 and missing final
// newlines; additions, deletions, exact and edited renames, copies; mode
// changes; symlinks; type changes; binary and huge files; submodule pointers
// and nested repositories; files replaced by directories and directories by
// symlinks; awkward file names; untracked, ignored, tracked-but-ignored and
// unreadable files. Repo.Counts records how often each was exercised.
package changesettest

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

// HugeBytes is the changeset.Options.HugeBytes that generated repositories
// are built for: the generator's huge files are larger, all others smaller.
const HugeBytes = 48 << 10

// Tree is a model of a tree: path to entry.
type Tree map[string]changeset.Entry

// Clone returns a copy of t (the entries' bytes are shared; they are never
// modified in place).
func (t Tree) Clone() Tree { return maps.Clone(t) }

// Expect is the status a loader must report for one path after a Round.
type Expect struct {
	// Also, if non-zero, is a second change kind the file change must
	// contain.
	Also   changeset.Kind
	Status changeset.Status
	// Path is the path the file change is listed under (FileChange.Path).
	Path string
	// From is the base path of a rename or copy.
	From string
	// Kind, if non-zero, is a change kind the file change must contain.
	Kind changeset.Kind
	// Content, if non-zero, is the FileChange's Content.
	Content changeset.Content
	// DiskOnly marks a change of the directory that no commit records.
	DiskOnly bool
}

// Repo is a generated repository, or a linked worktree of one.
type Repo struct {
	T   testing.TB
	Dir string
	R   *rand.Rand
	// Work is the model of the working tree as a loader must see it:
	// ignored files are left out; unreadable files are in it with their
	// true content.
	Work Tree
	// Unreadable holds paths that cannot be read: files, or directories
	// (with a trailing "/") whose whole content is unreadable.
	Unreadable map[string]bool
	// Commits maps each commit made by Commit to the model of its tree.
	Commits map[string]Tree
	// Counts counts the edge cases exercised, by name.
	Counts map[string]int
	// Expect lists, since the last Round began, the file statuses the
	// round's edits must produce.
	Expect []Expect

	// AllowUnreadable enables edits that make files unreadable. Such files
	// make `git add` fail, so commit and snapshot before enabling it.
	AllowUnreadable bool

	// Ignored holds every ignored entry made, as git lists it (a directory
	// ends in "/"). A loader must show each one present or list it as
	// excluded, never drop it.
	Ignored map[string]bool
	// MustShow holds the ignored entries a loader must show as changes:
	// those written in this round (new since the base) and those hidden by
	// a rule outside the tree or a rule that is itself ignored.
	MustShow map[string]bool

	// CaseInsensitive and NormInsensitive describe the file system: whether
	// "A" finds "a", and whether a name in NFC finds the same name in NFD.
	CaseInsensitive, NormInsensitive bool

	touched       map[string]bool
	alwaysShown   map[string]bool
	flagged       map[string]string // paths with an index flag ("skip", "assume", "skip-absent")
	renamedOnDisk map[string]string // on-disk name to recorded name, for renames git does not see
	rawOdd        map[string][]byte // paths whose bytes on disk are not git's checkout, with that checkout
	subDirty      bool
	subA          string // the nested repository "sub" has commits subA and subB
	subB          string
	serial        int
	linked        bool // a linked worktree: "sub" is not checked out
}

// New creates a repository with an initial commit holding files of every
// kind, and returns it. The commit is in r.Commits under r.Head().
func New(t testing.TB, seed uint64) *Repo {
	t.Helper()
	// Keep the user's git configuration (autocrlf, hooks, signing) out.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	r := &Repo{
		T: t, Dir: t.TempDir(), R: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		Work: Tree{}, Unreadable: map[string]bool{}, Commits: map[string]Tree{},
		Counts: map[string]int{}, touched: map[string]bool{},
		Ignored: map[string]bool{}, MustShow: map[string]bool{}, alwaysShown: map[string]bool{}, flagged: map[string]string{}, renamedOnDisk: map[string]string{}, rawOdd: map[string][]byte{},
	}
	t.Cleanup(r.restorePermissions)
	initRepo(t, r.Dir)
	r.probeFS()
	r.write(".gitignore", []byte("*.log\nbuild/\n"), changeset.ModeFile)
	// No conversion: since ruling R9 the ledger compares the bytes on disk
	// with the bytes git stores, so the generator keeps the two equal.
	r.write(".gitattributes", []byte("*.crlf -text\n*.lf -text\n"), changeset.ModeFile)
	for range 6 {
		p := r.newPath("eol", ".crlf")
		stored := r.textStyle(4, 12, "lf")
		r.writeRaw(p, crlf(stored), stored, changeset.ModeFile)
	}
	for i := range 4 {
		r.write(fmt.Sprintf("nfc/caf\u00e9%d.txt", i), r.text(3, 8), changeset.ModeFile)
	}
	for range 20 {
		r.write(r.newPath("src", ".go"), r.text(8, 40), changeset.ModeFile)
	}
	for range 4 {
		r.write(r.newPath("docs", ".txt"), r.textStyle(12, 30, "crlf"), changeset.ModeFile)
		r.write(r.newPath("docs", ".txt"), r.textStyle(12, 30, "mixed"), changeset.ModeFile)
		r.write(r.newPath("docs", ".txt"), r.textStyle(4, 30, "bom"), changeset.ModeFile)
		r.write(r.newPath("data", ".bin"), r.binary(), changeset.ModeFile)
		r.write(r.newPath("data", ".txt"), r.huge(), changeset.ModeFile)
		r.symlink(r.newPath("links", ""), "../src")
	}
	for i := range 6 {
		for _, f := range []string{"a.txt", "b.txt"} {
			r.write(fmt.Sprintf("tree%d/%s", i, f), r.text(3, 8), changeset.ModeFile)
		}
	}
	r.write("run.sh", []byte("#!/bin/sh\necho run\n"), changeset.ModeExec)
	r.write("empty.txt", nil, changeset.ModeFile)
	r.write("keep.log", []byte("tracked although ignored\n"), changeset.ModeFile)

	// A nested repository with two commits, recorded as a gitlink.
	sub := filepath.Join(r.Dir, "sub")
	initRepo(t, sub)
	os.WriteFile(filepath.Join(sub, "s.txt"), []byte("one\n"), 0o644)
	r.subA = commitAll(t, sub)
	os.WriteFile(filepath.Join(sub, "s.txt"), []byte("two\n"), 0o644)
	r.subB = commitAll(t, sub)
	gitCmd(t, sub, "checkout", "-q", r.subA)
	r.Work["sub"] = changeset.Entry{Mode: changeset.ModeGitlink, Data: []byte(r.subA)}
	// A second one, whose working tree edits make dirty.
	sub2 := filepath.Join(r.Dir, "sub2")
	initRepo(t, sub2)
	os.WriteFile(filepath.Join(sub2, "t.txt"), []byte("clean\n"), 0o644)
	r.Work["sub2"] = changeset.Entry{Mode: changeset.ModeGitlink, Data: []byte(commitAll(t, sub2))}

	gitCmd(t, r.Dir, "add", "-f", "keep.log")
	r.Commit("initial")
	return r
}

func initRepo(t testing.TB, dir string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, dir, "init", "-q", "-b", "main", ".")
	for _, kv := range [][2]string{{"user.name", "gen"}, {"user.email", "gen@example.com"},
		{"commit.gpgsign", "false"}, {"core.autocrlf", "false"}, {"core.fileMode", "true"}} {
		gitCmd(t, dir, "config", kv[0], kv[1])
	}
}

func commitAll(t testing.TB, dir string) string {
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-q", "--allow-empty", "-m", "c")
	return strings.TrimSpace(gitCmd(t, dir, "rev-parse", "HEAD"))
}

// gitCmd runs git in dir and returns its standard output; it fails the test
// on error.
func gitCmd(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, errb.String())
	}
	return out.String()
}

// Git runs git in the repository and returns its standard output.
func (r *Repo) Git(args ...string) string { r.T.Helper(); return gitCmd(r.T, r.Dir, args...) }

// Head returns the id of HEAD.
func (r *Repo) Head() string { return strings.TrimSpace(r.Git("rev-parse", "HEAD")) }

// Commit commits the whole working tree and records its model.
func (r *Repo) Commit(msg string) string {
	r.T.Helper()
	r.clearFlags()
	r.Git("add", "-A")
	r.Git("commit", "-q", "--allow-empty", "-m", msg)
	id := r.Head()
	r.Commits[id] = r.Work.Clone()
	return id
}

// AddWorktree creates a linked worktree (git worktree add) checked out at
// commit, which must be one made by Commit, and returns it as a Repo
// sharing r's random source and counts. Its "sub" directory is not checked
// out, as git leaves submodules in new worktrees.
func (r *Repo) AddWorktree(commit string) *Repo {
	r.T.Helper()
	dir := filepath.Join(r.T.TempDir(), "wt")
	r.Git("worktree", "add", "-q", "--detach", dir, commit)
	w := &Repo{T: r.T, Dir: dir, R: r.R, Work: r.Commits[commit].Clone(), Unreadable: map[string]bool{},
		Commits: r.Commits, Counts: r.Counts, touched: map[string]bool{}, subA: r.subA, subB: r.subB,
		serial: r.serial + 1000, linked: true, Ignored: map[string]bool{}, MustShow: map[string]bool{},
		alwaysShown: map[string]bool{}, flagged: map[string]string{}, renamedOnDisk: map[string]string{}, rawOdd: map[string][]byte{},
		CaseInsensitive: r.CaseInsensitive, NormInsensitive: r.NormInsensitive}
	r.T.Cleanup(w.restorePermissions)
	r.Counts["linked-worktree"]++
	return w
}

// Round starts a new round of edits: it clears Expect and lets every path
// be edited once more. Expectations hold relative to the tree at the start
// of the round.
//
// Conditions that live outside the tree (index flags, a dirty submodule)
// are undone at the start of a round, so that each round's expectations
// stand alone; ignored files stay, and only those written in the round, or
// hidden by rules that must always be shown, must be shown.
func (r *Repo) Round() {
	r.Expect = nil
	clear(r.touched)
	r.clearFlags()
	if r.subDirty {
		os.Remove(filepath.Join(r.abs("sub2"), "dirty.txt"))
		r.subDirty = false
	}
	for p, b := range r.rawOdd {
		os.WriteFile(r.abs(p), b, 0o644)
	}
	clear(r.rawOdd)
	for q, p := range r.renamedOnDisk {
		os.Rename(r.abs(q), r.abs(p))
	}
	clear(r.renamedOnDisk)
	// Ignored files are compared by content like any other: those made
	// in this round must be shown; older ones are shown if the base lacks
	// them (a commit) and listed as excluded if it has them unchanged (a
	// snapshot).
	clear(r.MustShow)
}

// clearFlags clears the index flags set by edits, putting back on disk the
// files that a sparse checkout had left out (with the content git records).
func (r *Repo) clearFlags() {
	for p, how := range r.flagged {
		r.Git("update-index", "--no-skip-worktree", "--no-assume-unchanged", "--", p)
		if how == "skip-absent" {
			e := r.Work[p]
			perm := os.FileMode(0o644)
			if e.Mode == changeset.ModeExec {
				perm = 0o755
			}
			os.MkdirAll(filepath.Dir(r.abs(p)), 0o755)
			os.WriteFile(r.abs(p), e.Data, perm)
			os.Chmod(r.abs(p), perm)
		}
		// Stage the content explicitly: the index's stat data predates the
		// edit made under the flag, and git may trust it.
		if e, ok := r.Work[p]; ok && e.Mode.IsRegular() {
			id := strings.TrimSpace(gitIn(r.T, r.Dir, e.Data, "hash-object", "-w", "--no-filters", "--stdin"))
			r.Git("update-index", "--cacheinfo", fmt.Sprintf("%o,%s,%s", uint32(e.Mode), id, p))
		}
	}
	clear(r.flagged)
}

// probeFS finds out whether the file system folds case or Unicode
// normalization in names.
func (r *Repo) probeFS() {
	dir := r.T.TempDir()
	os.WriteFile(filepath.Join(dir, "Probe\u00e9"), nil, 0o644)
	_, err := os.Lstat(filepath.Join(dir, "probe\u00e9"))
	r.CaseInsensitive = err == nil
	_, err = os.Lstat(filepath.Join(dir, "Probee\u0301"))
	r.NormInsensitive = err == nil
}

// Op is one kind of edit. Apply returns false, changing nothing, when the
// repository has nothing it applies to.
type Op struct {
	Name  string
	Apply func(r *Repo) bool
}

// Ops returns every kind of edit.
func Ops() []Op { return slices.Clone(ops) }

// EditAll applies each kind of edit once, in random order, and fails the
// test if one cannot be applied. Unreadable edits are skipped unless
// AllowUnreadable is set. Edits that need a particular kind of file run
// before the edits that take any file, so that those cannot use them up.
func (r *Repo) EditAll() {
	r.T.Helper()
	var order []Op
	for _, generic := range []bool{false, true} {
		for _, i := range r.R.Perm(len(ops)) {
			if genericOps[ops[i].Name] == generic {
				order = append(order, ops[i])
			}
		}
	}
	for _, op := range order {
		if op.unreadable() && !r.AllowUnreadable || r.linked && (op.Name == "submodule-bump" || op.Name == "dirty-submodule") {
			continue
		}
		if !op.Apply(r) {
			r.T.Fatalf("edit %s does not apply", op.Name)
		}
		r.Counts[op.Name]++
	}
}

// EditRandom applies n random edits; those that do not apply are skipped.
func (r *Repo) EditRandom(n int) {
	for range n {
		op := ops[r.R.IntN(len(ops))]
		if op.unreadable() && !r.AllowUnreadable {
			continue
		}
		if op.Apply(r) {
			r.Counts[op.Name]++
		}
	}
}

// genericOps are the edits that take files of many kinds.
var genericOps = map[string]bool{"modify-text": true, "invalid-utf8": true, "final-newline": true,
	"bom-flip": true, "truncate": true, "delete": true, "rename-exact": true, "rename-edit": true,
	"copy-edit": true, "chmod": true, "modify-and-chmod": true, "file-to-symlink": true,
	"file-to-dir": true, "unreadable-file": true}

func (op Op) unreadable() bool { return strings.HasPrefix(op.Name, "unreadable") }

// ---- low-level edits, on disk and in the model

func (r *Repo) abs(p string) string { return filepath.Join(r.Dir, filepath.FromSlash(p)) }

// Write writes a regular file, on disk and in the model, and marks it
// edited in this round. It records no expectation.
func (r *Repo) Write(p string, data []byte, mode changeset.Mode) {
	r.T.Helper()
	r.write(p, data, mode)
}

// writeRaw writes raw bytes to disk, and records stored as what git
// stores (they differ under line-ending attributes).
func (r *Repo) writeRaw(p string, raw, stored []byte, mode changeset.Mode) {
	r.T.Helper()
	r.write(p, raw, mode)
	_ = stored
}

// DiskTree returns the model of the directory as it is on disk: Work, with
// the renames made on disk only and without the files a sparse checkout
// left out. (Work is what git would commit.)
func (r *Repo) DiskTree() Tree {
	t := r.Work.Clone()
	for q, p := range r.renamedOnDisk {
		if e, ok := t[p]; ok {
			delete(t, p)
			t[q] = e
		}
	}
	for p, how := range r.flagged {
		if how == "skip-absent" {
			delete(t, p)
		}
	}
	return t
}

// crlf returns b with every LF line ending turned into CRLF.
func crlf(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n")) }

func (r *Repo) write(p string, data []byte, mode changeset.Mode) {
	r.T.Helper()
	full := r.abs(p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.T.Fatal(err)
	}
	os.Remove(full)
	perm := os.FileMode(0o644)
	if mode == changeset.ModeExec {
		perm = 0o755
	}
	if err := os.WriteFile(full, data, perm); err != nil {
		r.T.Fatal(err)
	}
	if err := os.Chmod(full, perm); err != nil { // umask
		r.T.Fatal(err)
	}
	r.Work[p] = changeset.Entry{Mode: mode, Data: data}
	r.touched[p] = true
}

func (r *Repo) symlink(p, target string) {
	r.T.Helper()
	full := r.abs(p)
	os.MkdirAll(filepath.Dir(full), 0o755)
	os.Remove(full)
	if err := os.Symlink(target, full); err != nil {
		r.T.Fatal(err)
	}
	r.Work[p] = changeset.Entry{Mode: changeset.ModeSymlink, Data: []byte(target)}
	r.touched[p] = true
}

func (r *Repo) remove(p string) {
	r.T.Helper()
	if err := os.Remove(r.abs(p)); err != nil {
		r.T.Fatal(err)
	}
	r.pruneEmpty(p)
	delete(r.Work, p)
	r.touched[p] = true
}

// pruneEmpty removes the directories that removing p left empty, as git
// does: an empty directory is an object of its own, which the model does
// not hold.
func (r *Repo) pruneEmpty(p string) {
	for d := filepath.Dir(r.abs(p)); d != r.Dir; d = filepath.Dir(d) {
		if os.Remove(d) != nil {
			break
		}
	}
}

func (r *Repo) restorePermissions() {
	for p := range r.Unreadable {
		os.Chmod(r.abs(strings.TrimSuffix(p, "/")), 0o755)
	}
}

// pick returns a random untouched path of the model that satisfies ok, or
// "" if there is none. "sub", ".gitignore" and keep.log are never picked:
// edits that need them name them.
func (r *Repo) pick(ok func(p string, e changeset.Entry) bool) string {
	return r.pickFrom(func(p string, e changeset.Entry) bool {
		return !strings.HasPrefix(p, "eol/") && !strings.HasPrefix(p, "nfc/") && ok(p, e)
	})
}

// pickFrom is pick without reserving the files of the line-ending and
// normalization edits.
func (r *Repo) pickFrom(ok func(p string, e changeset.Entry) bool) string {
	var cands []string
	for p, e := range r.Work {
		if r.touched[p] || p == "sub" || p == "sub2" || p == ".gitignore" || p == ".gitattributes" || p == "keep.log" || r.Unreadable[p] || !ok(p, e) {
			continue
		}
		cands = append(cands, p)
	}
	if len(cands) == 0 {
		return ""
	}
	slices.Sort(cands)
	return cands[r.R.IntN(len(cands))]
}

// newPath returns a fresh path in dir with the given extension.
func (r *Repo) newPath(dir, ext string) string {
	r.serial++
	return fmt.Sprintf("%s/f%03d-%s%s", dir, r.serial, words[r.R.IntN(24)], ext) // a Greek letter
}

func isText(e changeset.Entry) bool {
	return e.Mode.IsRegular() && len(e.Data) < HugeBytes && !changeset.IsBinary(e.Data)
}

func (r *Repo) expect(s changeset.Status, p, from string, k changeset.Kind, c changeset.Content) {
	r.Expect = append(r.Expect, Expect{Status: s, Path: p, From: from, Kind: k, Content: c})
}

// ignore records an ignored entry made in this round.
func (r *Repo) ignore(p string, always bool) {
	r.Ignored[p] = true
	r.MustShow[p] = true
	if always {
		r.alwaysShown[p] = true
	}
}

// inIndex reports whether p is in the index with the content the model
// has for it: a file committed or snapshotted and not edited since.
func (r *Repo) inIndex(p string) bool {
	out := strings.Fields(r.Git("ls-files", "-s", "--", p))
	return len(out) >= 2 && out[1] == blobID(r.Work[p].Data) && r.Work[p].Mode.IsRegular()
}

func blobID(b []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// ---- content

var words = strings.Fields(`alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu nu xi
omicron pi rho sigma tau upsilon phi chi psi omega func return if else for range nil err ctx
{ } ( ) := = , ; // map slice chan go defer select case switch type struct`)

// line returns a random line without terminator.
func (r *Repo) line() []byte {
	var b []byte
	for i := range 2 + r.R.IntN(7) {
		if i > 0 {
			b = append(b, ' ')
		}
		b = append(b, words[r.R.IntN(len(words))]...)
	}
	switch r.R.IntN(30) {
	case 0:
		b = append([]byte("\t\t"), b...)
	case 1:
		b = append(b, 0xff, 0xfe, 'x') // invalid UTF-8
	case 2:
		b = append(b, "  "...)
	}
	return b
}

// text returns random text in a random style.
func (r *Repo) text(minLines, maxLines int) []byte {
	styles := []string{"lf", "lf", "lf", "lf", "crlf", "mixed", "bom", "nofinal"}
	return r.textStyle(minLines, maxLines, styles[r.R.IntN(len(styles))])
}

// textStyle returns random text: "lf", "crlf", "mixed" (LF, CRLF and lone CR),
// "bom" (LF with a byte order mark) or "nofinal" (LF, no final newline). The
// first line is unique, so no two generated files are similar.
func (r *Repo) textStyle(minLines, maxLines int, style string) []byte {
	r.serial++
	n := minLines + r.R.IntN(maxLines-minLines+1)
	var b []byte
	if style == "bom" {
		b = append(b, bytetext.UTF8BOM...)
	}
	for i := range n {
		var l []byte
		switch {
		case i == 0:
			l = fmt.Appendf(nil, "// unique %d %d", r.serial, r.R.Uint64())
		case r.R.IntN(8) == 0:
			l = nil // blank
		default:
			l = r.line()
		}
		b = append(b, l...)
		if i == n-1 && style == "nofinal" {
			break
		}
		switch style {
		case "crlf":
			b = append(b, '\r', '\n')
		case "mixed":
			b = append(b, [][]byte{{'\n'}, {'\r', '\n'}, {'\r'}}[r.R.IntN(3)]...)
		default:
			b = append(b, '\n')
		}
	}
	return b
}

func (r *Repo) binary() []byte {
	b := make([]byte, 64+r.R.IntN(2000))
	for i := range b {
		b[i] = byte(r.R.Uint32())
	}
	b[0] = 0
	return b
}

func (r *Repo) huge() []byte {
	var b []byte
	for len(b) <= HugeBytes {
		b = append(append(b, r.line()...), '\n')
	}
	return b
}

// lines splits text into lines with their terminators.
func lines(data []byte) [][]byte {
	t := bytetext.New(data)
	out := make([][]byte, t.Lines())
	for i := range out {
		out[i] = t.Line(i)
	}
	return out
}

// eolOf returns the terminator used by data's first terminated line.
func eolOf(data []byte) []byte {
	for _, l := range lines(data) {
		if e := bytetext.LineEOL(l); e != bytetext.NoEOL {
			return l[len(l)-e.Len():]
		}
	}
	return []byte("\n")
}

// editText changes, inserts or deletes a few lines of data, keeping its
// terminator style. The result always differs from data.
func (r *Repo) editText(data []byte, edits int) []byte {
	eol := eolOf(data)
	for {
		ls := lines(data)
		for range edits {
			i := r.R.IntN(len(ls) + 1)
			nl := append(r.line(), eol...)
			switch {
			case i == len(ls) || r.R.IntN(3) == 0:
				ls = slices.Insert(ls, min(i, len(ls)), nl)
			case r.R.IntN(2) == 0 && len(ls) > 1 && i > 0:
				ls = slices.Delete(ls, i, i+1)
			default:
				t := bytetext.LineEOL(ls[i])
				ls[i] = append(r.line(), ls[i][len(ls[i])-t.Len():]...)
			}
		}
		// A last line without terminator followed by an inserted line
		// would merge with it: give it one.
		for i := 0; i+1 < len(ls); i++ {
			if bytetext.LineEOL(ls[i]) == bytetext.NoEOL {
				ls[i] = append(slices.Clip(ls[i]), eol...)
			}
		}
		out := bytes.Join(ls, nil)
		if !bytes.Equal(out, data) && bytes.IndexByte(out, 0) < 0 {
			return out
		}
	}
}
