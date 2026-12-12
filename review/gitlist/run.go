package gitlist

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/gitguard"
)

// Version is a git version, major.minor.
type Version struct{ Major, Minor int }

func (v Version) String() string { return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) }

func (v Version) less(w Version) bool {
	return v.Major < w.Major || v.Major == w.Major && v.Minor < w.Minor
}

// MinVersion is the oldest git this package runs. 2.36 is the first git
// that reads core.fsmonitor=false as "off": older git takes any value
// that is not a path as the name of a hook program and runs it on every
// status and diff. 2.36 also brought cat-file --batch-command (Blob's
// size check before reading). Every other flag used is older (porcelain
// v2 2.11, --no-optional-locks 2.15, --end-of-options 2.24).
var MinVersion = Version{2, 36}

const minWhy = "core.fsmonitor=false turns the file monitor off only from 2.36"

// globalArgs come before every subcommand: R104's guards (gitguard.Args).
// Pathspecs literal does not stop `git diff` writing the index it reads;
// List gives it a copy (index.go).
var globalArgs = gitguard.Args

// procAttr and killGroup: a process group of git's own, killed whole
// (gitguard).
var (
	procAttr  = gitguard.ProcAttr
	killGroup = gitguard.KillGroup
)

// runner runs one git program against one working tree. Every call has a
// time limit, starts no shell, and reads at most maxOut bytes of output.
type runner struct {
	git     string
	dir     string // passed as -C; "" for none
	env     []string
	timeout time.Duration
	maxOut  int64
	// started, if set, is told each process's pid (tests).
	started func(what string, pid int)
}

// call is one git invocation.
type call struct {
	name  string // "git diff", for sentences
	args  []string
	stdin []byte
	// okExit are exit statuses that are not failures (besides 0).
	okExit []int
	// tempIndex is an index file of the call's own (absolute): git runs
	// on it with tempIndexConfig instead of on the List's copy.
	tempIndex string
	// optional are filter drivers this call makes not required.
	optional []string
	// notLiteral drops --literal-pathspecs for this call: check-ignore
	// refuses it. Such a call must make its paths safe itself ("./").
	notLiteral bool
	// config are settings for this call alone (GIT_CONFIG_COUNT).
	config [][2]string
}

// runResult is what a call left besides its parsed output.
type runResult struct {
	stderr []byte
	// over: the output passed maxOut and reading stopped there.
	over bool
}

// errOver is what the output reader returns once maxOut bytes were read.
var errOver = errors.New("output cap reached")

// gitEnv is the environment for every git call (gitguard.Env).
func gitEnv() []string { return gitguard.Env() }

// command builds the exec.Cmd for args under the guards: no shell, its own
// process group (so a stop ends git and anything it started), the guarded
// arguments and environment (guards).
func (r *runner) command(ctx context.Context, args []string) *exec.Cmd {
	return r.commandFor(ctx, call{args: args})
}

func (r *runner) commandFor(ctx context.Context, c call) *exec.Cmd {
	argv, env := r.guards(ctx, c)
	cmd := exec.CommandContext(ctx, r.git, append(argv, c.args...)...)
	cmd.Env = env
	cmd.SysProcAttr = procAttr()
	cmd.Cancel = func() error { return killGroup(cmd.Process) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// guards is every setting of ours for one git call, built here for every
// call and nowhere else: the arguments before the subcommand (globalArgs,
// then -C) and the environment (gitEnv's, then the index and the
// configuration this call needs). It is the only place that sets
// GIT_INDEX_FILE or GIT_CONFIG_*, so no two settings can overwrite each
// other.
//
// The index: the call's own temporary one (tempIndex, with
// tempIndexConfig), else the List's copy of the repository's (index.go,
// with core.splitIndex=false: a split index is read with its shared part
// from .git and written whole into the copy, so nothing new goes into
// .git), else the repository's own (calls outside a List only read it).
// Configuration goes as GIT_CONFIG_COUNT/KEY/VALUE (git 2.31+; any byte
// may be in a filter driver's name).
func (r *runner) guards(ctx context.Context, c call) (argv, env []string) {
	for _, a := range globalArgs {
		if !(c.notLiteral && a == "--literal-pathspecs") {
			argv = append(argv, a)
		}
	}
	if r.dir != "" {
		argv = append(argv, "-C", r.dir)
	}
	env = append([]string{}, r.env...)
	if c.notLiteral {
		env = append(env, "GIT_LITERAL_PATHSPECS=0") // the last value of a key wins
	}
	var cfg [][2]string
	if idx, private := ctx.Value(privateIndexKey{}).(string); c.tempIndex != "" {
		env = append(env, "GIT_INDEX_FILE="+c.tempIndex)
		cfg = append(cfg, tempIndexConfig...)
	} else if private {
		env = append(env, "GIT_INDEX_FILE="+idx)
		cfg = append(cfg, [2]string{"core.splitIndex", "false"})
	}
	cfg = append(cfg, c.config...)
	for _, d := range c.optional {
		cfg = append(cfg, [2]string{"filter." + d + ".required", "false"})
	}
	if len(cfg) > 0 {
		env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(cfg)))
		for i, kv := range cfg {
			n := strconv.Itoa(i)
			env = append(env, "GIT_CONFIG_KEY_"+n+"="+kv[0], "GIT_CONFIG_VALUE_"+n+"="+kv[1])
		}
	}
	return argv, env
}

