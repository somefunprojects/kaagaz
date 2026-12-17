package goplsclient

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

const (
	defaultShutdownTimeout = 5 * time.Second
	stderrBufferLimit      = 8 << 10
	waitDrainGrace         = 150 * time.Millisecond
	writeQueueCap          = 256
)

// Options configures starting a gopls child process and LSP session.
type Options struct {
	Binary          string
	Args            []string
	Folders         []string
	Dir             string
	Env             []string
	ShutdownTimeout time.Duration
	// OnPanic is the owner's report of a panic on one of the client's
	// goroutines (the front's: the lookups service stops, R100). nil:
	// safego.ServiceDown of "lookups".
	OnPanic func(what string, r any, stack []byte)
	// Alive is the owner's word on whether answers may still be handed
	// back: nil while its service runs, else why not (R100: a dead lookups
	// service's late answers are dropped). Every answer passes it at the one
	// place it is handed back (call). nil: always.
	Alive func() error
}

// lookupsDown is the report of a panic with no owner given: the lookups
// service is down.
func lookupsDown(what string, r any, stack []byte) { safego.ServiceDown("lookups", what, r, stack) }

type rpcResult struct {
	raw    json.RawMessage
	rpcErr *RPCError
}

type writeItem struct {
	frame     []byte
	done      chan error // nil for fire-and-forget writes
	onSend    func()
	afterSend func()
	state     atomic.Int32 // 0=queued, 1=sending, 2=cancelled
}

// Client manages a single LSP stdio session with one gopls process.
type Client struct {
	alive           func() error // Options.Alive; nil: always
	stdin           io.WriteCloser
	stdout, stderr  io.ReadCloser
	cmd             *exec.Cmd
	pid             int
	shutdownTimeout time.Duration
	writeStall      time.Duration             // WriteStall when started
	report          func(string, any, []byte) // the owner's report of a panic

	work atomic.Pointer[Work] // gopls's work in progress ($/progress begin, until its end); nil: none

	closeStdinOnce, closeStdoutOnce, closeStderrOnce sync.Once
	shutdownOnce, doneOnce                           sync.Once

	done, readDone, stderrDone, procDone chan struct{}
	pendingCh                            chan struct{}
	writeCh                              chan *writeItem
	wg                                   sync.WaitGroup

	mu                     sync.Mutex
	nextID                 int64
	pending                map[int64]chan rpcResult
	folders                []lspWorkspaceFolder
	openBuffers            map[string]string
	waited                 bool // waitLoop has killed the group and is reaping gopls: signal nothing after
	closing                bool
	termErr, waitErr, sErr error

	stderrMu  sync.Mutex
	stderrBuf []byte
}

// Start spawns gopls using opts and completes the LSP initialize/initialized handshake.
func Start(ctx context.Context, opts Options) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.Binary == "" {
		return nil, errors.New("goplsclient: Binary must not be empty")
	}
	folders, cleanDirs, err := normalizeFolders(opts.Folders)
	if err != nil {
		return nil, err
	}
	dir := opts.Dir
	if dir == "" {
		if len(cleanDirs) > 0 {
			dir = cleanDirs[0]
		} else {
			dir = os.TempDir()
		}
	}

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("goplsclient: create stdin pipe: %w", err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW)
		return nil, fmt.Errorf("goplsclient: create stdout pipe: %w", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW)
		return nil, fmt.Errorf("goplsclient: create stderr pipe: %w", err)
	}

	cmd := exec.Command(opts.Binary, opts.Args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdinR, stdoutW, stderrW
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if len(opts.Env) > 0 {
		cmd.Env = opts.Env
	}
	if err := cmd.Start(); err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW, stderrR, stderrW)
		return nil, fmt.Errorf("goplsclient: start %q: %w", opts.Binary, err)
	}
	closeAll(stdinR, stdoutW, stderrW)

	c, err := startInitialized(ctx, stdinW, stdoutR, stderrR, cmd, cmd.Process.Pid, folders, opts.ShutdownTimeout, opts.OnPanic)
	if c != nil {
		c.alive = opts.Alive // before any caller has c: initialize's answer is the start's own
	}
	return c, err
}

