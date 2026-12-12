package gitguard

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// ErrNotRead is the answer for a blob git did not get to: it could not
// run, failed, or was stopped before answering it. The caller may read
// it another way.
var ErrNotRead = errors.New("git cat-file did not answer")

// BlobsTimeout bounds one Blobs call (and ctx's).
const BlobsTimeout = 60 * time.Second

// Stall is how long git may go without answering anything (its first
// answer, or more of its output) before it is taken as not answering:
// a repository can hold it on an open (a FIFO where git opens a file of
// the object store) for as long as it likes. What it did not answer is
// then read another way.
const Stall = 3 * time.Second

// Blobs reads the blobs ids (full hexadecimal ids) from the repository
// whose git directory is gitDir, in one `git cat-file --batch`, under the
// guards. sizes[i] is the size ids[i] must have: the caller knows it, so
// git's output is never more than their sum. Each answer is the blob's
// bytes as the object store holds them (no filter), or its error: git
// has no such object, it is not a blob, or not of that size (git stops
// there: the rest are ErrNotRead). err is set when git did not answer
// every id; those not answered are ErrNotRead.
func Blobs(ctx context.Context, gitDir string, ids []string, sizes []int64) (data [][]byte, errs []error, err error) {
	data, errs = make([][]byte, len(ids)), make([]error, len(ids))
	for i := range errs {
		errs[i] = ErrNotRead
	}
	if len(ids) == 0 {
		return data, errs, nil
	}
	var in bytes.Buffer
	for _, id := range ids {
		if !isOID(id) {
			return data, errs, fmt.Errorf("git cat-file: %q is not a full object id", id)
		}
		in.WriteString(id + "\n")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		return data, errs, err
	}
	ctx, cancel := context.WithTimeout(ctx, BlobsTimeout)
	defer cancel()
	cmd := Command(ctx, git, "--git-dir="+gitDir, "cat-file", "--batch")
	cmd.Stdin = &in
	var stderr bytes.Buffer
	cmd.Stderr = &capWriter{w: &stderr, left: 4 << 10}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return data, errs, err
	}
	if err := cmd.Start(); err != nil {
		return data, errs, err
	}
	safego.Go("gitguard cat-file stop", safego.Unowned, func() {
		<-ctx.Done()
		out.Close() // a read held by a child of git that keeps the pipe open returns
	})
	stall := time.AfterFunc(Stall, cancel)
	defer stall.Stop()
	rerr := readBatch(bufio.NewReaderSize(&progress{r: out, t: stall}, 256<<10), ids, sizes, data, errs)
	if rerr != nil {
		cancel()
	}
	werr := cmd.Wait()
	switch {
	case rerr != nil:
		return data, errs, fmt.Errorf("git cat-file: %w", rerr)
	case ctx.Err() != nil:
		return data, errs, fmt.Errorf("git cat-file: %w", ctx.Err())
	case werr != nil:
		return data, errs, fmt.Errorf("git cat-file: %w (%s)", werr, strings.TrimSpace(stderr.String()))
	}
	return data, errs, nil
}

// readBatch reads cat-file --batch's answers for ids in order into data
// and errs. An error is returned where the output cannot be followed.
func readBatch(r *bufio.Reader, ids []string, sizes []int64, data [][]byte, errs []error) error {
	for i, id := range ids {
		head, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		f := strings.Fields(head)
		switch {
		case len(f) == 2 && f[0] == id && (f[1] == "missing" || f[1] == "ambiguous"):
			errs[i] = fmt.Errorf("git has no object %s (%s)", id, f[1])
			continue
		case len(f) != 3 || f[0] != id:
			return fmt.Errorf("an answer %q for %s", truncate(head), id)
		}
		n, perr := strconv.ParseInt(f[2], 10, 64)
		switch {
		case perr != nil || n < 0:
			return fmt.Errorf("an answer %q for %s", truncate(head), id)
		case f[1] != "blob":
			errs[i] = fmt.Errorf("object %s is a %s, not a blob", id, f[1])
			return errors.New("an object not a blob") // its contents follow, unread: stop
		case n != sizes[i]:
			errs[i] = fmt.Errorf("object %s is %d bytes, not %d", id, n, sizes[i])
			return errors.New("a blob of another size") // stop rather than read it
		}
		b := make([]byte, n+1)
		if _, err := io.ReadFull(r, b); err != nil {
			return err
		}
		if b[n] != '\n' {
			return fmt.Errorf("the contents of %s not ended by a newline", id)
		}
		data[i], errs[i] = b[:n], nil
	}
	return nil
}

func isOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func truncate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 100 {
		return s[:100] + "…"
	}
	return s
}

// progress restarts t (Stall) on each read that brings output.
type progress struct {
	r io.Reader
	t *time.Timer
}

func (p *progress) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.t.Reset(Stall)
	}
	return n, err
}

// capWriter keeps at most left bytes of what is written to it.
type capWriter struct {
	w    io.Writer
	left int
}

func (c *capWriter) Write(p []byte) (int, error) {
	if k := min(len(p), c.left); k > 0 {
		c.w.Write(p[:k])
		c.left -= k
	}
	return len(p), nil
}