// run starts c, hands its output to parse, and waits for git to end, all
// within the runner's time limit (and ctx's). parse reads NUL-terminated
// tokens; it must read to the end or return an error. When the limit
// passes, git and its process group are killed and the output pipe is
// closed, so a git that hangs, or a child of git that keeps the pipe open,
// cannot keep run waiting.
func (r *runner) run(ctx context.Context, c call, parse func(*tokens) error) (runResult, error) {
	var res runResult
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	cmd := r.commandFor(ctx, c)
	if c.stdin != nil {
		cmd.Stdin = bytes.NewReader(c.stdin)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return res, &Error{Kind: Failed, Call: c.name, Exit: -1, Stderr: err.Error(), err: err}
	}
	cmd.Stdout = pw
	stderr := &capBuffer{max: 64 << 10}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		if cerr := ctxError(ctx, c.name, start); cerr != nil {
			return res, cerr // exec refuses to start on a done context: not a missing git
		}
		return res, startError(r.git, err)
	}
	pw.Close()
	if r.started != nil {
		r.started(c.name, cmd.Process.Pid)
	}
	// Closing our end unblocks a read that a stray child of git would
	// otherwise hold open after git itself was killed.
	unblock := context.AfterFunc(ctx, func() { defer safego.Catch("gitlist unblock", safego.Unowned); pr.Close() })
	cr := &capReader{r: pr, left: r.maxOut}
	var perr error
	if parse != nil {
		perr = parse(newTokens(cr))
	}
	if perr == nil {
		_, perr = io.Copy(io.Discard, cr) // what parse left; normally nothing
	}
	res.over = cr.over
	if perr != nil && !cr.eof {
		// Stop git: we will read no more of what it writes. After its end
		// (eof) git exits by itself, and a kill of ours could land before
		// its exit and pass for its own death.
		cancelStop(cmd)
	}
	werr := cmd.Wait()
	unblock()
	pr.Close()
	res.stderr = stderr.Bytes()

	if cerr := ctxError(ctx, c.name, start); cerr != nil && !res.over {
		return res, cerr
	}
	if res.over {
		return res, nil // stopped on purpose; the caller says "at least"
	}
	// Output git ended itself (eof), then git failed: git's failure is
	// the error, not our reading of an answer it did not finish (git
	// killed by SIGBUS part way through an entry).
	if perr != nil && !errors.Is(perr, errOver) && (!cr.eof || exitOK(werr, c.okExit)) {
		var e *Error
		if errors.As(perr, &e) {
			return res, e
		}
		if errors.Is(perr, io.ErrUnexpectedEOF) {
			return res, &Error{Kind: BadOutput, Call: c.name, Detail: "its output ended part way through an entry", err: perr}
		}
		return res, &Error{Kind: BadOutput, Call: c.name, Detail: perr.Error(), err: perr}
	}
	if !exitOK(werr, c.okExit) {
		var ee *exec.ExitError
		if errors.As(werr, &ee) {
			return res, &Error{Kind: Failed, Call: c.name, Exit: ee.ExitCode(), Stderr: firstLine(res.stderr), Output: string(res.stderr), err: werr}
		}
		return res, &Error{Kind: Failed, Call: c.name, Exit: -1, Stderr: werr.Error(), err: werr}
	}
	return res, nil
}

// exitOK: git's wait error werr is no failure (none, or an exit status in ok).
func exitOK(werr error, ok []int) bool {
	var ee *exec.ExitError
	return werr == nil || errors.As(werr, &ee) && slices.Contains(ok, ee.ExitCode())
}

// ctxError is the error for a call that ctx stopped, nil while ctx is not
// done: a deadline is "did not finish within …", a cancel "cancelled"
// (both Kind Timeout). Every path that can meet a done context (a start
// refused, a wait cut, a stat pool stopped) words it here.
func ctxError(ctx context.Context, name string, start time.Time) error {
	err := ctx.Err()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return &Error{Kind: Timeout, Call: name, After: time.Since(start).Round(time.Millisecond), err: err}
	}
	return &Error{Kind: Timeout, Call: name, Detail: "cancelled", err: err}
}

// cancelStop kills cmd's process group now.
func cancelStop(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = killGroup(cmd.Process)
	}
}