func startWithTransport(ctx context.Context, stdin io.WriteCloser, stdout io.ReadCloser, folders []string, shutdownTimeout time.Duration) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		closeAll(stdin, stdout)
		return nil, err
	}
	wsFolders, _, err := normalizeFolders(folders)
	if err != nil {
		closeAll(stdin, stdout)
		return nil, err
	}
	return startInitialized(ctx, stdin, stdout, nil, nil, 0, wsFolders, shutdownTimeout, nil)
}

func startInitialized(
	ctx context.Context,
	stdin io.WriteCloser,
	stdout, stderr io.ReadCloser,
	cmd *exec.Cmd,
	pid int,
	folders []lspWorkspaceFolder,
	shutdownTimeout time.Duration,
	report func(what string, r any, stack []byte),
) (*Client, error) {
	if shutdownTimeout <= 0 {
		shutdownTimeout = defaultShutdownTimeout
	}
	c := &Client{
		stdin: stdin, stdout: stdout, stderr: stderr, cmd: cmd, pid: pid,
		shutdownTimeout: shutdownTimeout,
		writeStall:      WriteStall,
		done:            make(chan struct{}),
		readDone:        make(chan struct{}),
		pendingCh:       make(chan struct{}, 1),
		writeCh:         make(chan *writeItem, writeQueueCap),
		nextID:          1,
		pending:         make(map[int64]chan rpcResult),
		folders:         folders,
		openBuffers:     make(map[string]string),
	}
	if cmd != nil {
		c.procDone = make(chan struct{})
	}
	if report == nil {
		report = lookupsDown
	}
	c.report = report
	if stderr != nil {
		c.stderrDone = make(chan struct{})
		c.wg.Add(1)
		safego.GoDone(&c.wg, "goplsclient: the stderrLoop", report, c.stderrLoop)
	}
	c.wg.Add(2)
	safego.GoDone(&c.wg, "goplsclient: the writeLoop", report, c.writeLoop)
	safego.GoDone(&c.wg, "goplsclient: the readLoop", report, c.readLoop)
	if c.cmd != nil {
		c.wg.Add(1)
		safego.GoDone(&c.wg, "goplsclient: the waitLoop", report, c.waitLoop)
	}

	if err := c.initialize(ctx, folders); err != nil {
		c.abortStartup()
		return nil, err
	}
	return c, nil
}

// PID returns the OS process ID of the running gopls child, or 0 for in-memory transports.
func (c *Client) PID() int { return c.pid }

// Exited: the client can no longer reach gopls: it failed (a pipe broke, or
// the process ended; the process may outlive a broken pipe), or the process
// has ended and been reaped.
func (c *Client) Exited() bool {
	select {
	case <-c.done:
		return true
	case <-c.procDone: // nil for in-memory transports: never
		return true
	default:
		return false
	}
}

func (c *Client) initialize(ctx context.Context, folders []lspWorkspaceFolder) error {
	var rootURI any
	if len(folders) > 0 {
		rootURI = folders[0].URI
	}
	if folders == nil {
		folders = []lspWorkspaceFolder{}
	}
	params := map[string]any{
		"processId": os.Getpid(), "clientInfo": map[string]any{"name": "kaagaz-goplsclient"},
		"rootUri": rootURI, "workspaceFolders": folders,
		"capabilities": map[string]any{
			"workspace": map[string]any{
				"workspaceFolders":      true,
				"configuration":         true,
				"didChangeWatchedFiles": map[string]any{"dynamicRegistration": true},
			},
			"textDocument": map[string]any{
				"definition":      map[string]any{"linkSupport": false},
				"hover":           map[string]any{"contentFormat": []string{"plaintext"}},
				"synchronization": map[string]any{"dynamicRegistration": false, "didSave": false},
			},
			"window": map[string]any{"workDoneProgress": true},
		},
	}
	if _, err := c.call(ctx, "initialize", params, nil); err != nil {
		return fmt.Errorf("goplsclient: initialize: %w", err)
	}
	if _, err := c.notify(ctx, "initialized", map[string]any{}, nil); err != nil {
		return fmt.Errorf("goplsclient: initialized: %w", err)
	}
	return nil
}

