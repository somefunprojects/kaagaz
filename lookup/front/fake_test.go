package front

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// The test binary doubles as a fake gopls: with FRONT_FAKE set to a
// directory it speaks LSP on stdio, appends every message it receives to
// DIR/log (one JSON record per line), and is scripted by files in DIR:
//
//	hold      while it exists, definition/references do not answer
//	def.json  the definition result (raw JSON); "ERR:msg" answers an RPC error
//	refs.json the same for references
//	impl.json the same for implementation
//	hover.json the same for hover
//	crash     the next definition/references removes it and exits 3
//	holdinit  while it exists, initialize does not answer
//	failinit  initialize exits 4
//	slowexit  shutdown answers after 40 ms
const fakeEnv = "FRONT_FAKE"

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	if dir := os.Getenv(fakeEnv); dir != "" {
		fakeGopls(dir)
		os.Exit(0)
	}
	if os.Getenv(helperEnv) != "" {
		helperMain() // another editor process (zz_h4_test.go)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type rec struct {
	PID    int             `json:"pid"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func fakeGopls(dir string) {
	logf, err := os.OpenFile(filepath.Join(dir, "log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		os.Exit(2)
	}
	logMsg := func(method string, params json.RawMessage) {
		b, _ := json.Marshal(rec{PID: os.Getpid(), Method: method, Params: params})
		_, _ = logf.Write(append(b, '\n'))
	}
	notify := func(method string) {
		b, err := os.ReadFile(filepath.Join(dir, "notify"))
		if err != nil {
			return
		}
		addr := strings.TrimSpace(string(b))
		if addr == "" {
			return
		}
		c, err := net.Dial("tcp", addr)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintln(c, method)
		_ = c.Close()
	}
	logMsg("start", nil)
	in := bufio.NewReader(os.Stdin)
	reply := func(id json.RawMessage, result any, errMsg string) {
		m := map[string]any{"jsonrpc": "2.0", "id": id}
		if errMsg != "" {
			m["error"] = map[string]any{"code": 0, "message": errMsg}
		} else {
			m["result"] = result
		}
		b, _ := json.Marshal(m)
		fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(b), b)
	}
	scripted := func(id json.RawMessage, file string) {
		for {
			if _, err := os.Stat(filepath.Join(dir, "hold")); err != nil {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		if _, err := os.Stat(filepath.Join(dir, "crash")); err == nil {
			_ = os.Remove(filepath.Join(dir, "crash"))
			os.Exit(3)
		}
		b, err := os.ReadFile(filepath.Join(dir, file))
		switch {
		case err != nil:
			reply(id, []any{}, "")
		case strings.HasPrefix(string(b), "ERR:"):
			reply(id, nil, strings.TrimPrefix(string(b), "ERR:"))
		default:
			reply(id, json.RawMessage(b), "")
		}
	}
	for {
		n := -1
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				os.Exit(0)
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
				n, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(in, body); err != nil {
			os.Exit(0)
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(body, &msg) != nil || msg.Method == "" {
			continue // a response to a server request: none are sent
		}
		logMsg(msg.Method, msg.Params)
		notify(msg.Method)
		switch msg.Method {
		case "initialize":
			for {
				if _, err := os.Stat(filepath.Join(dir, "holdinit")); err != nil {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			if _, err := os.Stat(filepath.Join(dir, "failinit")); err == nil {
				os.Exit(4)
			}
			reply(msg.ID, map[string]any{"capabilities": map[string]any{}}, "")
		case "textDocument/definition":
			scripted(msg.ID, "def.json")
		case "textDocument/references":
			scripted(msg.ID, "refs.json")
		case "textDocument/implementation":
			scripted(msg.ID, "impl.json")
		case "textDocument/hover":
			scripted(msg.ID, "hover.json")
		case "shutdown":
			for { // holdshutdown: the stopped gopls is reaped only once it goes
				if _, err := os.Stat(filepath.Join(dir, "holdshutdown")); err != nil {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			if _, err := os.Stat(filepath.Join(dir, "slowexit")); err == nil {
				time.Sleep(40 * time.Millisecond)
			}
			reply(msg.ID, nil, "")
		case "exit":
			os.Exit(0)
		default:
			if len(msg.ID) > 0 {
				reply(msg.ID, nil, "")
			}
		}
	}
}

// fake is one fake-gopls script directory.
type fake struct {
	t   *testing.T
	dir string
}

func newFake(t *testing.T) *fake {
	return &fake{t: t, dir: t.TempDir()}
}

func (fk *fake) options() Options {
	exe, err := os.Executable()
	if err != nil {
		fk.t.Fatal(err)
	}
	// -race sleeps 1 s at exit by default; the fake exits often.
	return Options{Binary: exe, Env: append(os.Environ(), fakeEnv+"="+fk.dir, "GORACE=atexit_sleep_ms=0")}
}

func (fk *fake) set(name, content string) {
	fk.t.Helper()
	if err := os.WriteFile(filepath.Join(fk.dir, name), []byte(content), 0o644); err != nil {
		fk.t.Fatal(err)
	}
}

func (fk *fake) unset(name string) {
	fk.t.Helper()
	if err := os.Remove(filepath.Join(fk.dir, name)); err != nil {
		fk.t.Fatal(err)
	}
}

func (fk *fake) log() []rec {
	fk.t.Helper()
	b, err := os.ReadFile(filepath.Join(fk.dir, "log"))
	if err != nil && !os.IsNotExist(err) {
		fk.t.Fatal(err)
	}
	b = b[:bytes.LastIndexByte(b, '\n')+1] // an unterminated tail is a fake mid-append: the next read has it whole
	var out []rec
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l == "" {
			continue
		}
		var r rec
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			fk.t.Fatalf("log line %q: %v", l, err)
		}
		out = append(out, r)
	}
	return out
}

func TestFakeLogDropsUnterminatedTail(t *testing.T) {
	fk := newFake(t)
	fk.set("log", `{"pid":1,"method":"start"}`+"\n"+`{"pid":1,"meth`)
	if got := fk.log(); len(got) != 1 || got[0].Method != "start" {
		t.Fatalf("log() = %+v, want the one whole record", got)
	}
}

func (fk *fake) methods(method string) []rec {
	var out []rec
	for _, r := range fk.log() {
		if r.Method == method {
			out = append(out, r)
		}
	}
	return out
}

// watchRequests listens on loopback and sends each LSP method name received
// by fakeGopls onto the returned channel.
func (fk *fake) watchRequests() <-chan string {
	fk.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fk.t.Fatalf("listen notify: %v", err)
	}
	ch := make(chan string, 64)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			sc := bufio.NewScanner(c)
			for sc.Scan() {
				select {
				case ch <- sc.Text():
				case <-done:
					_ = c.Close()
					return
				}
			}
			_ = c.Close()
		}
	}()
	fk.t.Cleanup(func() {
		close(done)
		_ = ln.Close()
		wg.Wait()
	})
	fk.set("notify", ln.Addr().String())
	return ch
}
