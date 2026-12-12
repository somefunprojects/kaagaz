package gitlist

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// blobReader holds the Lister's one `git cat-file --batch-command`
// process. Calls take turns on it (one request on the pipe at a time), so
// a reader waits for the read ahead of it and no longer. The process
// starts at the first Blob and ends at Close, after IdleBlobs without a
// call, or when a read fails part way (the next call starts a new one).
type blobReader struct {
	l    *Lister
	once sync.Once
	turn chan struct{} // holds one token while a request is on the pipe

	mu     sync.Mutex // p, closed, idle
	p      *catFile
	closed bool
	idle   *time.Timer
}

type catFile struct {
	cmd  *exec.Cmd
	in   *os.File
	outF *os.File
	out  *bufio.Reader
	done chan struct{} // closed once the process is reaped
}

func (b *blobReader) init() { b.once.Do(func() { b.turn = make(chan struct{}, 1) }) }

func (b *blobReader) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

// Blob returns the bytes of the blob id (hex, full length) as the object
// store holds them: no filter or textconv is applied, so for a file with
// a filter driver it is the filtered form. A blob over max bytes is
// refused (TooBig) without being read. The read has the Lister's time
// limit (and ctx's); a read that passes it, or fails part way, ends the
// process.
func (l *Lister) Blob(ctx context.Context, id string, max int64) ([]byte, error) {
	b := &l.blobs
	b.init()
	if !isOID(id) {
		return nil, &Error{Kind: Missing, Call: "git cat-file", Detail: strconv.Quote(id) + " (not a full object id)"}
	}
	ctx, cancel := context.WithTimeout(ctx, l.opt.Timeout)
	defer cancel()
	start := time.Now()
	timeout := func() error { return ctxError(ctx, "git cat-file", start) }
	if ctx.Err() != nil {
		return nil, timeout()
	}
	select {
	case b.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, timeout()
	}
	defer func() { <-b.turn }()
	// Both may have been ready, and select picks at random: a call whose
	// time is up never reaches the process (its AfterFunc would end it
	// for everyone).
	if ctx.Err() != nil {
		return nil, timeout()
	}
	p, err := b.proc(ctx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { defer safego.Catch("gitlist blob cancel", safego.Unowned); b.drop(p) })
	data, clean, err := p.read(id, max)
	stopped := !stop()
	if err != nil && !clean {
		b.drop(p)
		switch {
		case b.isClosed():
			return nil, &Error{Kind: Closed, Call: "git cat-file"}
		case stopped || ctx.Err() != nil:
			return nil, timeout()
		}
		var e *Error
		if errors.As(err, &e) {
			return nil, e
		}
		return nil, &Error{Kind: Failed, Call: "git cat-file", Exit: -1, Stderr: err.Error(), err: err}
	}
	b.touch()
	return data, err
}

// proc is the running process, started if there is none.
func (b *blobReader) proc(ctx context.Context) (*catFile, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, &Error{Kind: Closed, Call: "git cat-file"}
	}
	if b.p != nil {
		return b.p, nil
	}
	p, err := startCatFile(&b.l.r)
	if err != nil {
		return nil, err
	}
	b.p = p
	return p, nil
}

func startCatFile(r *runner) (*catFile, error) {
	// Not CommandContext: the process outlives the call that starts it;
	// each read is bounded instead (Blob's AfterFunc).
	cmd := r.command(context.Background(), []string{"cat-file", "--batch-command"})
	cmd.Cancel = nil
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, &Error{Kind: Failed, Call: "git cat-file", Exit: -1, Stderr: err.Error(), err: err}
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, &Error{Kind: Failed, Call: "git cat-file", Exit: -1, Stderr: err.Error(), err: err}
	}
	cmd.Stdin, cmd.Stdout = inR, outW
	if err := cmd.Start(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, startError(r.git, err)
	}
	inR.Close()
	outW.Close()
	if r.started != nil {
		r.started("git cat-file", cmd.Process.Pid)
	}
	p := &catFile{cmd: cmd, in: inW, outF: outR, out: bufio.NewReaderSize(outR, 256<<10), done: make(chan struct{})}
	safego.Go("gitlist cat-file wait", safego.Unowned, func() {
		defer close(p.done)
		_ = cmd.Wait()
	})
	return p, nil
}

// kill ends the process and its group, closes our pipe ends (a read in
// flight returns), and waits (bounded) until it is reaped.
func (p *catFile) kill() {
	_ = killGroup(p.cmd.Process)
	p.in.Close()
	p.outF.Close()
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
	}
}

