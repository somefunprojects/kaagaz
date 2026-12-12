package gitlist

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
)

// DefaultBlameMaxBytes is the default file size cap for git blame (2 MiB).
// Larger blobs are skipped without starting git blame.
const DefaultBlameMaxBytes int64 = 2 << 20

const blameMaxLines = 250_000

// BlameCommit holds display metadata for one commit referenced by a Blame.
type BlameCommit struct {
	Hash       string `json:"hash"`
	Author     string `json:"author"`
	AuthorTime int64  `json:"author_time"`
	Summary    string `json:"summary"`
}

// Blame is the per-line git blame of one file at Head.
type Blame struct {
	Head      string        `json:"head,omitempty"`
	BlobID    string        `json:"blob_id,omitempty"`
	Commits   []BlameCommit `json:"commits,omitempty"` // index 0 unused; 1..N are commits
	Lines     []uint32      `json:"lines,omitempty"`   // 0-based HEAD line -> index into Commits
	HeadText  []byte        `json:"head_text,omitempty"`
	NotRepo   bool          `json:"not_repo,omitempty"`
	NotInHead bool          `json:"not_in_head,omitempty"`
	TooBig    bool          `json:"too_big,omitempty"`
	Binary    bool          `json:"binary,omitempty"`
	Unchanged bool          `json:"unchanged,omitempty"`
}

// Head returns the commit object id currently named by HEAD, working on
// branches, detached HEAD, and during a rebase. An unborn repository (no
// commits yet) returns an Error with Kind Missing.
func (l *Lister) Head(ctx context.Context) (string, error) {
	ctx, cancel := l.callCtx(ctx)
	defer cancel()
	var out string
	_, err := l.r.run(ctx, call{
		name:   "git rev-parse",
		args:   []string{"rev-parse", "--verify", "--quiet", "HEAD"},
		okExit: []int{1},
	}, func(t *tokens) error {
		b, err := readAllCapped(t, 256)
		out = strings.TrimSpace(string(b))
		return err
	})
	if err != nil {
		return "", l.closedErr(err)
	}
	if !isOID(out) {
		return "", &Error{Kind: Missing, Call: "git rev-parse", Detail: "HEAD has no commits yet"}
	}
	return out, nil
}

// repoPath maps rel (slash-separated below the Lister's root) to a clean path
// below the repository's top. Returns false if rel escapes the repository or
// contains characters unsafe for cat-file specs.
func (l *Lister) repoPath(rel string) (string, bool) {
	if rel == "" || strings.ContainsAny(rel, "\r\n\x00") {
		return "", false
	}
	clean := path.Clean(strings.TrimPrefix(rel, "/"))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	if l.prefix != "" {
		clean = path.Clean(l.prefix + clean)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return "", false
		}
	}
	return clean, true
}

// Blame runs whole-file `git blame --incremental` for rel at head under R104's
// guards. If head is empty, HEAD is resolved first. If wantText is true and
// the file is text within maxBytes, HeadText carries the raw HEAD blob bytes.
// If prevHead != "" && prevHead == resolvedHead && prevBlob != "" && prevBlob == blobID,
// blame is skipped and Blame{Head, BlobID} is returned with Lines == nil (caller keeps cache).
func (l *Lister) Blame(ctx context.Context, head, rel string, maxBytes int64, wantText bool) (*Blame, error) {
	return l.BlameIfChanged(ctx, head, rel, maxBytes, wantText, "", "")
}

// BlameIfChanged is Blame, skipping `git blame` when the file's resolved
// (Head, BlobID) matches (prevHead, prevBlob) and returning unchanged=true.
func (l *Lister) BlameIfChanged(ctx context.Context, head, rel string, maxBytes int64, wantText bool, prevHead, prevBlob string) (*Blame, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultBlameMaxBytes
	}
	ctx, cancel := l.callCtx(ctx)
	defer cancel()

	if head == "" {
		var err error
		head, err = l.Head(ctx)
		if err != nil {
			if KindOf(err) == Missing {
				return &Blame{NotInHead: true}, nil
			}
			return nil, err
		}
	} else if !isOID(head) {
		return nil, &Error{Kind: BadOutput, Call: "git blame", Detail: strconv.Quote(head) + " (not a full object id)"}
	}

	rp, ok := l.repoPath(rel)
	if !ok {
		return &Blame{Head: head, NotInHead: true}, nil
	}
	if prevHead != "" && prevHead == head && prevBlob != "" {
		return &Blame{Head: head, BlobID: prevBlob, Unchanged: true}, nil
	}

	oid, size, err := l.BlobInfo(ctx, head+":"+rp)
	if err != nil {
		if KindOf(err) == Missing {
			return &Blame{Head: head, NotInHead: true}, nil
		}
		return nil, l.closedErr(err)
	}
	if size > maxBytes {
		return &Blame{Head: head, BlobID: oid, TooBig: true}, nil
	}
	if size == 0 {
		return &Blame{Head: head, BlobID: oid}, nil
	}

	var headText []byte
	if wantText {
		data, err := l.Blob(ctx, oid, maxBytes)
		if err != nil {
			return nil, l.closedErr(err)
		}
		if blameBinary(data) {
			return &Blame{Head: head, BlobID: oid, Binary: true}, nil
		}
		headText = data
	}

	commits, lines, err := l.runBlameIncremental(ctx, head, rp)
	if err != nil {
		return nil, l.closedErr(err)
	}
	return &Blame{
		Head:     head,
		BlobID:   oid,
		Commits:  commits,
		Lines:    lines,
		HeadText: headText,
	}, nil
}

