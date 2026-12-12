package gitlist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// diffOut is what one `git diff --raw --numstat` gave.
type diffOut struct {
	rows []Row
	over bool // the output cap stopped the reading
	// numstat: the reading had reached the line counts (so a cut there
	// left rows without counts, not rows unlisted).
	numstat bool
	// blobsMissing: the counted call died on a blob missing from a
	// partial clone and was run again without counts.
	blobsMissing bool
	notes        []string
	at           map[string]int // kept rows by path, once finished
}

// diff runs git's raw listing of the working tree against base: ids,
// modes, status and renames. It never asks for patch text. Rename
// detection is git's (-M), whole tree, so a file moved into the root from
// outside it is a rename with an old path outside (OldRel "").
//
// It is two calls, run side by side: every change but deletions, with
// line counts (--numstat --diff-filter=d), and deletions alone, without
// (--diff-filter=D). Counting a deletion reads its base blob, and a file
// deleted from the index is often still on disk (git rm --cached of a
// generated folder: 20k blobs, a second of git's time), where the count
// against nothing is not the one wanted. Deletions are counted after,
// only for files gone from disk (countDeleted).
//
// optional are filter drivers made not required (the retry after a
// required filter failed; guards sets the configuration).
func (l *Lister) diff(ctx context.Context, base string, out *diffOut, optional ...string) error {
	var a, d diffOut
	errA, errD := l.diffBoth(ctx, base, &a, &d, []string{"--numstat", "--diff-filter=d"}, []string{"--diff-filter=D"}, optional)
	// A partial clone may lack base blobs. git fetches every pair's blobs
	// before it filters, so one missing blob fails any --numstat: then the
	// rows come without counts. Rename detection needs the blobs of the
	// pairs it compares: if a call still dies, both run once more without
	// it, so the two halves agree (a rename is then a deletion and an
	// addition). Never a fetch (protocol.allow=never).
	if errA != nil && a.blobsMissing && errD == nil {
		a = diffOut{}
		errA = l.diffPart(ctx, base, &a, []string{"--diff-filter=d"}, optional)
		a.blobsMissing = true
	}
	if errA != nil && a.blobsMissing || errD != nil && d.blobsMissing {
		a, d = diffOut{}, diffOut{}
		errA, errD = l.diffBoth(ctx, base, &a, &d, []string{"--diff-filter=d", "--no-renames"}, []string{"--diff-filter=D", "--no-renames"}, optional)
		a.blobsMissing = true
		a.notes = append(a.notes, "renames were not looked for: this clone lacks base blobs they need")
	}
	for _, err := range []error{errA, errD} {
		if err != nil {
			return err
		}
	}
	*out = a
	for _, r := range d.rows {
		if _, dup := a.at[r.Path]; dup || r.Status != Deleted {
			continue // the deletions call answers deletions only
		}
		out.at[r.Path] = len(out.rows)
		out.rows = append(out.rows, r)
	}
	// A cut of the deletions call is a cut while listing rows.
	out.over = a.over || d.over
	out.numstat = a.numstat && !d.over
	for _, n := range d.notes {
		if !slices.Contains(out.notes, n) {
			out.notes = append(out.notes, n)
		}
	}
	return nil
}

// diffBoth runs the two halves side by side.
func (l *Lister) diffBoth(ctx context.Context, base string, a, d *diffOut, extraA, extraD, optional []string) (error, error) {
	errs := make([]error, 2)
	done := make(chan struct{}, 2)
	for i, part := range []struct {
		out   *diffOut
		extra []string
	}{{a, extraA}, {d, extraD}} {
		safego.Go("gitlist diff", func(_ string, r any, _ []byte) {
			errs[i] = &Error{Kind: Failed, Call: "git diff", Exit: -1, Stderr: "internal error: " + anyString(r)}
			done <- struct{}{}
		}, func() {
			errs[i] = l.diffPart(ctx, base, part.out, part.extra, optional)
			done <- struct{}{}
		})
	}
	<-done
	<-done
	return errs[0], errs[1]
}