func startError(git string, err error) error {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return &Error{Kind: NoGit, Detail: "no program at " + git, err: err}
	}
	if errors.Is(err, syscall.E2BIG) { // git is there: the command was too long
		return &Error{Kind: Failed, Exit: -1, Stderr: "it could not be started: " + err.Error(), err: err}
	}
	return &Error{Kind: NoGit, Detail: err.Error(), err: err}
}

// capReader reads at most left bytes; then it reports errOver.
type capReader struct {
	r    io.Reader
	left int64
	over bool
	eof  bool // the output's end was read: every writer closed it
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		// One more byte tells "exactly the cap" from "more than the cap".
		var b [1]byte
		n, err := c.r.Read(b[:])
		if n > 0 {
			c.over = true
			return 0, errOver
		}
		c.eof = c.eof || err == io.EOF
		return 0, err
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	c.eof = c.eof || err == io.EOF
	return n, err
}

// capBuffer keeps the first max bytes written to it.
type capBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (c *capBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (c *capBuffer) Bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Clone(c.buf.Bytes())
}

// tokens splits git's -z output at NUL bytes.
type tokens struct{ br *bufio.Reader }

func newTokens(r io.Reader) *tokens { return &tokens{br: bufio.NewReaderSize(r, 64<<10)} }

// next is the next NUL-terminated token without its NUL. A last token
// with no NUL (output cut short) is not returned: next returns the read
// error (io.EOF at a clean end, errOver at the cap).
//
// A clean end with bytes after the last NUL (git exited part way through
// an entry) is io.ErrUnexpectedEOF: what came is not all of git's answer.
func (t *tokens) next() (string, error) {
	b, err := t.br.ReadSlice(0)
	if err == nil {
		return string(b[:len(b)-1]), nil
	}
	if !errors.Is(err, bufio.ErrBufferFull) {
		return "", partial(err, len(b))
	}
	long := append([]byte{}, b...)
	for {
		b, err = t.br.ReadSlice(0)
		long = append(long, b...)
		if err == nil {
			return string(long[:len(long)-1]), nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return "", partial(err, len(long))
		}
	}
}

func partial(err error, pending int) error {
	if errors.Is(err, io.EOF) && pending > 0 {
		return io.ErrUnexpectedEOF
	}
	return err
}

// mustNext is next for a token that has to follow: a clean end there is
// output in the wrong form.
func (t *tokens) mustNext(what string) (string, error) {
	s, err := t.next()
	if errors.Is(err, io.EOF) {
		return "", fmt.Errorf("output ended before %s", what)
	}
	return s, err
}

// ---------------------------------------------------------------- version

var versions struct {
	sync.Mutex
	of map[string]versionResult // by the git program's path
}

type versionResult struct {
	v   Version
	err error
}

// checkVersion runs "git version" once per git program per process and
// refuses one older than MinVersion. The result is kept by program path,
// so a different git (PATH changed, Options.Git) is checked on its own.
func checkVersion(ctx context.Context, r *runner) (Version, error) {
	versions.Lock()
	defer versions.Unlock()
	if res, ok := versions.of[r.git]; ok {
		return res.v, res.err
	}
	v, err := readVersion(ctx, r)
	if k := KindOf(err); err != nil && k != OldGit {
		return v, err // a timeout, a cancel or a failed start may pass: asked again next time
	}
	if versions.of == nil {
		versions.of = map[string]versionResult{}
	}
	versions.of[r.git] = versionResult{v, err}
	return v, err
}

func readVersion(ctx context.Context, r *runner) (Version, error) {
	vr := *r
	vr.dir = ""
	vr.timeout = min(r.timeout, 10*time.Second)
	var out string
	_, err := vr.run(ctx, call{name: "git version", args: []string{"version"}}, func(t *tokens) error {
		b, err := io.ReadAll(io.LimitReader(t.br, 4096))
		out = string(b)
		return err
	})
	if err != nil {
		return Version{}, err
	}
	v, ok := parseVersion(out)
	if !ok {
		return Version{}, &Error{Kind: OldGit, Detail: strconv.Quote(firstLine([]byte(out))) + " (not a version git prints)"}
	}
	if v.less(MinVersion) {
		return v, &Error{Kind: OldGit, Detail: v.String()}
	}
	return v, nil
}

// parseVersion reads "git version 2.54.0 (Apple Git-157)".
func parseVersion(s string) (Version, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(s), "git version ")
	if !ok {
		return Version{}, false
	}
	f := strings.SplitN(strings.Fields(rest + " ")[0], ".", 3)
	if len(f) < 2 {
		return Version{}, false
	}
	maj, err1 := strconv.Atoi(f[0])
	minor := strings.TrimRightFunc(f[1], func(r rune) bool { return r < '0' || r > '9' })
	mn, err2 := strconv.Atoi(minor)
	if err1 != nil || err2 != nil {
		return Version{}, false
	}
	return Version{maj, mn}, true
}
