package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// Files is a file system a Client may offer its agent (ACP fs/read_text_file
// and fs/write_text_file; Options.Files). Without it the agent is offered
// none (promise 7).
//
// R39 (2): a write that comes through us and is built on a stale revision
// is refused with "stale, re-read", never merged. The Client remembers, per
// path, the revision the agent last read or wrote; a write is conditional
// on it.
type Files interface {
	// ReadTextFile returns the file's text and its revision (a hash of its
	// bytes; what WriteTextFile is conditional on).
	ReadTextFile(ctx context.Context, path string) (text string, rev [32]byte, err error)
	// WriteTextFile writes text if the file is still at revision base, and
	// returns the new revision. known is false when the agent never read
	// the file: then there is no revision to be stale against. A file that
	// is not at base any more is ErrStale, and nothing is written.
	WriteTextFile(ctx context.Context, path, text string, base [32]byte, known bool) (rev [32]byte, err error)
}

// ErrStale is a write built on a revision the file no longer has.
var ErrStale = errors.New("stale, re-read")

// Methods, agent to client, served only with Options.Files.
const (
	methodReadTextFile  = "fs/read_text_file"
	methodWriteTextFile = "fs/write_text_file"
)

// codeStale is the JSON-RPC error code of a stale write (an
// implementation-defined server error).
const codeStale = -32001

type readTextFileRequest struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Line      int    `json:"line,omitempty"`  // 1-based first line
	Limit     int    `json:"limit,omitempty"` // lines
}

type readTextFileResponse struct {
	Content string `json:"content"`
}

type writeTextFileRequest struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Content   string `json:"content"`
}

// serveFile answers fs/read_text_file and fs/write_text_file, off the
// reading goroutine (the file system may be slow).
func (c *Client) serveFile(id json.RawMessage, method string, params json.RawMessage) {
	ctx := context.Background()
	fail := func(code int, msg string) { c.conn.respond(id, nil, &rpcError{Code: code, Message: msg}) }
	switch method {
	case methodReadTextFile:
		var req readTextFileRequest
		if json.Unmarshal(params, &req) != nil || req.Path == "" {
			fail(codeInvalidParams, "fs/read_text_file: no path")
			return
		}
		text, rev, err := c.opts.Files.ReadTextFile(ctx, req.Path)
		if err != nil {
			fail(codeInternal, "fs/read_text_file: "+err.Error())
			return
		}
		c.mu.Lock()
		c.revs[req.Path] = rev
		c.mu.Unlock()
		c.conn.respond(id, readTextFileResponse{Content: lines(text, req.Line, req.Limit)}, nil)
	case methodWriteTextFile:
		var req writeTextFileRequest
		if json.Unmarshal(params, &req) != nil || req.Path == "" {
			fail(codeInvalidParams, "fs/write_text_file: no path")
			return
		}
		c.mu.Lock()
		base, known := c.revs[req.Path]
		c.mu.Unlock()
		rev, err := c.opts.Files.WriteTextFile(ctx, req.Path, req.Content, base, known)
		switch {
		case errors.Is(err, ErrStale):
			fail(codeStale, "stale, re-read: "+req.Path+" changed since you last read it; nothing was written. Read it again and write again.")
			return
		case err != nil:
			fail(codeInternal, "fs/write_text_file: "+err.Error())
			return
		}
		c.mu.Lock()
		c.revs[req.Path] = rev
		c.mu.Unlock()
		c.conn.respond(id, struct{}{}, nil)
	}
}

// lines returns limit lines of text from line (1-based); zero means from
// the start, or to the end.
func lines(text string, line, limit int) string {
	if line <= 1 && limit <= 0 {
		return text
	}
	ls := strings.SplitAfter(text, "\n")
	from := max(line-1, 0)
	if from > len(ls) {
		from = len(ls)
	}
	to := len(ls)
	if limit > 0 && from+limit < to {
		to = from + limit
	}
	return strings.Join(ls[from:to], "")
}
