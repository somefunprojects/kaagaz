package goplsclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

var (
	// ErrClosed is returned after Shutdown or Close has been called on the client.
	ErrClosed = errors.New("goplsclient: client closed")
	// ErrExited is returned when the underlying gopls process exits unexpectedly.
	ErrExited = errors.New("goplsclient: gopls process exited")
)

// RPCError represents a JSON-RPC 2.0 error response returned by gopls.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("goplsclient: rpc error %d: %s", e.Code, e.Message)
}

// Position identifies a location within a file using zero-based lines and UTF-8 byte columns.
type Position struct {
	Path string
	Line int
	Col  int
}

// Location identifies a source range using absolute file paths, zero-based lines, and UTF-8 byte columns.
// When ColumnsUnconverted is true, the target file could not be safely read or verified at the request
// snapshot (or a line exceeded EOF), so Col and EndCol hold the raw UTF-16 code units from gopls.
type Location struct {
	Path               string
	Line               int
	Col                int
	EndLine            int
	EndCol             int
	ColumnsUnconverted bool
}

// FileChangeType mirrors the LSP FileChangeType enumeration for workspace/didChangeWatchedFiles.
type FileChangeType int

const (
	FileCreated FileChangeType = 1
	FileChanged FileChangeType = 2
	FileDeleted FileChangeType = 3
)

// FileEvent describes a disk file change reported to gopls via DidChangeWatchedFiles.
type FileEvent struct {
	Path string
	Type FileChangeType
}

type rpcIncoming struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResultResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type rpcErrorResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   *RPCError       `json:"error"`
}

type lspPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

type lspLocation struct {
	URI     string   `json:"uri"`
	Range   lspRange `json:"range"`
	NoRange bool     `json:"-"` // the server sent no range: columns are unknown
}

type lspWorkspaceFolder struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

type lspTextDocumentIdentifier struct {
	URI string `json:"uri"`
}

type lspVersionedTextDocumentIdentifier struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
}

type lspTextDocumentItem struct {
	URI        string `json:"uri"`
	LanguageID string `json:"languageId"`
	Version    int    `json:"version"`
	Text       string `json:"text"`
}

type lspContentChange struct {
	Text string `json:"text"`
}

type rawLocationOrLink struct {
	URI                  string    `json:"uri"`
	Range                *lspRange `json:"range"`
	TargetURI            string    `json:"targetUri"`
	TargetRange          *lspRange `json:"targetRange"`
	TargetSelectionRange *lspRange `json:"targetSelectionRange"`
}

func (r rawLocationOrLink) toLSPLocation() (lspLocation, bool) {
	if r.TargetURI != "" {
		rng := r.TargetSelectionRange
		if rng == nil {
			rng = r.TargetRange
		}
		return newLSPLocation(r.TargetURI, rng), true
	}
	if r.URI != "" {
		return newLSPLocation(r.URI, r.Range), true
	}
	return lspLocation{}, false
}

func newLSPLocation(uri string, rng *lspRange) lspLocation {
	if rng == nil {
		return lspLocation{URI: uri, NoRange: true}
	}
	return lspLocation{URI: uri, Range: *rng}
}

func parseLocations(raw json.RawMessage) ([]lspLocation, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}

	switch trimmed[0] {
	case '{':
		var item rawLocationOrLink
		if err := json.Unmarshal(trimmed, &item); err != nil {
			return nil, fmt.Errorf("goplsclient: decode location: %w", err)
		}
		loc, ok := item.toLSPLocation()
		if !ok {
			return nil, nil
		}
		return []lspLocation{loc}, nil
	case '[':
		var items []rawLocationOrLink
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("goplsclient: decode location list: %w", err)
		}
		out := make([]lspLocation, 0, len(items))
		for _, item := range items {
			if loc, ok := item.toLSPLocation(); ok {
				out = append(out, loc)
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("goplsclient: unexpected location payload %s", string(trimmed))
	}
}

func isNullOrEmptyID(id json.RawMessage) bool {
	trimmed := bytes.TrimSpace(id)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}