func (c *Client) abortStartup() {
	c.mu.Lock()
	c.closing = true
	c.mu.Unlock()
	c.fail(ErrClosed)
	if c.cmd != nil {
		select {
		case <-c.procDone:
		default:
			c.killProcess()
			<-c.procDone
		}
	}
	closePipe(&c.closeStdoutOnce, c.stdout)
	closePipe(&c.closeStderrOnce, c.stderr)
	c.wg.Wait()
}

// AddFolders adds workspace folders to the running LSP session.
func (c *Client) AddFolders(ctx context.Context, paths ...string) error {
	return c.ChangeFolders(ctx, paths, nil)
}

// RemoveFolders removes workspace folders from the running LSP session.
func (c *Client) RemoveFolders(ctx context.Context, paths ...string) error {
	return c.ChangeFolders(ctx, nil, paths)
}

// ChangeFolders updates workspace folders via workspace/didChangeWorkspaceFolders.
func (c *Client) ChangeFolders(ctx context.Context, added, removed []string) error {
	addedWS, _, err := normalizeFolders(added)
	if err != nil {
		return err
	}
	removedWS, _, err := normalizeFolders(removed)
	if err != nil {
		return err
	}
	params := map[string]any{"event": map[string]any{"added": addedWS, "removed": removedWS}}
	_, err = c.notify(ctx, "workspace/didChangeWorkspaceFolders", params, func() {
		removeSet := make(map[string]struct{}, len(removedWS))
		for _, rf := range removedWS {
			removeSet[rf.URI] = struct{}{}
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		next := make([]lspWorkspaceFolder, 0, len(c.folders)+len(addedWS))
		seen := make(map[string]struct{}, len(c.folders)+len(addedWS))
		for _, f := range c.folders {
			if _, drop := removeSet[f.URI]; !drop {
				seen[f.URI] = struct{}{}
				next = append(next, f)
			}
		}
		for _, af := range addedWS {
			if _, dup := seen[af.URI]; !dup {
				seen[af.URI] = struct{}{}
				next = append(next, af)
			}
		}
		c.folders = next
	})
	return err
}

// DidChangeWatchedFiles notifies gopls about on-disk file creations, edits, or deletions.
func (c *Client) DidChangeWatchedFiles(ctx context.Context, events ...FileEvent) error {
	if len(events) == 0 {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		return c.checkAlive("")
	}
	changes := make([]map[string]any, 0, len(events))
	for _, ev := range events {
		if ev.Type < FileCreated || ev.Type > FileDeleted {
			return fmt.Errorf("goplsclient: invalid FileChangeType %d", ev.Type)
		}
		_, uri, err := cleanPathAndURI(ev.Path)
		if err != nil {
			return err
		}
		changes = append(changes, map[string]any{"uri": uri, "type": int(ev.Type)})
	}
	_, err := c.notify(ctx, "workspace/didChangeWatchedFiles", map[string]any{"changes": changes}, nil)
	return err
}

// DidOpen notifies gopls of an open unsaved buffer for path.
func (c *Client) DidOpen(ctx context.Context, path string, version int, text string) error {
	clean, uri, err := cleanPathAndURI(path)
	if err != nil {
		return err
	}
	params := map[string]any{"textDocument": lspTextDocumentItem{URI: uri, LanguageID: languageID(clean), Version: version, Text: text}}
	_, err = c.notify(ctx, "textDocument/didOpen", params, func() { c.setBuffer(clean, text) })
	return err
}

// DidChange sends full updated text for an open buffer to gopls.
func (c *Client) DidChange(ctx context.Context, path string, version int, text string) error {
	clean, uri, err := cleanPathAndURI(path)
	if err != nil {
		return err
	}
	params := map[string]any{
		"textDocument":   lspVersionedTextDocumentIdentifier{URI: uri, Version: version},
		"contentChanges": []lspContentChange{{Text: text}},
	}
	_, err = c.notify(ctx, "textDocument/didChange", params, func() { c.setBuffer(clean, text) })
	return err
}

// DidClose notifies gopls that the unsaved buffer for path was closed.
func (c *Client) DidClose(ctx context.Context, path string) error {
	clean, uri, err := cleanPathAndURI(path)
	if err != nil {
		return err
	}
	_, err = c.notify(ctx, "textDocument/didClose", map[string]any{"textDocument": lspTextDocumentIdentifier{URI: uri}}, func() {
		c.mu.Lock()
		delete(c.openBuffers, clean)
		c.mu.Unlock()
	})
	return err
}

func (c *Client) setBuffer(clean, text string) {
	c.mu.Lock()
	c.openBuffers[clean] = text
	c.mu.Unlock()
}

// Definition queries textDocument/definition for pos and converts returned locations to byte offsets.
func (c *Client) Definition(ctx context.Context, pos Position) ([]Location, error) {
	return c.queryLocations(ctx, "textDocument/definition", pos, nil, false)
}

// References queries textDocument/references for pos and converts returned locations to byte offsets.
func (c *Client) References(ctx context.Context, pos Position, includeDeclaration bool) ([]Location, error) {
	return c.queryLocations(ctx, "textDocument/references", pos, map[string]any{"includeDeclaration": includeDeclaration}, false)
}

// Implementation queries textDocument/implementation for pos: an
// interface's concrete types, or a concrete type's interfaces. Their names
// are not the asked one, so a location's columns are converted when its
// range is one whole identifier, whichever (anyIdent).
func (c *Client) Implementation(ctx context.Context, pos Position) ([]Location, error) {
	return c.queryLocations(ctx, "textDocument/implementation", pos, nil, true)
}

func (c *Client) queryLocations(ctx context.Context, method string, pos Position, extraCtx map[string]any, anyName bool) ([]Location, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.checkAlive(""); err != nil {
		return nil, err
	}
	uri, lspPos, name, err := c.positionToLSP(pos)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"textDocument": lspTextDocumentIdentifier{URI: uri}, "position": lspPos}
	if extraCtx != nil {
		params["context"] = extraCtx
	}
	var raw json.RawMessage
	snap, err := c.call(ctx, method, params, &raw)
	if err != nil {
		return nil, err
	}
	lspLocs, err := parseLocations(raw)
	if err != nil {
		return nil, err
	}
	if anyName && name != "" {
		name = anyIdent
	}
	cache := make(map[string]diskText)
	out := make([]Location, 0, len(lspLocs))
	for _, loc := range lspLocs {
		if converted, ok := convertLocation(snap, cache, loc, name); ok {
			out = append(out, converted)
		}
	}
	return out, nil
}