// isBinary reports whether data is binary under git's rule: a NUL byte in the
// first 8000 raw bytes. Matches changeset.IsBinary.
func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
}

func blameBinary(data []byte) bool { return isBinary(data) }

func (l *Lister) runBlameIncremental(ctx context.Context, head, repoPath string) ([]BlameCommit, []uint32, error) {
	commits := []BlameCommit{{}} // index 0 = unknown/unset
	byHash := map[string]uint32{}
	var lines []uint32

	res, err := l.r.run(ctx, call{
		name: "git blame",
		args: []string{"blame", "--incremental", "--no-textconv", head, "--", repoPath},
	}, func(t *tokens) error {
		return parseBlameIncremental(t, &commits, byHash, &lines)
	})
	if err != nil {
		return nil, nil, err
	}
	if res.over {
		return nil, nil, &Error{Kind: TooBig, Call: "git blame", Detail: "blame output exceeded cap"}
	}
	return commits, lines, nil
}

// parseBlameIncremental parses `git blame --incremental` from t.br.
// Each hunk begins with "<hash> <orig-line> <final-line> <num-lines>\n",
// followed by optional metadata lines, and ends with "filename <path>\n".
func parseBlameIncremental(t *tokens, commits *[]BlameCommit, byHash map[string]uint32, lines *[]uint32) error {
	for {
		line, err := t.br.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && line == "" {
				return nil
			}
			if !errors.Is(err, io.EOF) {
				return err
			}
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 4 || !isOID(f[0]) {
			return errors.New("unexpected blame header: " + truncate(line))
		}
		hash := f[0]
		finalLine, err1 := strconv.Atoi(f[2])
		count, err2 := strconv.Atoi(f[3])
		if err1 != nil || err2 != nil || finalLine < 1 || count < 1 {
			return errors.New("invalid blame line range: " + truncate(line))
		}
		end := finalLine - 1 + count
		if end > blameMaxLines {
			return &Error{Kind: TooBig, Call: "git blame", Detail: "file exceeds line cap"}
		}

		idx, seen := byHash[hash]
		if !seen {
			idx = uint32(len(*commits))
			byHash[hash] = idx
			*commits = append(*commits, BlameCommit{Hash: hash})
		}
		c := &(*commits)[idx]

		for {
			ml, merr := t.br.ReadString('\n')
			if merr != nil && !(errors.Is(merr, io.EOF) && ml != "") {
				if errors.Is(merr, io.EOF) {
					return io.ErrUnexpectedEOF
				}
				return merr
			}
			ml = strings.TrimSuffix(ml, "\n")
			if strings.HasPrefix(ml, "filename ") {
				break
			}
			if !seen {
				switch {
				case strings.HasPrefix(ml, "author "):
					c.Author = display.SafeLine(ml[len("author "):])
				case strings.HasPrefix(ml, "author-time "):
					if sec, perr := strconv.ParseInt(strings.TrimSpace(ml[len("author-time "):]), 10, 64); perr == nil {
						c.AuthorTime = sec
					}
				case strings.HasPrefix(ml, "summary "):
					c.Summary = display.SafeLine(ml[len("summary "):])
				}
			}
			if errors.Is(merr, io.EOF) {
				return io.ErrUnexpectedEOF
			}
		}

		if end > len(*lines) {
			if cap(*lines) < end {
				grow := max(end, len(*lines)*2)
				nl := make([]uint32, end, grow)
				copy(nl, *lines)
				*lines = nl
			} else {
				*lines = (*lines)[:end]
			}
		}
		for i := finalLine - 1; i < end; i++ {
			(*lines)[i] = idx
		}
	}
}

func (l *Lister) callCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	c, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(l.closed, cancel)
	return c, func() { stop(); cancel() }
}

func (l *Lister) closedErr(err error) error {
	if err != nil && l.closed.Err() != nil {
		return &Error{Kind: Closed, Call: "git blame"}
	}
	return err
}
