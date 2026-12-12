package acp_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/acp"
	"github.com/somefunprojects/kaagaz/agentport/acp/acptest"
)

// questions and activities return the events of that kind so far.
func (r *rigT) questions() []*agentport.Question {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*agentport.Question
	for _, ev := range r.events {
		if ev.Kind == agentport.EvQuestion {
			out = append(out, ev.Question)
		}
	}
	return out
}

func (r *rigT) activities() []*agentport.Activity {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*agentport.Activity
	for _, ev := range r.events {
		if ev.Kind == agentport.EvActivity {
			out = append(out, ev.Activity)
		}
	}
	return out
}

// askOnce runs one turn whose agent asks with toolCall and the test answers
// "yes"; it returns the question the client emitted.
func askOnce(t *testing.T, toolCall map[string]any) *agentport.Question {
	t.Helper()
	r := start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			t.AskPermissionFor(toolCall, "yes")
			t.End("end_turn")
		}
	})
	if err := r.send("k", "go"); err != nil {
		t.Fatal(err)
	}
	r.wait("question=q1")
	q := r.questions()[0]
	if err := r.client.Answer(context.Background(), r.sid, "q1", "yes"); err != nil {
		t.Fatal(err)
	}
	r.wait("turn-end[k]=end-turn session=idle")
	return q
}

func TestPermissionCarriesFilesAndToolCallID(t *testing.T) {
	q := askOnce(t, map[string]any{"toolCallId": "call_7", "title": "Edit two files",
		"locations": acptest.Locations(
			acptest.Location{Path: "/w/a.go", Line: 12},
			acptest.Location{Path: "../outside/b.go"}, // relative and outside: kept as data
			acptest.Location{Path: "/w/‮c.go", Line: 3},
		)})
	want := []agentport.Location{{Path: "/w/a.go", Line: 12}, {Path: "../outside/b.go"}, {Path: "/w/‮c.go", Line: 3}}
	if q.ToolCallID != "call_7" || !reflect.DeepEqual(q.Files, want) || q.Title != "Edit two files" {
		t.Fatalf("question: %+v", q)
	}
}

func TestPermissionWithoutLocationsHasNoFiles(t *testing.T) {
	for name, tc := range map[string]map[string]any{
		"absent": {"toolCallId": "c1", "title": "Run"},
		"null":   {"toolCallId": "c1", "title": "Run", "locations": nil},
		"empty":  {"toolCallId": "c1", "title": "Run", "locations": []any{}},
	} {
		t.Run(name, func(t *testing.T) {
			q := askOnce(t, tc)
			if len(q.Files) != 0 || q.ToolCallID != "c1" || q.Title != "Run" || len(q.Options) != 1 {
				t.Fatalf("question: %+v", q)
			}
		})
	}
}

func TestPermissionWithMalformedLocations(t *testing.T) {
	for name, tc := range map[string]struct {
		locs any
		want []agentport.Location
	}{
		"not a list":     {"/w/a.go", nil},
		"an object":      {map[string]any{"path": "/w/a.go"}, nil},
		"entry a string": {[]any{"/w/a.go", map[string]any{"path": "/w/b.go", "line": 2}}, []agentport.Location{{Path: "/w/b.go", Line: 2}}},
		"path a number":  {[]any{map[string]any{"path": 7}}, nil},
		"no path":        {[]any{map[string]any{"line": 7}}, nil},
		"empty path":     {[]any{map[string]any{"path": ""}}, nil},
		"bad lines": {[]any{
			map[string]any{"path": "/w/a", "line": "12"},
			map[string]any{"path": "/w/b", "line": -1},
			map[string]any{"path": "/w/c", "line": 1.5},
			map[string]any{"path": "/w/d", "line": 1 << 40},
			map[string]any{"path": "/w/e", "line": nil},
		}, []agentport.Location{{Path: "/w/a"}, {Path: "/w/b"}, {Path: "/w/c"}, {Path: "/w/d"}, {Path: "/w/e"}}},
	} {
		t.Run(name, func(t *testing.T) {
			q := askOnce(t, map[string]any{"toolCallId": "c1", "title": "Run", "locations": tc.locs})
			if !reflect.DeepEqual(q.Files, tc.want) || q.ToolCallID != "c1" || q.Title != "Run" {
				t.Fatalf("question: %+v", q)
			}
		})
	}
}

func TestToolCallUpdateLocationsUpdateTheActivity(t *testing.T) {
	r := start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			t.ToolCallAt("call_1", "Read", "read", "pending")
			t.ToolCallUpdate("call_1", map[string]any{"status": "in_progress",
				"locations": acptest.Locations(acptest.Location{Path: "/w/a.go", Line: 4}, acptest.Location{Path: "/w/b.go"})})
			t.ToolCallUpdate("call_1", map[string]any{"locations": "garbage", "status": "completed"})
			t.Say("still here\n")
			t.End("end_turn")
		}
	})
	if err := r.send("k", "go"); err != nil {
		t.Fatal(err)
	}
	r.wait(`activity=:0 activity=/w/a.go:4 activity=:0 message[k]"still here\n" turn-end[k]=end-turn session=idle`)
	acts := r.activities()
	want := []agentport.Activity{
		{Title: "Read", Kind: "read", Status: "pending", ToolCallID: "call_1"},
		{Status: "in_progress", Path: "/w/a.go", Line: 4, ToolCallID: "call_1"},
		{Status: "completed", ToolCallID: "call_1"},
	}
	for i, a := range acts {
		if *a != want[i] {
			t.Fatalf("activity %d: %+v, want %+v", i, *a, want[i])
		}
	}
}