// Shutdown performs LSP shutdown + exit, kills the process group if it exceeds the deadline,
// and waits for all background goroutines to exit. Shutdown is safe to call multiple times.
func (c *Client) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c.shutdownOnce.Do(func() { c.sErr = c.doShutdown(ctx) })
	return c.sErr
}

// Close shuts down the client using the configured ShutdownTimeout.
func (c *Client) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), c.shutdownTimeout)
	defer cancel()
	return c.Shutdown(ctx)
}

func (c *Client) doShutdown(ctx context.Context) error {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.shutdownTimeout)
		defer cancel()
	}
	c.mu.Lock()
	alreadyFailed := c.termErr != nil
	c.closing = true
	c.mu.Unlock()

	var shutdownErr error
	if !alreadyFailed {
		if _, err := c.call(ctx, "shutdown", nil, nil); err != nil {
			if !errors.Is(err, ErrClosed) {
				shutdownErr = fmt.Errorf("goplsclient: shutdown request: %w", err)
			}
		} else {
			_, _ = c.notify(ctx, "exit", nil, nil)
		}
		closePipe(&c.closeStdinOnce, c.stdin)
	}
	if c.procDone != nil {
		select {
		case <-c.procDone:
		case <-ctx.Done():
			c.killProcess()
			<-c.procDone
			if shutdownErr == nil {
				shutdownErr = fmt.Errorf("goplsclient: shutdown timed out, killed pid %d: %w", c.pid, ctx.Err())
			}
		}
	}
	c.fail(ErrClosed)
	closePipe(&c.closeStdoutOnce, c.stdout)
	closePipe(&c.closeStderrOnce, c.stderr)
	c.wg.Wait()
	return shutdownErr
}

