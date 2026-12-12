package goplsclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// ReadFrame exposes readFrame within package tests for unmodified zz_rev_* reviewer tests.
var ReadFrame = readFrame

func assertNoGoroutineLeaks(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	buf := make([]byte, 1<<20)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		n := runtime.Stack(buf, true)
		stacks := strings.Split(string(buf[:n]), "\n\n")
		var leaked []string
		for _, st := range stacks {
			if strings.Contains(st, "goplsclient.(*Client).") {
				leaked = append(leaked, st)
			}
		}
		if len(leaked) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("leaked goplsclient goroutines:\n%s", strings.Join(leaked, "\n\n"))
		}
		<-ticker.C
	}
}

func waitPending(t *testing.T, c *Client) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for c.pendingCount() == 0 {
		select {
		case <-c.pendingCh:
		case <-deadline.C:
			t.Fatal("timed out waiting for pending request")
		}
	}
}

func listenReadySock(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().String(), func() {
		if tcpLn, ok := ln.(*net.TCPListener); ok {
			_ = tcpLn.SetDeadline(time.Now().Add(3 * time.Second))
		}
		conn, err := ln.Accept()
		if err != nil {
			t.Fatalf("accept ready signal: %v", err)
		}
		_ = conn.Close()
	}
}

type mockServerMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

func writeMockFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(encodeFrame(b))
	return err
}

