package lookup_test

// t3/walk-word-small (front's ruling 2026-12-11): an answer by name carries
// no gopls word at all, whatever gopls is doing; gopls's own answer to a
// walk-first drops the gopls state word.

import (
	"context"
	"strings"
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
)

// walkedWord is res's walk word, "" when none.
func walkedWord(res *Result) string {
	for _, n := range res.Notes {
		if strings.HasPrefix(n, NoteWalked) {
			return n
		}
	}
	return ""
}

func TestWalkWordSmallByName(t *testing.T) {
	for _, why := range []string{"gopls not running", "gopls loading", "gopls crashed"} { // not running (the cap too: lookup/serve), starting or loading, in a crash's backoff
		g, fast, _ := bnRepo(t, &NotAsIs{Why: why})
		res, conf, err := fast.LookupFast(context.Background(), bnAt(3, 9, "Two"))
		byName(t, g, res, conf, err, "b.go:3:5")
		if res.Fallback != NoteByName || walkedWord(res) != "" || strings.Contains(strings.Join(res.Notes, "|"), "gopls") {
			t.Errorf("%s: %q %q, want plain %q", why, res.Fallback, res.Notes, NoteByName)
		}
	}
}

// Walk-first (no definition by name: a local): gopls's answer drops the
// word; a refusal (crashed, so no layer) has none either.
func TestWalkWordSmallWalkFirst(t *testing.T) {
	for _, c := range []struct {
		name, why string
		err       error
	}{
		{"a cold click starts gopls, gopls answers", "gopls not running", nil},
		{"a click while starting, gopls answers", "gopls loading", nil},
		{"a crash, the walk-first refused", "gopls crashed", &RetryError{Reason: "crashed"}},
	} {
		g, fast, _ := bnRepo(t, &NotAsIs{Why: c.why})
		close(g.ready)
		g.set("a.go:8:2", c.err)
		res, conf, err := fast.LookupFast(context.Background(), bnAt(9, 6, "local"))
		if err != nil || conf != nil || walkedWord(res) != "" || strings.Contains(strings.Join(res.Notes, "|"), "not running") {
			t.Errorf("%s: confirm %v, %v, %q %q", c.name, conf != nil, err, places(res), res.Notes)
		}
	}
}

// After gopls answered once: asked as is, fast, no word.
func TestWalkWordSmallAnsweredOnce(t *testing.T) {
	g, fast, ws := bnRepo(t, nil)
	close(g.ready)
	g.set("b.go:3:5", nil)
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	res, conf, err := fast.LookupFast(context.Background(), bnAt(3, 9, "Two"))
	if err != nil || conf == nil || walkedWord(res) != "" || places(res) != "b.go:3:5" {
		t.Fatalf("confirm %v, %v, %q %q", conf != nil, err, places(res), res.Notes)
	}
}

// A cold click on a standard-library import waits for gopls (kubernetes's
// json.Marshal): gopls's place, no walk word, gopls not running or loading.
// The fixtures of the skipped cold-outside review tests (zz_skips_test.go).
func TestWalkWordSmallColdWaits(t *testing.T) {
	mod := "module example.com/m\n\ngo 1.22\n"
	o := "package other\n\nfunc Marshal() {}\n"
	for _, c := range []struct {
		name         string
		files        map[string]string
		file, needle string
	}{
		{"stdlib", map[string]string{"go.mod": mod, "other/o.go": o, "a.go": "package m\n\nimport \"encoding/json\"\n\nfunc f() { json.Marshal(nil) }\n"}, "a.go", "json.Marshal(nil)"},
		{"an alias outside beside an inside json", map[string]string{"go.mod": mod, "json/j.go": "package json\n\nfunc Keep() {}\n", "other/o.go": o,
			"a.go": "package m\n\nimport (\n\tjson \"encoding/json\"\n\tmyjson \"example.com/m/json\"\n)\n\nfunc f() { json.Marshal(nil); myjson.Keep() }\n"}, "a.go", "json.Marshal(nil)"},
		{"beside an inside /v1", map[string]string{"go.mod": mod, "json/v1/j.go": "package v1\n\nfunc Keep() {}\n", "other/o.go": o,
			"a.go": "package m\n\nimport (\n\t\"encoding/json\"\n\t\"example.com/m/json/v1\"\n)\n\nfunc f() { json.Marshal(nil); v1.Keep() }\n"}, "a.go", "json.Marshal(nil)"},
		{"beside an inside dashed", map[string]string{"go.mod": mod, "json-util/u.go": "package jsonutil\n\nfunc Keep() {}\n", "other/o.go": o,
			"a.go": "package m\n\nimport (\n\t\"encoding/json\"\n\t\"example.com/m/json-util\"\n)\n\nfunc f() { json.Marshal(nil); jsonutil.Keep() }\n"}, "a.go", "json.Marshal(nil)"},
		{"an empty go.work", map[string]string{"go.work": "go 1.22\n", "go.mod": mod, "other/o.go": o,
			"a.go": "package m\n\nimport \"encoding/json\"\n\nfunc f() { json.Marshal(nil) }\n"}, "a.go", "json.Marshal(nil)"},
		{"a module named like a std root", map[string]string{"go.mod": "module net\n\ngo 1.22\n", "other/o.go": "package other\n\nfunc Marshal() {}\n",
			"cmd/main.go": "package main\n\nimport \"net/http\"\n\nfunc main() { _ = http.Marshal }\n"}, "cmd/main.go", "http.Marshal"},
		{"a module named fmt", map[string]string{"go.mod": "module fmt\n\ngo 1.22\n", "other/o.go": o,
			"cmd/x.go": "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Marshal() }\n"}, "cmd/x.go", "fmt.Marshal()"},
	} {
		for _, why := range []string{"gopls not running", "gopls loading"} {
			g, fast := nrRepo(t, c.files)
			g.asIs = &NotAsIs{Why: why}
			close(g.ready)
			g.set("other/o.go:3:6", nil)
			src := c.files[c.file]
			off := strings.Index(src, c.needle) + strings.Index(c.needle, "Marshal")
			line, col := 1+strings.Count(src[:off], "\n"), off-strings.LastIndex(src[:off], "\n")
			res, conf, err := fast.LookupFast(context.Background(), Request{Kind: KindDef, Pos: &Pos{Path: c.file, Line: line, Col: col}, Name: "Marshal", Budget: bnAt(1, 1, "").Budget})
			if err != nil || conf != nil || g.asked() == 0 || places(res) != "other/o.go:3:6" || walkedWord(res) != "" {
				t.Errorf("%s, %s: confirm %v, %v, asked %d, %q %q", c.name, why, conf != nil, err, g.asked(), places(res), res.Notes)
			}
		}
	}
}