// killProcess SIGKILLs gopls's process group while nobody has waited for gopls (its pid,
// the group's id, is still its own) and closes stdout, so waitLoop goes on to reap gopls.
func (c *Client) killProcess() {
	c.mu.Lock()
	if !c.waited && c.pid > 0 {
		_ = syscall.Kill(-c.pid, syscall.SIGKILL) // the group: a member holding stdin would keep a write blocked
	}
	c.mu.Unlock()
	closePipe(&c.closeStdoutOnce, c.stdout)
}

func (c *Client) call(ctx context.Context, method string, params, resultOut any) (*querySnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if err := c.checkAliveLocked(method); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	id := c.nextID
	c.nextID++
	ch := make(chan rpcResult, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	var snap *querySnapshot
	onSend := func() {
		c.mu.Lock()
		snap = &querySnapshot{openBuffers: maps.Clone(c.openBuffers)}
		c.mu.Unlock()
	}
	afterSend := func() {
		select {
		case c.pendingCh <- struct{}{}:
		default:
		}
	}

	sent, err := c.sendAndWait(ctx, rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}, onSend, afterSend)
	if err != nil {
		c.removePending(id)
		if sent && method != "shutdown" && errors.Is(err, ctx.Err()) {
			c.enqueueFire(rpcNotification{JSONRPC: "2.0", Method: "$/cancelRequest", Params: map[string]any{"id": id}}, false)
		}
		return nil, err
	}

	decode := func(res rpcResult) error {
		if res.rpcErr != nil {
			return res.rpcErr
		}
		if resultOut != nil && len(res.raw) > 0 && !bytes.Equal(bytes.TrimSpace(res.raw), []byte("null")) {
			if err := json.Unmarshal(res.raw, resultOut); err != nil {
				return fmt.Errorf("goplsclient: decode %s response: %w", method, err)
			}
		}
		return nil
	}

	select {
	case res := <-ch:
		return c.handBack(method, snap, decode(res))
	case <-c.done:
		select {
		case res := <-ch:
			return c.handBack(method, snap, decode(res))
		default:
			c.removePending(id)
			return nil, c.terminalErr()
		}
	case <-ctx.Done():
		c.removePending(id)
		if method != "shutdown" {
			c.enqueueFire(rpcNotification{JSONRPC: "2.0", Method: "$/cancelRequest", Params: map[string]any{"id": id}}, false)
		}
		return nil, ctx.Err()
	}
}

// handBack is the one place an answer leaves the client: one whose owner's
// service died meanwhile (Options.Alive) is dropped. shutdown's answer is
// the death's own business and passes.
func (c *Client) handBack(method string, snap *querySnapshot, err error) (*querySnapshot, error) {
	if c.alive != nil && method != "shutdown" {
		if dead := c.alive(); dead != nil {
			return nil, dead
		}
	}
	return snap, err
}

func (c *Client) notify(ctx context.Context, method string, params any, onSend func()) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := c.checkAlive(method); err != nil {
		return false, err
	}
	return c.sendAndWait(ctx, rpcNotification{JSONRPC: "2.0", Method: method, Params: params}, onSend, nil)
}

func (c *Client) sendAndWait(ctx context.Context, payload any, onSend, afterSend func()) (bool, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return false, fmt.Errorf("goplsclient: marshal payload: %w", err)
	}
	item := &writeItem{frame: encodeFrame(body), done: make(chan error, 1), onSend: onSend, afterSend: afterSend}

	select {
	case c.writeCh <- item:
	case <-c.done:
		return false, c.terminalErr()
	case <-ctx.Done():
		return false, ctx.Err()
	}

	select {
	case werr := <-item.done:
		if werr != nil {
			if terr := c.terminalErr(); terr != nil {
				return false, terr
			}
			return false, werr
		}
		return true, nil
	case <-c.done:
		return false, c.terminalErr()
	case <-ctx.Done():
		if item.state.CompareAndSwap(0, 2) {
			return false, ctx.Err()
		}
		return true, ctx.Err()
	}
}

