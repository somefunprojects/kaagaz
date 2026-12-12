package acp_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/acp"
	"github.com/somefunprojects/kaagaz/agentport/acp/acptest"
)

// memFiles is a file system of texts; rev is the hash of a file's text.
type memFiles struct {
	mu    sync.Mutex
	files map[string]string
}

func (m *memFiles) ReadTextFile(_ context.Context, path string) (string, [32]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.files[path]
	return t, sha256.Sum256([]byte(t)), nil
}

func (m *memFiles) WriteTextFile(_ context.Context, path, text string, base [32]byte, known bool) ([32]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if known && sha256.Sum256([]byte(m.files[path])) != base {
		return [32]byte{}, acp.ErrStale
	}
	m.files[path] = text
	return sha256.Sum256([]byte(text)), nil
}

func (m *memFiles) get(path string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.files[path]
}

func (m *memFiles) set(path, text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[path] = text
}

// R39 (2): an agent reads a file, a plain process writes it on disk, and
// the agent's write through the client, built on what it read, is refused
// with "stale, re-read" and writes nothing; after reading again it goes
// through. Lines and limits of a read are honoured.
func TestFilesStaleWriteIsRefused(t *testing.T) {
	fs := &memFiles{files: map[string]string{"/w/f.txt": "one\ntwo\nthree\n"}}
	type step struct {
		res, err json.RawMessage
		ok       bool
	}
	steps := make(chan []step, 1)
	r := start(t, acp.Options{Files: fs}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			var out []step
			call := func(method string, params map[string]any) {
				res, err, ok := t.Peer.CallErr(method, params)
				out = append(out, step{res, err, ok})
			}
			call("fs/read_text_file", map[string]any{"sessionId": t.Prompt.SessionID, "path": "/w/f.txt", "line": 2, "limit": 1})
			fs.set("/w/f.txt", "one\nTWO by a plain process\nthree\n") // on disk, behind the client
			call("fs/write_text_file", map[string]any{"sessionId": t.Prompt.SessionID, "path": "/w/f.txt", "content": "one\ntwo\nthree\nfour\n"})
			call("fs/read_text_file", map[string]any{"sessionId": t.Prompt.SessionID, "path": "/w/f.txt"})
			call("fs/write_text_file", map[string]any{"sessionId": t.Prompt.SessionID, "path": "/w/f.txt", "content": "one\nTWO by a plain process\nthree\nfour\n"})
			call("fs/write_text_file", map[string]any{"sessionId": t.Prompt.SessionID, "path": "/w/f.txt", "content": "five\n"}) // built on its own write
			steps <- out
			t.End("end_turn")
		}
	})
	if err := r.send("k", "x"); err != nil {
		t.Fatal(err)
	}
	out := <-steps
	r.wait("turn-end[k]=end-turn session=idle")
	var read struct{ Content string }
	if json.Unmarshal(out[0].res, &read); read.Content != "two\n" || out[0].err != nil {
		t.Errorf("read line 2, limit 1: %s %s", out[0].res, out[0].err)
	}
	if out[1].err == nil || !strings.Contains(string(out[1].err), "stale, re-read") {
		t.Errorf("a write on a stale read was not refused as stale: result %s, error %s", out[1].res, out[1].err)
	}
	if out[2].err != nil || out[3].err != nil || out[4].err != nil {
		t.Errorf("after reading again: %s / %s / %s", out[2].err, out[3].err, out[4].err)
	}
	if got := fs.get("/w/f.txt"); got != "five\n" {
		t.Errorf("file %q", got)
	}
}

// Without Files the agent is offered none, as before.
func TestFilesNotOfferedWithoutFiles(t *testing.T) {
	got := make(chan string, 1)
	r := start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			_, err, _ := t.Peer.CallErr("fs/read_text_file", map[string]any{"path": "/w/f.txt"})
			got <- string(err)
			t.End("end_turn")
		}
	})
	if err := r.send("k", "x"); err != nil {
		t.Fatal(err)
	}
	if e := <-got; !strings.Contains(e, "does not offer") {
		t.Errorf("error %s", e)
	}
	r.wait("turn-end[k]=end-turn session=idle")
}
