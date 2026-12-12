package goplsclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// TextEdit is one UTF-8 byte-offset replacement in a file returned by textDocument/rename.
// Start and End are byte offsets into the file's text as seen by gopls
// (the open buffer snapshot when FromOpen is true, else disk bytes matching DiskHash).
type TextEdit struct {
	Start   int
	End     int
	NewText string
}

// FileEdit is the set of edits to apply to one file from textDocument/rename.
type FileEdit struct {
	Path     string   // absolute file path
	FromOpen bool     // true when converted against snap.openBuffers[Path]
	DiskHash [32]byte // sha256 of disk bytes used for conversion when !FromOpen
	Edits    []TextEdit
}

type lspTextEdit struct {
	Range   *lspRange `json:"range"`
	NewText string    `json:"newText"`
}

type lspWorkspaceEdit struct {
	Changes         map[string][]lspTextEdit `json:"changes"`
	DocumentChanges []json.RawMessage        `json:"documentChanges"`
}

type lspDocumentChangeEntry struct {
	Kind         string `json:"kind"`
	TextDocument *struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Edits []lspTextEdit `json:"edits"`
}

type rawFileEdits struct {
	uri   string
	edits []lspTextEdit
}

// Rename queries textDocument/rename for pos with newName and converts all
// returned WorkspaceEdit UTF-16 ranges to UTF-8 byte offsets against the open
// buffer snapshot (FromOpen: true) or the current disk bytes (FromOpen: false,
// with DiskHash recorded). Refuses resource operations (create/rename/delete),
// unreadable files, and any out-of-bounds or overlapping ranges.
func (c *Client) Rename(ctx context.Context, pos Position, newName string) ([]FileEdit, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if newName == "" {
		return nil, errors.New("goplsclient: rename newName must not be empty")
	}
	if err := c.checkAlive(""); err != nil {
		return nil, err
	}
	uri, lspPos, _, err := c.positionToLSP(pos)
	if err != nil {
		return nil, err
	}
	params := map[string]any{
		"textDocument": lspTextDocumentIdentifier{URI: uri},
		"position":     lspPos,
		"newName":      newName,
	}
	var raw json.RawMessage
	snap, err := c.call(ctx, "textDocument/rename", params, &raw)
	if err != nil {
		return nil, err
	}
	rawFiles, err := parseWorkspaceEdit(raw)
	if err != nil {
		return nil, err
	}
	if len(rawFiles) == 0 {
		return nil, nil
	}

	// Normalize URIs to cleaned absolute paths and merge edits across alias URIs
	// (e.g. file:///dir/a.go and file://localhost/dir/a.go) before conversion and
	// overlap detection.
	type mergedFile struct {
		absPath string
		edits   []lspTextEdit
	}
	byPath := make(map[string]int, len(rawFiles))
	merged := make([]mergedFile, 0, len(rawFiles))
	for _, rf := range rawFiles {
		absPath, err := URIToPath(rf.uri)
		if err != nil {
			return nil, fmt.Errorf("goplsclient: rename edit uri %q: %w", rf.uri, err)
		}
		absPath = filepath.Clean(absPath)
		if len(rf.edits) == 0 {
			continue
		}
		if idx, ok := byPath[absPath]; ok {
			merged[idx].edits = append(merged[idx].edits, rf.edits...)
		} else {
			byPath[absPath] = len(merged)
			merged = append(merged, mergedFile{
				absPath: absPath,
				edits:   append([]lspTextEdit(nil), rf.edits...),
			})
		}
	}

	out := make([]FileEdit, 0, len(merged))
	for _, mf := range merged {
		absPath := mf.absPath
		txt, fromOpen := snap.openBuffers[absPath]
		var diskHash [32]byte
		if !fromOpen {
			b, err := diskguard.ReadFile(absPath)
			if err != nil {
				return nil, fmt.Errorf("goplsclient: rename read %s: %w", absPath, err)
			}
			diskHash = sha256.Sum256(b)
			txt = string(b)
		}
		converted, err := convertRenameEdits(absPath, txt, mf.edits)
		if err != nil {
			return nil, err
		}
		out = append(out, FileEdit{
			Path:     absPath,
			FromOpen: fromOpen,
			DiskHash: diskHash,
			Edits:    converted,
		})
	}
	slices.SortFunc(out, func(a, b FileEdit) int {
		return strings.Compare(a.Path, b.Path)
	})
	return out, nil
}