func (c *Client) enqueueFire(payload any, waitDone bool) {
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	item := &writeItem{frame: encodeFrame(body)}
	if waitDone {
		select {
		case c.writeCh <- item:
		case <-c.done:
		}
		return
	}
	select {
	case c.writeCh <- item:
	default:
	}
}

func (c *Client) writeLoop() {
	for {
		select {
		case <-c.done:
			return
		case item := <-c.writeCh:
			select {
			case <-c.done:
				return
			default:
			}
			if !item.state.CompareAndSwap(0, 1) {
				continue
			}
			if item.onSend != nil {
				item.onSend()
			}
			var st atomic.Int32 // 1: the write returned; 2: the watchdog fired first
			fired := make(chan struct{})
			stall := time.AfterFunc(c.writeStall, func() {
				defer safego.Catch("goplsclient: the write watchdog", c.report)
				defer close(fired) // after Run's report, so Close waits for it
				safego.Run("goplsclient: the write watchdog", c.report, func() {
					if st.CompareAndSwap(0, 2) {
						c.stalled()
					}
				})
			})
			_, err := c.stdin.Write(item.frame)
			st.CompareAndSwap(0, 1) // a write that returned is never a stall, however late
			if !stall.Stop() {
				<-fired // the watchdog ran: writeLoop (in c.wg) outlives it, so Close waits for it
			}
			if err != nil {
				c.fail(c.ioFailureErr("write stdin", err))
				if item.done != nil {
					item.done <- c.terminalErr()
				}
				return
			}
			if item.afterSend != nil {
				item.afterSend()
			}
			if item.done != nil {
				item.done <- nil
			}
		}
	}
}

// WriteStall is the longest one write to gopls's stdin may take: past it
// gopls stopped reading and is killed as a crash is (DECISIONS, "Watchdog";
// wire.DefaultBudget's value, held equal by a test). Longest healthy write
// measured: 282 ms (kubernetes, ~16 MB, loaded Mac). A var only for tests.
var WriteStall = 30 * time.Second

// stalled kills gopls as a crash would, or closes a process-less transport.
func (c *Client) stalled() {
	if c.pid > 0 {
		c.killProcess()
	} else {
		closePipe(&c.closeStdinOnce, c.stdin)
		closePipe(&c.closeStdoutOnce, c.stdout)
	}
	display.Logf("gopls (pid %d): a write waited %v: gopls stopped reading; killed", c.pid, c.writeStall) // after: a blocked log never keeps gopls alive
}

func (c *Client) readLoop() {
	defer close(c.readDone)

	br := bufio.NewReaderSize(c.stdout, 64<<10)
	for {
		frame, err := readFrame(br)
		if err != nil {
			if c.cmd != nil {
				return // waitLoop reaps gopls and reports how it ended
			}
			if errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) {
				err = nil
			}
			c.fail(c.ioFailureErr("read stdout", err))
			return
		}
		var msg rpcIncoming
		if err := json.Unmarshal(frame, &msg); err != nil {
			continue
		}
		if msg.Method != "" {
			if !isNullOrEmptyID(msg.ID) {
				c.handleServerRequest(msg.ID, msg.Method, msg.Params)
			} else if msg.Method == "$/progress" {
				c.progress(msg.Params)
			}
			continue
		}
		if !isNullOrEmptyID(msg.ID) {
			id, err := strconv.ParseInt(string(bytes.TrimSpace(msg.ID)), 10, 64)
			if err != nil {
				continue
			}
			c.mu.Lock()
			ch, ok := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ok {
				ch <- rpcResult{raw: msg.Result, rpcErr: msg.Error}
			}
		}
	}
}