func (l *Lister) diffPart(ctx context.Context, base string, out *diffOut, extra, optional []string) error {
	args := append([]string{"diff", "--raw", "-z", "-M", "--no-abbrev", "--no-color",
		"--no-ext-diff", "--no-textconv", "--no-relative", "--ignore-submodules=dirty"}, extra...)
	if l.opt.FindCopies {
		args = append(args, "-C")
	}
	args = append(args, base, "--")
	res, err := l.r.run(ctx, call{name: "git diff", args: args, optional: optional}, func(t *tokens) error {
		return parseDiff(t, l.inRoot, l.opt.MaxRows, out)
	})
	if err != nil {
		if KindOf(err) == Failed && missingBlob(res.stderr) {
			out.blobsMissing = true
		}
		return err
	}
	out.finish(l.opt.MaxRows)
	out.over = res.over
	for line := range strings.SplitSeq(string(res.stderr), "\n") {
		if line = strings.TrimSpace(line); line != "" && !slices.Contains(out.notes, line) && len(out.notes) < 20 {
			out.notes = append(out.notes, line)
		}
	}
	return nil
}

// missingBlob reports git's words for an object a partial clone does not
// hold (LC_ALL=C: English).
func missingBlob(stderr []byte) bool {
	s := string(stderr)
	return strings.Contains(s, "lazy fetching disabled") || strings.Contains(s, "promisor remote") ||
		strings.Contains(s, "unable to read")
}

// finish indexes the rows by path (once). Every row is kept until the
// merge: a row past MaxRows may still fold into a kept folder row or
// change what a kept row says, so the cut is made after (List).
func (d *diffOut) finish(int) {
	if d.at != nil {
		return
	}
	d.at = make(map[string]int, len(d.rows))
	for i := range d.rows {
		d.at[d.rows[i].Path] = i
	}
}

// parseDiff reads raw entries (":om nm oid nid S\0path\0[path2\0]"), then
// numstat entries ("a\td\tpath\0", or "a\td\t\0old\0new\0" for a rename),
// keeping the rows keep admits. Memory is bounded by the output cap.
func parseDiff(t *tokens, keep func(string) bool, max int, out *diffOut) error {
	for {
		tok, err := t.next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if tok == "" {
			return fmt.Errorf("empty entry")
		}
		if tok[0] == ':' {
			if out.numstat {
				return fmt.Errorf("a raw entry after the line counts")
			}
			row, err := parseRaw(tok, t)
			if err != nil {
				return err
			}
			if !keep(row.Path) && !keep(row.OldPath) {
				continue
			}
			out.rows = append(out.rows, row)
			continue
		}
		if !out.numstat {
			out.numstat = true
			out.finish(max)
		}
		a, rest, ok1 := strings.Cut(tok, "\t")
		d, p, ok2 := strings.Cut(rest, "\t")
		if !ok1 || !ok2 {
			return fmt.Errorf("entry %q is neither raw nor numstat", truncate(tok))
		}
		if p == "" { // a rename: old and new follow
			if _, err := t.mustNext("a rename's old path"); err != nil {
				return err
			}
			if p, err = t.mustNext("a rename's new path"); err != nil {
				return err
			}
		}
		i, ok := out.at[p]
		if !ok {
			continue // a row not kept
		}
		r := &out.rows[i]
		if a == "-" && d == "-" {
			r.Binary, r.Counted = true, true
			continue
		}
		na, err1 := strconv.Atoi(a)
		nd, err2 := strconv.Atoi(d)
		if err1 != nil || err2 != nil {
			return fmt.Errorf("line counts %q %q", truncate(a), truncate(d))
		}
		r.Added, r.Deleted, r.Counted = na, nd, true
	}
}

func parseRaw(tok string, t *tokens) (Row, error) {
	var r Row
	f := strings.Fields(tok[1:])
	if len(f) != 5 || f[4] == "" {
		return r, fmt.Errorf("raw entry %q", truncate(tok))
	}
	om, err1 := strconv.ParseUint(f[0], 8, 32)
	nm, err2 := strconv.ParseUint(f[1], 8, 32)
	if err1 != nil || err2 != nil || !isOID(f[2]) || !isOID(f[3]) {
		return r, fmt.Errorf("raw entry %q", truncate(tok))
	}
	r.OldMode, r.NewMode = uint32(om), uint32(nm)
	r.BaseID, r.WorkID = nonZero(f[2]), nonZero(f[3])
	switch f[4][0] {
	case 'A':
		r.Status = Added
	case 'M':
		r.Status = Modified
	case 'D':
		r.Status = Deleted
	case 'R':
		r.Status = Renamed
	case 'C':
		r.Status = Copied
	case 'T':
		r.Status = TypeChanged
	case 'U':
		r.Status = Unmerged
	case 'X':
		r.Status = Unknown
	default:
		return r, fmt.Errorf("status %q", truncate(f[4]))
	}
	if r.Status == Renamed || r.Status == Copied {
		n, err := strconv.Atoi(f[4][1:])
		if err != nil {
			return r, fmt.Errorf("score %q", truncate(f[4]))
		}
		r.Score = n
		if r.OldPath, err = t.mustNext("a rename's old path"); err != nil {
			return r, err
		}
	}
	p, err := t.mustNext("a path")
	if err != nil {
		return r, err
	}
	r.Path = p
	return r, nil
}