func parseWorkspaceEdit(raw json.RawMessage) ([]rawFileEdits, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var we lspWorkspaceEdit
	if err := json.Unmarshal(trimmed, &we); err != nil {
		return nil, fmt.Errorf("goplsclient: decode workspace edit: %w", err)
	}
	if len(we.DocumentChanges) > 0 {
		byURI := make(map[string]int, len(we.DocumentChanges))
		var out []rawFileEdits
		for _, item := range we.DocumentChanges {
			var entry lspDocumentChangeEntry
			if err := json.Unmarshal(item, &entry); err != nil {
				return nil, fmt.Errorf("goplsclient: decode documentChange: %w", err)
			}
			if entry.Kind != "" {
				return nil, fmt.Errorf("goplsclient: rename includes unsupported file operation %q", entry.Kind)
			}
			if entry.TextDocument == nil || entry.TextDocument.URI == "" {
				return nil, errors.New("goplsclient: documentChange missing textDocument.uri")
			}
			if idx, ok := byURI[entry.TextDocument.URI]; ok {
				out[idx].edits = append(out[idx].edits, entry.Edits...)
			} else {
				byURI[entry.TextDocument.URI] = len(out)
				out = append(out, rawFileEdits{
					uri:   entry.TextDocument.URI,
					edits: append([]lspTextEdit(nil), entry.Edits...),
				})
			}
		}
		return out, nil
	}
	if len(we.Changes) == 0 {
		return nil, nil
	}
	uris := make([]string, 0, len(we.Changes))
	for u := range we.Changes {
		uris = append(uris, u)
	}
	slices.Sort(uris)
	out := make([]rawFileEdits, 0, len(uris))
	for _, u := range uris {
		out = append(out, rawFileEdits{uri: u, edits: we.Changes[u]})
	}
	return out, nil
}

type lineBounds struct {
	start int
	end   int // exclusive, excluding trailing '\n' and '\r'
}

func indexLines(txt string) []lineBounds {
	var lines []lineBounds
	start := 0
	for {
		idx := strings.IndexByte(txt[start:], '\n')
		if idx < 0 {
			end := len(txt)
			if end > start && txt[end-1] == '\r' {
				end--
			}
			lines = append(lines, lineBounds{start: start, end: end})
			return lines
		}
		end := start + idx
		if end > start && txt[end-1] == '\r' {
			end--
		}
		lines = append(lines, lineBounds{start: start, end: end})
		start += idx + 1
	}
}

func strictUTF16ToByteOffset(txt string, lines []lineBounds, pos lspPosition) (int, error) {
	if pos.Line < 0 || pos.Line >= len(lines) {
		return 0, fmt.Errorf("line %d out of range [0,%d)", pos.Line, len(lines))
	}
	if pos.Character < 0 {
		return 0, fmt.Errorf("negative column %d", pos.Character)
	}
	lb := lines[pos.Line]
	line := txt[lb.start:lb.end]
	i := 0
	u16 := 0
	for i < len(line) && u16 < pos.Character {
		r, size := utf8.DecodeRuneInString(line[i:])
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if u16+w > pos.Character {
			return 0, fmt.Errorf("column %d splits UTF-16 surrogate pair on line %d", pos.Character, pos.Line)
		}
		u16 += w
		i += size
	}
	if u16 != pos.Character {
		return 0, fmt.Errorf("column %d out of range on line %d (max %d)", pos.Character, pos.Line, u16)
	}
	return lb.start + i, nil
}

func convertRenameEdits(absPath, txt string, edits []lspTextEdit) ([]TextEdit, error) {
	lines := indexLines(txt)
	out := make([]TextEdit, 0, len(edits))
	for _, te := range edits {
		if te.Range == nil {
			return nil, fmt.Errorf("goplsclient: rename edit in %s missing range", absPath)
		}
		startOff, err := strictUTF16ToByteOffset(txt, lines, te.Range.Start)
		if err != nil {
			return nil, fmt.Errorf("goplsclient: rename start in %s: %w", absPath, err)
		}
		endOff, err := strictUTF16ToByteOffset(txt, lines, te.Range.End)
		if err != nil {
			return nil, fmt.Errorf("goplsclient: rename end in %s: %w", absPath, err)
		}
		if startOff > endOff {
			return nil, fmt.Errorf("goplsclient: rename inverted range [%d,%d) in %s", startOff, endOff, absPath)
		}
		out = append(out, TextEdit{
			Start:   startOff,
			End:     endOff,
			NewText: te.NewText,
		})
	}
	slices.SortFunc(out, func(a, b TextEdit) int {
		if a.Start != b.Start {
			return a.Start - b.Start
		}
		return a.End - b.End
	})
	for i := 1; i < len(out); i++ {
		if out[i-1].End > out[i].Start {
			return nil, fmt.Errorf("goplsclient: overlapping rename edits in %s", absPath)
		}
	}
	return out, nil
}