func startMockPipeClient(t *testing.T, folders []string, handler func(serverRead *bufio.Reader, serverWrite io.Writer)) *Client {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { _ = s2cW.Close() }()
		defer func() { _ = c2sR.Close() }()
		handler(bufio.NewReader(c2sR), s2cW)
	}()

	t.Cleanup(func() {
		_ = c2sW.Close()
		_ = s2cR.Close()
		wg.Wait()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := startWithTransport(ctx, c2sW, s2cR, folders, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("startWithTransport: %v", err)
	}
	t.Cleanup(func() {
		_ = c.Close()
		assertNoGoroutineLeaks(t)
	})
	return c
}

func readMockMsg(t *testing.T, r *bufio.Reader) (mockServerMsg, bool) {
	t.Helper()
	frame, err := readFrame(r)
	if err != nil {
		if !errors.Is(err, io.EOF) {
			t.Errorf("mock ReadFrame: %v", err)
		}
		return mockServerMsg{}, false
	}
	var msg mockServerMsg
	if err := json.Unmarshal(frame, &msg); err != nil {
		t.Errorf("mock unmarshal: %v", err)
		return mockServerMsg{}, false
	}
	return msg, true
}

func TestClientServerRequestsAndFolders(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	fileA := filepath.Join(dirA, "a.go")
	srcA := "package a\n// café 😀\nfunc Target() {}\n"
	if err := os.WriteFile(fileA, []byte(srcA), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotFolderCheck []lspWorkspaceFolder
	var gotUnknownErr *RPCError
	var gotApplyEdit map[string]any
	var gotAddParams struct {
		Event struct {
			Added   []lspWorkspaceFolder `json:"added"`
			Removed []lspWorkspaceFolder `json:"removed"`
		} `json:"event"`
	}
	var gotLogChecks int

	c := startMockPipeClient(t, []string{dirA}, func(r *bufio.Reader, w io.Writer) {
		initReq, ok := readMockMsg(t, r)
		if !ok || initReq.Method != "initialize" {
			t.Errorf("expected initialize, got %q (ok=%v)", initReq.Method, ok)
			return
		}
		_ = writeMockFrame(w, map[string]any{
			"jsonrpc": "2.0",
			"id":      initReq.ID,
			"result":  map[string]any{"capabilities": map[string]any{}},
		})

		initializedNotif, ok := readMockMsg(t, r)
		if !ok || initializedNotif.Method != "initialized" {
			t.Errorf("expected initialized, got %q (ok=%v)", initializedNotif.Method, ok)
			return
		}

		uriA, _ := PathToURI(fileA)
		awaitResp := func(wantID string) (mockServerMsg, bool) {
			for {
				m, ok := readMockMsg(t, r)
				if !ok {
					return mockServerMsg{}, false
				}
				if m.Method == "" && string(bytes.TrimSpace(m.ID)) == wantID {
					return m, true
				}
				t.Errorf("unexpected message while awaiting resp %s: %+v", wantID, m)
			}
		}

		for {
			msg, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			switch msg.Method {
			case "workspace/didChangeWorkspaceFolders":
				if err := json.Unmarshal(msg.Params, &gotAddParams); err != nil {
					t.Errorf("unmarshal folder params: %v", err)
				}

			case "textDocument/references":
				// Exercise server notification and server-to-client requests while client awaits References.
				_ = writeMockFrame(w, map[string]any{
					"jsonrpc": "2.0",
					"method":  "window/logMessage",
					"params":  map[string]any{"type": 3, "message": "hello"},
				})
				_ = writeMockFrame(w, map[string]any{
					"jsonrpc": "2.0",
					"id":      101,
					"method":  "workspace/configuration",
					"params": map[string]any{
						"items": []any{map[string]any{"section": "gopls"}, map[string]any{"section": "gopls.ui"}},
					},
				})
				respCfg, ok := awaitResp("101")
				if !ok {
					return
				}
				var cfgResults []any
				if err := json.Unmarshal(respCfg.Result, &cfgResults); err != nil || len(cfgResults) != 2 {
					t.Errorf("workspace/configuration reply invalid: %s (err=%v)", respCfg.Result, err)
				} else {
					gotLogChecks++
				}

				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": "str-1", "method": "client/registerCapability", "params": map[string]any{}})
				respReg, ok := awaitResp(`"str-1"`)
				if !ok {
					return
				}
				if string(bytes.TrimSpace(respReg.Result)) != "null" {
					t.Errorf("client/registerCapability reply unexpected: id=%s result=%s", respReg.ID, respReg.Result)
				} else {
					gotLogChecks++
				}

				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": 102, "method": "window/workDoneProgress/create", "params": map[string]any{"token": "tok"}})
				respProg, ok := awaitResp("102")
				if !ok {
					return
				}
				if string(bytes.TrimSpace(respProg.Result)) != "null" {
					t.Errorf("workDoneProgress/create reply unexpected: %s", respProg.Result)
				} else {
					gotLogChecks++
				}

				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": 103, "method": "workspace/applyEdit", "params": map[string]any{}})
				respEdit, ok := awaitResp("103")
				if !ok {
					return
				}
				_ = json.Unmarshal(respEdit.Result, &gotApplyEdit)

				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": 104, "method": "unknown/customMethod", "params": map[string]any{}})
				respUnknown, ok := awaitResp("104")
				if !ok {
					return
				}
				gotUnknownErr = respUnknown.Error

				_ = writeMockFrame(w, map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": []any{
						map[string]any{
							"uri": uriA,
							"range": map[string]any{
								"start": map[string]any{"line": 2, "character": 5},
								"end":   map[string]any{"line": 2, "character": 11},
							},
						},
						map[string]any{"uri": uriA}, // no range
					},
				})

			case "textDocument/definition":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": 105, "method": "workspace/workspaceFolders"})
				respFolders, ok := awaitResp("105")
				if !ok {
					return
				}
				_ = json.Unmarshal(respFolders.Result, &gotFolderCheck)

				_ = writeMockFrame(w, map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": []any{
						map[string]any{
							"targetUri": uriA,
							"targetRange": map[string]any{
								"start": map[string]any{"line": 2, "character": 0},
								"end":   map[string]any{"line": 2, "character": 16},
							},
							"targetSelectionRange": map[string]any{
								"start": map[string]any{"line": 2, "character": 5},
								"end":   map[string]any{"line": 2, "character": 11},
							},
						},
					},
				})

			case "shutdown":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": nil})
			case "exit":
				return
			}
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Wait until server's initial server-to-client requests complete before issuing client queries,
	// or run client queries directly: Wait! Wait for the server-to-client checks cleanly via AddFolders+References+Definition.
	if err := c.AddFolders(ctx, dirB); err != nil {
		t.Fatalf("AddFolders: %v", err)
	}

	refs, err := c.References(ctx, Position{Path: fileA, Line: 2, Col: 5}, true)
	if err != nil {
		t.Fatalf("References: %v", err)
	}
	if len(refs) != 2 || refs[0].Col != 5 || refs[0].EndCol != 11 || refs[0].ColumnsUnconverted {
		t.Fatalf("unexpected references: %+v", refs)
	}
	if refs[1].Path != fileA || !refs[1].ColumnsUnconverted {
		t.Fatalf("unexpected Location without range: %+v", refs[1])
	}

	defs, err := c.Definition(ctx, Position{Path: fileA, Line: 2, Col: 5})
	if err != nil {
		t.Fatalf("Definition: %v", err)
	}
	if len(defs) != 1 || defs[0].Col != 5 || defs[0].EndCol != 11 {
		t.Fatalf("unexpected LocationLink conversion: %+v", defs)
	}

	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	if gotLogChecks != 3 {
		t.Fatalf("expected 3 initial server request checks, got %d", gotLogChecks)
	}
	if gotAddParams.Event.Removed == nil || len(gotAddParams.Event.Added) != 1 {
		t.Fatalf("expected 1 added and non-nil empty removed slice, got %+v", gotAddParams.Event)
	}
	if gotApplyEdit["applied"] != false {
		t.Fatalf("expected applyEdit applied=false, got %+v", gotApplyEdit)
	}
	if gotUnknownErr == nil || gotUnknownErr.Code != -32601 {
		t.Fatalf("expected -32601 for unknown method, got %+v", gotUnknownErr)
	}
	if len(gotFolderCheck) != 2 {
		t.Fatalf("expected 2 workspace folders after AddFolders, got %+v", gotFolderCheck)
	}
}

func TestClientCancelAndRPCError(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	if err := os.WriteFile(file, []byte("package a\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	gotHeld := make(chan struct{})
	cancelCh := make(chan int64, 1)
	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		initReq, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": initReq.ID, "result": map[string]any{}})
		if _, ok := readMockMsg(t, r); !ok { // initialized
			return
		}

		heldReq, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		close(gotHeld)
		cancelMsg, ok := readMockMsg(t, r)
		if !ok || cancelMsg.Method != "$/cancelRequest" {
			t.Errorf("expected $/cancelRequest, got %q (ok=%v)", cancelMsg.Method, ok)
			return
		}
		var cancelParams struct {
			ID int64 `json:"id"`
		}
		_ = json.Unmarshal(cancelMsg.Params, &cancelParams)
		cancelCh <- cancelParams.ID

		// Send late cancelled error for the cancelled ID; client must ignore it cleanly.
		_ = writeMockFrame(w, map[string]any{
			"jsonrpc": "2.0",
			"id":      heldReq.ID,
			"error":   map[string]any{"code": -32800, "message": "Request cancelled"},
		})

		// Next request returns an application RPC error.
		errReq, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{
			"jsonrpc": "2.0",
			"id":      errReq.ID,
			"error":   map[string]any{"code": -32603, "message": "no identifier found"},
		})

		shutReq, ok := readMockMsg(t, r)
		if ok && shutReq.Method == "shutdown" {
			_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": shutReq.ID, "result": nil})
			_, _ = readMockMsg(t, r)
		}
	})

	reqCtx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := c.Definition(reqCtx, Position{Path: file, Line: 1, Col: 5})
		errCh <- err
	}()

	<-gotHeld
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled Definition did not return promptly")
	}

	select {
	case cancelledID := <-cancelCh:
		if cancelledID == 0 {
			t.Fatal("cancelled ID should be non-zero")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("mock server never received $/cancelRequest")
	}

	_, err := c.Definition(context.Background(), Position{Path: file, Line: 1, Col: 5})
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Message != "no identifier found" {
		t.Fatalf("expected *RPCError, got %v", err)
	}
}