func (c *Client) handleServerRequest(id json.RawMessage, method string, params json.RawMessage) {
	idCopy := slices.Clone(id)
	switch method {
	case "workspace/configuration":
		var req struct {
			Items []json.RawMessage `json:"items"`
		}
		_ = json.Unmarshal(params, &req)
		c.enqueueFire(rpcResultResponse{JSONRPC: "2.0", ID: idCopy, Result: make([]any, len(req.Items))}, true)
	case "workspace/workspaceFolders":
		c.mu.Lock()
		folders := slices.Clone(c.folders)
		c.mu.Unlock()
		if folders == nil {
			folders = []lspWorkspaceFolder{}
		}
		c.enqueueFire(rpcResultResponse{JSONRPC: "2.0", ID: idCopy, Result: folders}, true)
	case "workspace/applyEdit":
		c.enqueueFire(rpcResultResponse{JSONRPC: "2.0", ID: idCopy, Result: map[string]any{"applied": false, "failureReason": "unsupported"}}, true)
	case "client/registerCapability", "client/unregisterCapability",
		"window/workDoneProgress/create", "window/showMessageRequest",
		"workspace/codeLens/refresh", "workspace/semanticTokens/refresh",
		"workspace/inlayHint/refresh", "workspace/diagnostic/refresh", "workspace/inlineValue/refresh":
		c.enqueueFire(rpcResultResponse{JSONRPC: "2.0", ID: idCopy, Result: nil}, true)
	default:
		c.enqueueFire(rpcErrorResponse{JSONRPC: "2.0", ID: idCopy, Error: &RPCError{Code: -32601, Message: "method not found: " + method}}, true)
	}
}

// Work is what gopls said it is doing ($/progress, from its begin until
// its end): What in editor speak ("loading packages"), Since its begin.
type Work struct {
	What  string
	Since time.Time
	token string
}

// Working is gopls's work in progress, or nil: the latest begun of those
// not yet ended (gopls sends one per workspace load: "Loading packages...").
// None once the client is done (gopls exited or Close): a load it never
// ended is not reported.
func (c *Client) Working() *Work {
	select {
	case <-c.done:
		return nil
	default:
	}
	return c.work.Load()
}