// drop ends p and forgets it if it is still the current process.
func (b *blobReader) drop(p *catFile) {
	b.mu.Lock()
	if b.p == p {
		b.p = nil
	}
	b.mu.Unlock()
	p.kill()
}

// touch restarts the idle clock.
func (b *blobReader) touch() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	idle := b.l.opt.IdleBlobs
	if b.idle == nil {
		b.idle = time.AfterFunc(idle, func() { defer safego.Catch("gitlist cat-file idle", safego.Unowned); b.idleStop() })
		return
	}
	b.idle.Reset(idle)
}

// idleStop ends the process if no request is on it; a busy one is
// looked at again an idle time later.
func (b *blobReader) idleStop() {
	select {
	case b.turn <- struct{}{}:
	default:
		b.touch()
		return
	}
	b.mu.Lock()
	p := b.p
	b.p = nil
	b.mu.Unlock()
	if p != nil {
		p.kill()
	}
	<-b.turn
}

// close ends the process for good; a read in flight returns Closed.
func (b *blobReader) close() {
	b.mu.Lock()
	b.closed = true
	p := b.p
	b.p = nil
	if b.idle != nil {
		b.idle.Stop()
	}
	b.mu.Unlock()
	if p != nil {
		p.kill()
	}
}

// running reports whether a cat-file process is up (tests).
func (b *blobReader) running() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.p != nil
}

// Close ends the cat-file process. Later calls return a Closed error.
func (l *Lister) Close() error {
	l.closeLists()
	l.blobs.close()
	return nil
}

// read asks for id's size and type, then its contents. clean reports
// that the pipe is still in step after an error (missing, not a blob,
// over max), so the process can be kept.
func (p *catFile) read(id string, max int64) (data []byte, clean bool, err error) {
	typ, size, missing, err := p.ask("info "+id, id)
	if err != nil {
		return nil, false, err
	}
	switch {
	case missing != "":
		return nil, true, &Error{Kind: Missing, Call: "git cat-file", Detail: id + missing}
	case typ != "blob":
		return nil, true, &Error{Kind: Missing, Call: "git cat-file", Detail: id + " (it is a " + typ + ", not a blob)"}
	case size > max:
		return nil, true, &Error{Kind: TooBig, Call: "git cat-file",
			Detail: id + " is " + strconv.FormatInt(size, 10) + " bytes, over the limit of " + strconv.FormatInt(max, 10)}
	}
	typ2, size2, missing2, err := p.ask("contents "+id, id)
	if err != nil {
		return nil, false, err
	}
	if missing2 != "" || typ2 != typ || size2 != size {
		return nil, false, &Error{Kind: BadOutput, Call: "git cat-file", Detail: "the object changed between two answers"}
	}
	data = make([]byte, size+1)
	if _, err := io.ReadFull(p.out, data); err != nil {
		return nil, false, err
	}
	if data[size] != '\n' {
		return nil, false, &Error{Kind: BadOutput, Call: "git cat-file", Detail: "contents not ended by a newline"}
	}
	return data[:size], false, nil
}

// BlobInfo returns the blob's object id and byte size for spec (for example
// "<headOID>:<repoPath>") through the Lister's cat-file process, without
// reading its contents. Missing, non-blob, or invalid specs return Missing.
func (l *Lister) BlobInfo(ctx context.Context, spec string) (oid string, size int64, err error) {
	if spec == "" || strings.ContainsAny(spec, "\r\n") {
		return "", 0, &Error{Kind: Missing, Call: "git cat-file", Detail: strconv.Quote(spec) + " (invalid object spec)"}
	}
	b := &l.blobs
	b.init()
	ctx, cancel := context.WithTimeout(ctx, l.opt.Timeout)
	defer cancel()
	start := time.Now()
	timeout := func() error { return ctxError(ctx, "git cat-file", start) }
	if ctx.Err() != nil {
		return "", 0, timeout()
	}
	select {
	case b.turn <- struct{}{}:
	case <-ctx.Done():
		return "", 0, timeout()
	}
	defer func() { <-b.turn }()
	if ctx.Err() != nil {
		return "", 0, timeout()
	}
	p, err := b.proc(ctx)
	if err != nil {
		return "", 0, err
	}
	stop := context.AfterFunc(ctx, func() { defer safego.Catch("gitlist blob info cancel", safego.Unowned); b.drop(p) })
	oid, typ, size, missing, err := p.askSpec("info "+spec, "")
	stopped := !stop()
	if err != nil {
		b.drop(p)
		switch {
		case b.isClosed():
			return "", 0, &Error{Kind: Closed, Call: "git cat-file"}
		case stopped || ctx.Err() != nil:
			return "", 0, timeout()
		}
		var e *Error
		if errors.As(err, &e) {
			return "", 0, e
		}
		return "", 0, &Error{Kind: Failed, Call: "git cat-file", Exit: -1, Stderr: err.Error(), err: err}
	}
	b.touch()
	switch {
	case missing != "":
		return "", 0, &Error{Kind: Missing, Call: "git cat-file", Detail: spec + missing}
	case typ != "blob":
		return "", 0, &Error{Kind: Missing, Call: "git cat-file", Detail: spec + " (it is a " + typ + ", not a blob)"}
	}
	return oid, size, nil
}