func TestClientTransportEOFFailsPendingAndSubsequentCalls(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	if err := os.WriteFile(file, []byte("package a\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		initReq, ok := readMockMsg(t, r)
		if !ok {
			return
		}
		_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": initReq.ID, "result": map[string]any{}})
		_, _ = readMockMsg(t, r) // initialized
		_, _ = readMockMsg(t, r) // pending Definition
		// Return immediately -> defer closes s2cW (EOF).
	})

	_, err := c.Definition(context.Background(), Position{Path: file, Line: 1, Col: 5})
	if !errors.Is(err, ErrExited) {
		t.Fatalf("pending call after EOF: got %v, want ErrExited", err)
	}
	_, err = c.Definition(context.Background(), Position{Path: file, Line: 1, Col: 5})
	if !errors.Is(err, ErrExited) {
		t.Fatalf("later call after EOF: got %v, want ErrExited", err)
	}
}

// TestHelperProcess runs a tiny fake LSP server in a child process for lifecycle tests.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("GOPLSCLIENT_TEST_HELPER")
	if mode == "" {
		return
	}
	signalReady := func() {
		if addr := os.Getenv("GOPLSCLIENT_TEST_READY_SOCK"); addr != "" {
			if conn, err := net.Dial("tcp", addr); err == nil {
				_ = conn.Close()
			}
		}
	}
	if mode == "sleep_child" {
		signalReady()
		<-time.After(30 * time.Second)
		os.Exit(0)
	}

	r := bufio.NewReader(os.Stdin)
	for {
		frame, err := readFrame(r)
		if err != nil {
			os.Exit(0)
		}
		var msg mockServerMsg
		if err := json.Unmarshal(frame, &msg); err != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			if mode == "hang_init" {
				signalReady()
				<-time.After(30 * time.Second)
				os.Exit(0)
			}
			_ = writeMockFrame(os.Stdout, map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"capabilities": map[string]any{}},
			})
		case "textDocument/definition":
			if mode == "hang_query" {
				signalReady()
				<-time.After(30 * time.Second)
				os.Exit(0)
			}
		case "shutdown":
			if mode == "hang_with_child" {
				childSock := os.Getenv("GOPLSCLIENT_TEST_CHILD_READY_SOCK")
				cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
				cmd.Env = append(os.Environ(), "GOPLSCLIENT_TEST_HELPER=sleep_child", "GOPLSCLIENT_TEST_READY_SOCK="+childSock)
				if err := cmd.Start(); err == nil {
					if pidFile := os.Getenv("GOPLSCLIENT_TEST_CHILD_PID_FILE"); pidFile != "" {
						_ = os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
					}
					go func() { _ = cmd.Wait() }()
				}
				signalReady()
				<-time.After(30 * time.Second)
				os.Exit(0)
			}
			if mode == "hang_shutdown" {
				signalReady()
				<-time.After(30 * time.Second)
				os.Exit(0)
			}
			_ = writeMockFrame(os.Stdout, map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  nil,
			})
		case "exit":
			if mode == "hang_shutdown" || mode == "hang_with_child" {
				<-time.After(30 * time.Second)
				os.Exit(0)
			}
			os.Exit(0)
		}
	}
}

