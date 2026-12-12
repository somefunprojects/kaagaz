package goplsclient

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startRenameMock(t *testing.T, onRename func(params json.RawMessage) (any, *RPCError)) *Client {
	t.Helper()
	return startMockPipeClient(t, nil, func(br *bufio.Reader, w io.Writer) {
		for {
			frame, err := readFrame(br)
			if err != nil {
				return
			}
			var msg mockServerMsg
			if err := json.Unmarshal(frame, &msg); err != nil {
				continue
			}
			switch msg.Method {
			case "initialize":
				_ = writeMockFrame(w, rpcResultResponse{JSONRPC: "2.0", ID: msg.ID, Result: map[string]any{"capabilities": map[string]any{}}})
			case "textDocument/rename":
				res, rpcErr := onRename(msg.Params)
				if rpcErr != nil {
					_ = writeMockFrame(w, rpcErrorResponse{JSONRPC: "2.0", ID: msg.ID, Error: rpcErr})
				} else {
					_ = writeMockFrame(w, rpcResultResponse{JSONRPC: "2.0", ID: msg.ID, Result: res})
				}
			case "shutdown":
				_ = writeMockFrame(w, rpcResultResponse{JSONRPC: "2.0", ID: msg.ID, Result: nil})
			case "exit":
				return
			}
		}
	})
}