// progress keeps the latest $/progress begin until its own end (a report
// changes nothing: gopls sends none for loads).
func (c *Client) progress(params json.RawMessage) {
	var p struct {
		Token json.RawMessage `json:"token"`
		Value struct {
			Kind    string `json:"kind"`
			Title   string `json:"title"`
			Message string `json:"message"`
		} `json:"value"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	tok := string(p.Token)
	switch p.Value.Kind {
	case "begin":
		what := strings.ToLower(strings.TrimRight(strings.TrimSpace(cmp.Or(p.Value.Message, p.Value.Title)), ".…"))
		if r := []rune(what); len(r) > 40 {
			what = string(r[:40]) + "…"
		}
		what = display.SafeLine(what) // gopls's text, shown on the status line
		if what == "" {
			return // nothing to say: the caller's own words stand
		}
		c.work.Store(&Work{What: what, Since: time.Now(), token: tok})
	case "end":
		if w := c.work.Load(); w != nil && w.token == tok {
			c.work.CompareAndSwap(w, nil)
		}
	}
}

func (c *Client) stderrLoop() {
	defer close(c.stderrDone)
	buf := make([]byte, 4096)
	for {
		n, err := c.stderr.Read(buf)
		if n > 0 {
			c.stderrMu.Lock()
			c.stderrBuf = append(c.stderrBuf, buf[:n]...)
			if len(c.stderrBuf) > stderrBufferLimit {
				c.stderrBuf = slices.Clone(c.stderrBuf[len(c.stderrBuf)-stderrBufferLimit:])
			}
			c.stderrMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (c *Client) waitLoop() {
	// gopls's stdout has closed: it has exited or is going. Nobody has waited for it, so it is
	// at worst a zombie and its pid and process group id (Setpgid) are still its own. Kill the
	// group, then reap; this is the only Wait, and nothing signals the group after it.
	<-c.readDone
	c.mu.Lock()
	_ = syscall.Kill(-c.pid, syscall.SIGKILL)
	c.waited = true
	c.mu.Unlock()
	err := c.cmd.Wait()
	c.mu.Lock()
	c.waitErr = err
	c.mu.Unlock()
	if c.stderrDone != nil {
		select {
		case <-c.stderrDone:
		case <-time.After(waitDrainGrace):
			closePipe(&c.closeStderrOnce, c.stderr)
		}
	}
	close(c.procDone)
	c.fail(c.formatExitError())
}

func (c *Client) ioFailureErr(op string, cause error) error {
	if c.procDone != nil {
		select {
		case <-c.procDone:
			return c.formatExitError()
		case <-time.After(waitDrainGrace):
		}
	}
	c.mu.Lock()
	closing := c.closing
	c.mu.Unlock()
	if closing {
		return ErrClosed
	}
	if cause != nil {
		return fmt.Errorf("%w: %s: %v", ErrExited, op, cause)
	}
	return ErrExited
}

func (c *Client) formatExitError() error {
	c.mu.Lock()
	waitErr, closing := c.waitErr, c.closing
	c.mu.Unlock()
	if closing && waitErr == nil {
		return ErrClosed
	}
	c.stderrMu.Lock()
	tail := strings.TrimSpace(string(c.stderrBuf))
	c.stderrMu.Unlock()
	switch {
	case waitErr != nil && tail != "":
		return fmt.Errorf("%w: %v (stderr: %s)", ErrExited, waitErr, tail)
	case waitErr != nil:
		return fmt.Errorf("%w: %v", ErrExited, waitErr)
	case tail != "":
		return fmt.Errorf("%w (stderr: %s)", ErrExited, tail)
	default:
		return ErrExited
	}
}

func (c *Client) fail(err error) {
	if err == nil {
		err = ErrExited
	}
	c.mu.Lock()
	if c.termErr == nil {
		c.termErr = err
	}
	c.pending = make(map[int64]chan rpcResult)
	c.mu.Unlock()
	c.doneOnce.Do(func() { close(c.done) })
	closePipe(&c.closeStdinOnce, c.stdin)
}

func (c *Client) checkAlive(method string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checkAliveLocked(method)
}

func (c *Client) checkAliveLocked(method string) error {
	if c.termErr != nil {
		return c.termErr
	}
	if c.closing && method != "shutdown" && method != "exit" {
		return ErrClosed
	}
	return nil
}

func (c *Client) terminalErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.termErr
}

func (c *Client) removePending(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Client) pendingCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

// positionToLSP converts pos (UTF-8 bytes) to UTF-16 against the file's current text (open
// buffer, else disk) and returns the identifier under it, the name results are checked against.
func (c *Client) positionToLSP(pos Position) (string, lspPosition, string, error) {
	if pos.Line < 0 || pos.Col < 0 {
		return "", lspPosition{}, "", fmt.Errorf("goplsclient: negative position line=%d col=%d", pos.Line, pos.Col)
	}
	clean, uri, err := cleanPathAndURI(pos.Path)
	if err != nil {
		return "", lspPosition{}, "", err
	}
	c.mu.Lock()
	txt, ok := c.openBuffers[clean]
	c.mu.Unlock()
	if !ok {
		raw, err := diskguard.ReadFile(clean)
		if err != nil {
			return "", lspPosition{}, "", fmt.Errorf("goplsclient: read %q: %w", clean, err)
		}
		txt = string(raw)
	}
	line, ok := lineAt(txt, pos.Line)
	if !ok {
		return "", lspPosition{}, "", fmt.Errorf("goplsclient: line %d out of range for %q", pos.Line, clean)
	}
	return uri, lspPosition{Line: pos.Line, Character: byteOffsetToUTF16(line, pos.Col)}, identAt(line, pos.Col), nil
}

func languageID(path string) string {
	switch filepath.Base(path) {
	case "go.mod", "go.work", "go.sum":
		return filepath.Base(path)
	}
	switch filepath.Ext(path) {
	case ".tmpl", ".gotmpl":
		return "gotmpl"
	default:
		return "go"
	}
}

func closePipe(once *sync.Once, c io.Closer) {
	once.Do(func() {
		if c != nil {
			_ = c.Close()
		}
	})
}

func closeAll(closers ...io.Closer) {
	for _, c := range closers {
		if c != nil {
			_ = c.Close()
		}
	}
}