// ask sends one command and reads its header: "<oid> <type> <size>", or
// "<id> missing" / "<id> ambiguous" (missing is then " (missing)" etc.).
//
// An answer for another object than id means the pipe is out of step:
// BadOutput, never another object's bytes.
func (p *catFile) ask(cmd, id string) (typ string, size int64, missing string, err error) {
	_, typ, size, missing, err = p.askSpec(cmd, id)
	return typ, size, missing, err
}

func (p *catFile) askSpec(cmd, wantID string) (oid, typ string, size int64, missing string, err error) {
	if _, err := io.WriteString(p.in, cmd+"\n"); err != nil {
		return "", "", 0, "", err
	}
	line, err := p.out.ReadString('\n')
	if err != nil {
		return "", "", 0, "", err
	}
	trimmed := strings.TrimSuffix(line, "\n")
	if wantID == "" {
		if strings.HasSuffix(trimmed, " missing") {
			return "", "", 0, " (missing)", nil
		}
		if strings.HasSuffix(trimmed, " ambiguous") {
			return "", "", 0, " (ambiguous)", nil
		}
	}
	f := strings.Fields(trimmed)
	switch {
	case wantID != "" && len(f) >= 1 && f[0] != wantID:
		return "", "", 0, "", &Error{Kind: BadOutput, Call: "git cat-file", Detail: "an answer for " + strconv.Quote(truncate(f[0])) + ", not " + wantID}
	case len(f) == 2 && (f[1] == "missing" || f[1] == "ambiguous"):
		return "", "", 0, " (" + f[1] + ")", nil
	case len(f) == 3 && (wantID != "" || isOID(f[0])):
		n, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil || n < 0 {
			break
		}
		return f[0], f[1], n, "", nil
	}
	return "", "", 0, "", &Error{Kind: BadOutput, Call: "git cat-file", Detail: "header " + strconv.Quote(truncate(line))}
}

// TreeEntry is the entry rev (a commit or a tree, as git resolves it)
// holds at path (slash-separated, from the top), through git ls-tree:
// its mode ("100644", "100755", "120000", "040000", "160000"), type and
// object id. Missing when rev holds nothing there.
func (l *Lister) TreeEntry(ctx context.Context, rev, path string) (mode, typ, oid string, err error) {
	if rev == "" || path == "" || strings.ContainsAny(rev, "\x00\r\n") || strings.ContainsRune(path, 0) {
		return "", "", "", &Error{Kind: Missing, Call: "git ls-tree", Detail: strconv.Quote(rev + ":" + path)}
	}
	found := false
	_, err = l.r.run(ctx, call{name: "git ls-tree", args: []string{"ls-tree", "-z", "--end-of-options", rev, "--", path}}, func(t *tokens) error {
		for {
			tok, err := t.next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			head, name, ok := strings.Cut(tok, "\t")
			f := strings.Fields(head)
			if !ok || len(f) != 3 || !isOID(f[2]) {
				return &Error{Kind: BadOutput, Call: "git ls-tree", Detail: "entry " + strconv.Quote(truncate(tok))}
			}
			if name == path && !found {
				mode, typ, oid, found = f[0], f[1], f[2], true
			}
		}
	})
	switch {
	case err != nil:
		return "", "", "", err
	case !found:
		return "", "", "", &Error{Kind: Missing, Call: "git ls-tree", Detail: strconv.Quote(rev + ":" + path)}
	}
	return mode, typ, oid, nil
}
