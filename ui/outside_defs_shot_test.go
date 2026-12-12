package ui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// An outside tab (net/http's Get, from a fake GOROOT) rendered offscreen,
// no window, when KGZ_OUTSIDE_SHOT names the PNG to write.
func TestOutsideDefsShot(t *testing.T) {
	out := os.Getenv("KGZ_OUTSIDE_SHOT")
	if out == "" {
		t.Skip("KGZ_OUTSIDE_SHOT not set")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, goroot := filepath.Join(base, "repo"), filepath.Join(base, "sdk/go1.25.1")
	client := filepath.Join(goroot, "src/net/http/client.go")
	body := "// Copyright 2009 The Go Authors. All rights reserved.\n\npackage http\n\n" +
		"// Get issues a GET to the specified URL.\n//\n// An error is returned if the Client's CheckRedirect function fails\n// or if there was an HTTP protocol error.\n" +
		"func Get(url string) (resp *Response, err error) {\n\treturn DefaultClient.Get(url)\n}\n"
	for p, b := range map[string]string{
		filepath.Join(root, "go.mod"):  "module example.com/a\n\ngo 1.25\n",
		filepath.Join(root, "main.go"): "package main\n\nimport \"net/http\"\n\nfunc main() {\n\thttp.Get(\"https://example.com\")\n}\n",
		client:                         body,
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if o, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(string(o), err)
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{Root: root, Store: filestore.Local{Poll: time.Hour}, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Layout: LayoutFile}, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	ls := &fakels.LS{}
	ls.On("def", lookup.Loc{Path: filepath.Join(root, "main.go"), Line: 6, Col: 7}, fakels.Reply{Answer: lookup.Answer{
		Locs: []lookup.Loc{{Path: client, Line: 9, Col: 6}}, GoRoot: goroot, ModCache: filepath.Join(base, "mod"), GoVersion: "go1.25.1"}})
	l := lookupwire.New(lookup.New(ws, ls), func() (map[string]int64, []string) { return nil, nil })
	w.SetDef(func(ctx context.Context, q DefRequest) (wire.LookupResult, error) {
		return l.DefAt(ctx, q.Path, q.Line, q.Col, q.Name)
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 420, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	pump := func(until func() bool) {
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !until(); time.Sleep(10 * time.Millisecond) {
			o.Frame(time.Now())
		}
		for range 5 {
			o.Frame(time.Now())
		}
	}
	pump(func() bool { return w.cur != nil && w.cur.path == "main.go" && !w.Busy() })
	h := nopHost{}
	i := strings.Index(w.FileEditor().Text(), "Get")
	w.FileEditor().SetSelection(i, i)
	w.Run(h, CmdDefinition)
	pump(func() bool { return w.cur.path == client && !w.Busy() })
	if w.cur.path != client {
		t.Fatalf("at %s: %q", w.cur.path, w.Message())
	}
	for range 30 { // the header and the strip settle
		o.Frame(time.Now())
		time.Sleep(10 * time.Millisecond)
	}
	img, _, err := o.Render()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