func TestRenameChangesAndUTF16OpenAndDisk(t *testing.T) {
	dir := evalTempDir(t)
	openFile := filepath.Join(dir, "open.go")
	diskFile := filepath.Join(dir, "disk.go")
	openSrc := "package p\n\n/* café 😀 */ func Old() {}\n"
	diskSrc := "package p\n\n/* 日本語 😀 */ func Use() { Old() }\n"
	if err := os.WriteFile(openFile, []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(diskFile, []byte(diskSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	openLine, _ := lineAt(openSrc, 2)
	openStartByte := strings.Index(openLine, "Old")
	openStartU16 := byteOffsetToUTF16(openLine, openStartByte)
	openEndU16 := byteOffsetToUTF16(openLine, openStartByte+len("Old"))

	diskLine, _ := lineAt(diskSrc, 2)
	diskStartByte := strings.Index(diskLine, "Old")
	diskStartU16 := byteOffsetToUTF16(diskLine, diskStartByte)
	diskEndU16 := byteOffsetToUTF16(diskLine, diskStartByte+len("Old"))

	openURI, _ := PathToURI(openFile)
	diskURI, _ := PathToURI(diskFile)

	var gotNewName string
	c := startRenameMock(t, func(params json.RawMessage) (any, *RPCError) {
		var p struct {
			NewName string `json:"newName"`
		}
		_ = json.Unmarshal(params, &p)
		gotNewName = p.NewName
		return map[string]any{
			"changes": map[string]any{
				openURI: []map[string]any{{
					"range":   map[string]any{"start": map[string]any{"line": 2, "character": openStartU16}, "end": map[string]any{"line": 2, "character": openEndU16}},
					"newText": "New",
				}},
				diskURI: []map[string]any{{
					"range":   map[string]any{"start": map[string]any{"line": 2, "character": diskStartU16}, "end": map[string]any{"line": 2, "character": diskEndU16}},
					"newText": "New",
				}},
			},
		}, nil
	})
	defer func() { _ = c.Close() }()

	ctx := context.Background()
	if err := c.DidOpen(ctx, openFile, 1, openSrc); err != nil {
		t.Fatal(err)
	}
	edits, err := c.Rename(ctx, Position{Path: openFile, Line: 2, Col: openStartByte}, "New")
	if err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if gotNewName != "New" {
		t.Fatalf("newName = %q, want New", gotNewName)
	}
	if len(edits) != 2 {
		t.Fatalf("len(edits) = %d, want 2", len(edits))
	}
	byPath := map[string]FileEdit{}
	for _, fe := range edits {
		byPath[fe.Path] = fe
	}
	oe := byPath[openFile]
	if !oe.FromOpen || oe.DiskHash != ([32]byte{}) {
		t.Fatalf("open file edit metadata = %+v", oe)
	}
	if len(oe.Edits) != 1 || openSrc[oe.Edits[0].Start:oe.Edits[0].End] != "Old" || oe.Edits[0].NewText != "New" {
		t.Fatalf("open file edit = %+v (slice=%q)", oe.Edits, openSrc[oe.Edits[0].Start:oe.Edits[0].End])
	}
	de := byPath[diskFile]
	wantHash := sha256.Sum256([]byte(diskSrc))
	if de.FromOpen || de.DiskHash != wantHash {
		t.Fatalf("disk file edit metadata = %+v, want hash %x", de, wantHash)
	}
	if len(de.Edits) != 1 || diskSrc[de.Edits[0].Start:de.Edits[0].End] != "Old" || de.Edits[0].NewText != "New" {
		t.Fatalf("disk file edit = %+v", de.Edits)
	}
}

func TestRenameDocumentChangesAndMerge(t *testing.T) {
	dir := evalTempDir(t)
	f := filepath.Join(dir, "a.go")
	src := "package p\nvar X = 1\nvar Y = X + X\n"
	if err := os.WriteFile(f, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	uri, _ := PathToURI(f)

	c := startRenameMock(t, func(json.RawMessage) (any, *RPCError) {
		return map[string]any{
			"documentChanges": []any{
				map[string]any{
					"textDocument": map[string]any{"uri": uri, "version": 1},
					"edits": []any{
						map[string]any{"range": map[string]any{"start": map[string]any{"line": 1, "character": 4}, "end": map[string]any{"line": 1, "character": 5}}, "newText": "Z"},
					},
				},
				map[string]any{
					"textDocument": map[string]any{"uri": uri, "version": 1},
					"edits": []any{
						map[string]any{"range": map[string]any{"start": map[string]any{"line": 2, "character": 8}, "end": map[string]any{"line": 2, "character": 9}}, "newText": "Z"},
						map[string]any{"range": map[string]any{"start": map[string]any{"line": 2, "character": 12}, "end": map[string]any{"line": 2, "character": 13}}, "newText": "Z"},
					},
				},
			},
		}, nil
	})
	defer func() { _ = c.Close() }()

	edits, err := c.Rename(context.Background(), Position{Path: f, Line: 1, Col: 4}, "Z")
	if err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if len(edits) != 1 || len(edits[0].Edits) != 3 {
		t.Fatalf("edits = %+v", edits)
	}
	for _, e := range edits[0].Edits {
		if src[e.Start:e.End] != "X" || e.NewText != "Z" {
			t.Errorf("bad edit %+v (slice=%q)", e, src[e.Start:e.End])
		}
	}
}

func TestRenameRefusesResourceOperations(t *testing.T) {
	dir := evalTempDir(t)
	f := filepath.Join(dir, "a.go")
	if err := os.WriteFile(f, []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	uri, _ := PathToURI(f)

	for _, kind := range []string{"rename", "create", "delete"} {
		t.Run(kind, func(t *testing.T) {
			c := startRenameMock(t, func(json.RawMessage) (any, *RPCError) {
				return map[string]any{
					"documentChanges": []any{
						map[string]any{"kind": kind, "oldUri": uri, "newUri": uri + ".new", "uri": uri},
					},
				}, nil
			})
			defer func() { _ = c.Close() }()

			_, err := c.Rename(context.Background(), Position{Path: f, Line: 0, Col: 8}, "q")
			if err == nil || !strings.Contains(err.Error(), "unsupported file operation") {
				t.Fatalf("kind=%s: err = %v, want unsupported file operation", kind, err)
			}
		})
	}
}

func TestRenameRefusesOutOfRangeAndSurrogateAndOverlap(t *testing.T) {
	dir := evalTempDir(t)
	f := filepath.Join(dir, "a.go")
	src := "package p\n// 😀\n"
	if err := os.WriteFile(f, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	uri, _ := PathToURI(f)

	cases := []struct {
		name  string
		edits []any
		want  string
	}{
		{
			name:  "line_out_of_range",
			edits: []any{map[string]any{"range": map[string]any{"start": map[string]any{"line": 99, "character": 0}, "end": map[string]any{"line": 99, "character": 1}}, "newText": "X"}},
			want:  "out of range",
		},
		{
			name:  "col_out_of_range",
			edits: []any{map[string]any{"range": map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 0, "character": 99}}, "newText": "X"}},
			want:  "out of range",
		},
		{
			name:  "mid_surrogate",
			edits: []any{map[string]any{"range": map[string]any{"start": map[string]any{"line": 1, "character": 4}, "end": map[string]any{"line": 1, "character": 5}}, "newText": "X"}},
			want:  "surrogate",
		},
		{
			name: "overlapping",
			edits: []any{
				map[string]any{"range": map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 0, "character": 5}}, "newText": "X"},
				map[string]any{"range": map[string]any{"start": map[string]any{"line": 0, "character": 3}, "end": map[string]any{"line": 0, "character": 7}}, "newText": "Y"},
			},
			want: "overlapping",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := startRenameMock(t, func(json.RawMessage) (any, *RPCError) {
				return map[string]any{"changes": map[string]any{uri: tc.edits}}, nil
			})
			defer func() { _ = c.Close() }()

			_, err := c.Rename(context.Background(), Position{Path: f, Line: 0, Col: 0}, "X")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestRenameRPCErrorAndClosedClient(t *testing.T) {
	dir := evalTempDir(t)
	f := filepath.Join(dir, "a.go")
	if err := os.WriteFile(f, []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := startRenameMock(t, func(json.RawMessage) (any, *RPCError) {
		return nil, &RPCError{Code: -32602, Message: "cannot rename builtin"}
	})
	_, err := c.Rename(context.Background(), Position{Path: f, Line: 0, Col: 0}, "X")
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || !strings.Contains(rpcErr.Message, "cannot rename builtin") {
		t.Fatalf("err = %v, want RPCError", err)
	}

	_ = c.Close()
	_, err = c.Rename(context.Background(), Position{Path: f, Line: 0, Col: 0}, "X")
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("closed client err = %v, want ErrClosed", err)
	}
}

func TestRealGoplsRename(t *testing.T) {
	if testing.Short() {
		t.Skip("real gopls: not in -short")
	}
	fx := createFixtureModule(t)
	c, _ := startRealGopls(t, fx.root)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	col := mustLineCol(t, fx.srcA, 2, "Greet")
	edits, err := c.Rename(ctx, Position{Path: fx.fileA, Line: 2, Col: col}, "Welcome")
	if err != nil {
		t.Fatalf("real gopls Rename: %v", err)
	}
	if len(edits) != 2 {
		t.Fatalf("expected edits in 2 files, got %d: %+v", len(edits), edits)
	}
	for _, fe := range edits {
		if fe.FromOpen {
			t.Errorf("expected FromOpen=false for %s", fe.Path)
		}
		if fe.DiskHash == ([32]byte{}) {
			t.Errorf("missing DiskHash for %s", fe.Path)
		}
		if len(fe.Edits) != 1 || fe.Edits[0].NewText != "Welcome" {
			t.Errorf("unexpected edits for %s: %+v", fe.Path, fe.Edits)
		}
	}
}