func nonZero(id string) string {
	if strings.Trim(id, "0") == "" {
		return ""
	}
	return id
}

func truncate(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

// lsOut is what one ls-files call gave.
type lsOut struct {
	paths    []string
	unmerged []unmergedPath
	over     bool
	// unreadable are the folders git warned it could not open, with the
	// reason ("u/locked/" -> "Permission denied"); unsure are git's
	// warnings that name no folder the disk has unreadable, as notes.
	unreadable map[string]string
	unsure     []string
}

type unmergedPath struct {
	path   string
	stages uint8
	mode   uint32 // ours (stage 2), else theirs (3), else base (1)
}

// lsFiles lists untracked files not ignored, below the root (git walks;
// this package reads no folder). extra adds --directory and the like.
func (l *Lister) lsFiles(ctx context.Context, out *lsOut, extra ...string) error {
	return l.lsFilesWith(ctx, out, nil, extra...)
}

// lsFilesWith is lsFiles with settings for this call alone.
func (l *Lister) lsFilesWith(ctx context.Context, out *lsOut, config [][2]string, extra ...string) error {
	args := append([]string{"ls-files", "-z", "--others", "--exclude-standard"}, extra...)
	args = append(args, "--")
	if l.prefix != "" {
		args = append(args, l.prefix)
	}
	return l.lsRun(ctx, out, args, config)
}

// lsRun runs git ls-files with args (pathspecs and all) into out.
func (l *Lister) lsRun(ctx context.Context, out *lsOut, args []string, config [][2]string) error {
	res, err := l.r.run(ctx, call{name: "git ls-files", args: args, config: config}, func(t *tokens) error {
		for {
			p, err := t.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			if p != "" {
				out.paths = append(out.paths, p)
			}
		}
	})
	out.over = res.over
	out.unreadable, out.unsure = unreadableDirsOn(res.stderr, func(d string) bool { return lockedDir(l.top + "/" + strings.TrimSuffix(d, "/")) })
	return err
}

// lockedDir: a folder is at the absolute path p, reached through folders
// alone (no component a symlink: a linked parent would take the check out
// of the top), and it cannot be read. One lstat per component.
func lockedDir(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	cur := ""
	for _, c := range strings.Split(strings.Trim(p, "/"), "/") {
		cur += "/" + c
		if fi, err := diskguard.Lstat(cur); err != nil || !fi.IsDir() {
			return false // gone, a file, or a symlink
		}
	}
	f, err := diskguard.Open(p)
	if err != nil {
		return true
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return err != nil && !errors.Is(err, io.EOF)
}

// unreadableDirs reads git's "warning: could not open directory
// 'u/locked/': Permission denied" lines by their text alone. The name is
// raw, so it may hold "': ", "/': ", a newline, even git's warning head:
// each warning is read from its end, the OS's reason (LC_ALL=C: one of
// osReasons) after the folder's "/': "; a reason not known is the rest of
// the line after the line's last "/': ".
func unreadableDirs(stderr []byte) map[string]string {
	out, _ := unreadableDirsOn(stderr, nil)
	return out
}

// maxChecks bounds the disk checks of one list's warnings; past it a
// warning is unconfirmed.
const maxChecks = 256

// unreadableDirsOn is unreadableDirs with the disk to ask. A warning
// starts at a warning head at a line's start and ends before a reason at
// any later point of stderr (a name may hold the head and the reason);
// of those readings, the first whose folder locked says is there and
// cannot be read is the folder, at one disk check each (maxChecks in
// all). A reading outside the top (absolute, or with a ".." component)
// is never checked and never a folder. A warning no reading of which is
// such a folder is unconfirmed: a short label in unsure (the caller
// fails closed on it). With no locked, the first reading inside the top
// is the folder.
func unreadableDirsOn(stderr []byte, locked func(dir string) bool) (map[string]string, []string) {
	const head = "warning: could not open directory '"
	text := string(stderr)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	type end struct {
		at  int // the index of the folder's "/': "
		why string
	}
	var ends []end
	for _, r := range osReasons {
		for from := 0; ; {
			i := strings.Index(text[from:], "/': "+r+"\n")
			if i < 0 {
				break
			}
			ends = append(ends, end{from + i, r})
			from += i + 1
		}
	}
	slices.SortStableFunc(ends, func(a, b end) int { return a.at - b.at })
	var out map[string]string
	var unsure []string
	checks := 0
	for pos := 0; pos < len(text); {
		k := strings.Index(text[pos:], head)
		if k < 0 {
			break
		}
		k += pos
		if k > 0 && text[k-1] != '\n' {
			pos = k + 1
			continue
		}
		start := k + len(head)
		line, _, _ := strings.Cut(text[start:], "\n")
		var cands []end
		if i := strings.LastIndex(line, "/': "); i >= 0 { // the warning on one line, any reason
			cands = append(cands, end{start + i, line[i+len("/': "):]})
		}
		for _, e := range ends[sort.Search(len(ends), func(i int) bool { return ends[i].at >= start }):] {
			if len(cands) == 0 || e.at != cands[0].at {
				cands = append(cands, e)
			}
		}
		slices.SortStableFunc(cands, func(a, b end) int { return a.at - b.at })
		pick := -1
		for i, c := range cands {
			d := text[start : c.at+1]
			if outsideTop(d) {
				continue // never asked of the disk, never a row
			}
			if locked == nil {
				pick = i
				break
			}
			// one lstat per component of the reading below the top (lockedDir)
			cost := strings.Count(strings.TrimSuffix(d, "/"), "/") + 1
			if checks+cost > maxChecks {
				break
			}
			checks += cost
			if locked(d) {
				pick = i
				break
			}
		}
		if pick < 0 { // unconfirmed: a label, with git's path when it is short
			label := "unreadable folder (unconfirmed)"
			if i := strings.LastIndex(line, "/': "); i >= 0 {
				if d := line[:i+1]; !outsideTop(d) && len(strings.Fields(d)) <= 3 && !strings.ContainsFunc(d, func(r rune) bool { return !unicode.IsPrint(r) }) {
					label = d + ": " + label
				}
			}
			unsure = append(unsure, label)
			pos = start + len(line)
			continue
		}
		c := cands[pick]
		if out == nil {
			out = map[string]string{}
		}
		out[text[start:c.at+1]] = c.why
		pos = c.at + len("/': ") + len(c.why)
	}
	return out, unsure
}

// outsideTop: a reading of a warning that is absolute or has a ".."
// component names no folder below the top.
func outsideTop(d string) bool {
	return strings.HasPrefix(d, "/") || slices.Contains(strings.Split(strings.TrimSuffix(d, "/"), "/"), "..")
}

// osReasons are the C library's words for why a folder did not open, as
// git prints them under LC_ALL=C (macOS and glibc).
var osReasons = []string{
	"Permission denied", "Operation not permitted", "No such file or directory", "Not a directory",
	"Too many open files", "Too many open files in system", "Input/output error",
	"Too many levels of symbolic links", "File name too long", "Cannot allocate memory",
	"Stale NFS file handle", "Stale file handle", "Resource temporarily unavailable",
	"Operation timed out", "Connection timed out", "Bad file descriptor", "Device not configured",
	"No such device", "Interrupted system call",
}

// unmerged lists the index's unmerged entries ("mode oid stage\tpath").
// --sparse: a sparse index is read as it is (expanding it would write
// tree objects); an unmerged entry is never inside a sparse folder.
func (l *Lister) unmerged(ctx context.Context, out *lsOut) error {
	at := map[string]int{}
	res, err := l.r.run(ctx, call{name: "git ls-files", args: []string{"ls-files", "-z", "--unmerged", "--sparse"}}, func(t *tokens) error {
		for {
			tok, err := t.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			head, p, ok := strings.Cut(tok, "\t")
			f := strings.Fields(head)
			if !ok || len(f) != 3 || len(f[2]) != 1 || f[2][0] < '1' || f[2][0] > '3' {
				return fmt.Errorf("unmerged entry %q", truncate(tok))
			}
			mode, err := strconv.ParseUint(f[0], 8, 32)
			if err != nil {
				return fmt.Errorf("unmerged entry %q", truncate(tok))
			}
			stage := f[2][0] - '0'
			if !l.inRoot(p) {
				continue
			}
			i, seen := at[p]
			if !seen {
				i = len(out.unmerged)
				at[p] = i
				out.unmerged = append(out.unmerged, unmergedPath{path: p})
			}
			u := &out.unmerged[i]
			u.stages |= 1 << stage
			if stage == 2 || u.mode == 0 || stage == 3 && u.stages&(1<<2) == 0 {
				u.mode = uint32(mode)
			}
		}
	})
	out.over = res.over
	return err
}