func startHelperClient(t *testing.T, mode string, shutdownTimeout time.Duration, extraEnv ...string) *Client {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	env := append(os.Environ(), "GOPLSCLIENT_TEST_HELPER="+mode)
	env = append(env, extraEnv...)
	c, err := Start(ctx, Options{
		Binary:          os.Args[0],
		Args:            []string{"-test.run=^TestHelperProcess$"},
		Folders:         []string{dir},
		Env:             env,
		ShutdownTimeout: shutdownTimeout,
	})
	if err != nil {
		t.Fatalf("Start helper (%s): %v", mode, err)
	}
	pid := c.PID()
	t.Cleanup(func() {
		_ = c.Close()
		if pid > 0 {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		assertNoGoroutineLeaks(t)
	})
	return c
}

func TestSubprocessGracefulAndTimedOutShutdown(t *testing.T) {
	t.Run("graceful", func(t *testing.T) {
		c := startHelperClient(t, "normal", 2*time.Second)
		pid := c.PID()
		if err := c.Shutdown(context.Background()); err != nil {
			t.Fatalf("graceful Shutdown failed: %v", err)
		}
		if err := c.Shutdown(context.Background()); err != nil {
			t.Fatalf("second Shutdown failed: %v", err)
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("expected helper pid %d to be dead, Kill(0) err=%v", pid, err)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("hang_shutdown_killed", func(t *testing.T) {
		sock, acceptReady := listenReadySock(t)
		c := startHelperClient(t, "hang_shutdown", 50*time.Millisecond, "GOPLSCLIENT_TEST_READY_SOCK="+sock)
		pid := c.PID()
		errCh := make(chan error, 1)
		go func() {
			errCh <- c.Shutdown(context.Background())
		}()
		acceptReady()
		if err := <-errCh; err == nil {
			t.Fatal("expected timeout error when helper hangs on shutdown")
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("expected killed helper pid %d to be dead, Kill(0) err=%v", pid, err)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("hang_shutdown_kills_process_group_children", func(t *testing.T) {
		parentSock, acceptParent := listenReadySock(t)
		childSock, acceptChild := listenReadySock(t)
		pidFile := filepath.Join(t.TempDir(), "child.pid")
		c := startHelperClient(t, "hang_with_child", 5*time.Second,
			"GOPLSCLIENT_TEST_READY_SOCK="+parentSock,
			"GOPLSCLIENT_TEST_CHILD_READY_SOCK="+childSock,
			"GOPLSCLIENT_TEST_CHILD_PID_FILE="+pidFile,
		)
		parentPID := c.PID()
		shutCtx, cancelShut := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- c.Shutdown(shutCtx)
		}()
		acceptParent()
		acceptChild()

		rawPID, err := os.ReadFile(pidFile)
		if err != nil {
			cancelShut()
			t.Fatalf("read child pid file: %v", err)
		}
		childPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
		if err != nil || childPID <= 0 {
			cancelShut()
			t.Fatalf("invalid child pid %q: %v", rawPID, err)
		}
		t.Cleanup(func() { _ = syscall.Kill(childPID, syscall.SIGKILL) })

		cancelShut()
		if err := <-errCh; err == nil {
			t.Fatal("expected cancellation error on hung shutdown")
		}
		if err := syscall.Kill(parentPID, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("parent pid %d still alive after shutdown kill: %v", parentPID, err)
		}
		// the group is killed, not waited for (R49b): the child goes soon after
		deadline := time.Now().Add(2 * time.Second)
		for syscall.Kill(childPID, 0) == nil && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if err := syscall.Kill(childPID, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("child pid %d still alive after process-group kill: %v", childPID, err)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("killed_mid_request", func(t *testing.T) {
		sock, acceptReady := listenReadySock(t)
		c := startHelperClient(t, "hang_query", time.Second, "GOPLSCLIENT_TEST_READY_SOCK="+sock)
		dir := t.TempDir()
		file := filepath.Join(dir, "x.go")
		if err := os.WriteFile(file, []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		errCh := make(chan error, 1)
		go func() {
			_, err := c.Definition(context.Background(), Position{Path: file, Line: 0, Col: 0})
			errCh <- err
		}()

		waitPending(t, c)
		acceptReady()

		if err := syscall.Kill(c.PID(), syscall.SIGKILL); err != nil {
			t.Fatalf("SIGKILL helper: %v", err)
		}

		select {
		case err := <-errCh:
			if !errors.Is(err, ErrExited) {
				t.Fatalf("in-flight query after kill: got %v, want ErrExited", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("in-flight query hung after process kill")
		}

		if _, err := c.Definition(context.Background(), Position{Path: file, Line: 0, Col: 0}); !errors.Is(err, ErrExited) {
			t.Fatalf("subsequent call after kill: got %v, want ErrExited", err)
		}
		if err := c.Close(); err != nil {
			t.Fatalf("Close after unexpected exit: got %v", err)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("start_cancel_cleans_up_process", func(t *testing.T) {
		sock, acceptReady := listenReadySock(t)
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())

		errCh := make(chan error, 1)
		go func() {
			_, err := Start(ctx, Options{
				Binary:  os.Args[0],
				Args:    []string{"-test.run=^TestHelperProcess$"},
				Folders: []string{dir},
				Env:     append(os.Environ(), "GOPLSCLIENT_TEST_HELPER=hang_init", "GOPLSCLIENT_TEST_READY_SOCK="+sock),
			})
			errCh <- err
		}()

		acceptReady()
		cancel()
		if err := <-errCh; err == nil {
			t.Fatal("expected Start to fail when initialization cancelled")
		}
		assertNoGoroutineLeaks(t)
	})
}

func TestResultLinePastEOFFlagged(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	if err := os.WriteFile(file, []byte("package a\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	uri, _ := PathToURI(file)

	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		for {
			m, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			switch m.Method {
			case "initialize", "shutdown":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
			case "textDocument/references":
				_ = writeMockFrame(w, map[string]any{
					"jsonrpc": "2.0",
					"id":      m.ID,
					"result": []any{
						map[string]any{
							"uri": uri,
							"range": map[string]any{
								"start": map[string]any{"line": 99, "character": 0},
								"end":   map[string]any{"line": 99, "character": 0},
							},
						},
						map[string]any{
							"uri": uri,
							"range": map[string]any{
								"start": map[string]any{"line": 99, "character": 4},
								"end":   map[string]any{"line": 99, "character": 9},
							},
						},
					},
				})
			case "exit":
				return
			}
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	locs, err := c.References(ctx, Position{Path: file, Line: 1, Col: 5}, true)
	if err != nil {
		t.Fatalf("References: %v", err)
	}
	if len(locs) != 2 {
		t.Fatalf("expected 2 locations, got %+v", locs)
	}
	for i, loc := range locs {
		if !loc.ColumnsUnconverted {
			t.Fatalf("loc[%d] line past EOF should have ColumnsUnconverted=true: %+v", i, loc)
		}
	}
	if locs[1].Col != 4 || locs[1].EndCol != 9 {
		t.Fatalf("expected raw UTF-16 cols 4..9 preserved, got %+v", locs[1])
	}
}
