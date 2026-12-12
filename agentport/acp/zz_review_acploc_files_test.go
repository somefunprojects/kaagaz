package acp_test

// Reviewer tests for f7a4c81 (Question.Files, ToolCallID, Location).
//
// ACP v1: session/request_permission's toolCall is a ToolCallUpdate that
// refers to a tool call the agent has already reported (same toolCallId);
// its fields are optional and an absent field means "unchanged". Agents
// commonly report the tool call with its locations first and then ask with
// only the id and a title. The question is about that tool call, so its
// Files are the tool call's current locations: absent keeps them, a
// tool_call_update's locations replace them, null or [] clears them, and a
// request's own locations replace them too.

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/acp"
	"github.com/somefunprojects/kaagaz/agentport/acp/acptest"
)

// zzLocAsk runs a turn: before, then an ask with toolCall; it returns the
// question and the activities seen before it.
func zzLocAsk(t *testing.T, before func(*acptest.Turn), toolCall map[string]any) (*agentport.Question, []*agentport.Activity) {
	t.Helper()
	r := start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			before(t)
			t.AskPermissionFor(toolCall, "yes")
			t.End("end_turn")
		}
	})
	if err := r.send("k", "go"); err != nil {
		t.Fatal(err)
	}
	r.wait("question=q1")
	q := r.questions()[0]
	acts := r.activities()
	if err := r.client.Answer(context.Background(), r.sid, "q1", "yes"); err != nil {
		t.Fatal(err)
	}
	r.wait("turn-end[k]=end-turn session=idle")
	return q, acts
}

func TestZZReviewACPLoc_QuestionFilesComeFromItsToolCall(t *testing.T) {
	a := acptest.Location{Path: "/w/a.go", Line: 12}
	b := acptest.Location{Path: "/w/b.go", Line: 2}
	c := acptest.Location{Path: "/w/c.go"}
	ask := map[string]any{"toolCallId": "call_3", "title": "Edit a.go"}
	for name, tc := range map[string]struct {
		before func(*acptest.Turn)
		ask    map[string]any
		want   []agentport.Location
	}{
		"ask names only the id": {func(t *acptest.Turn) {
			t.ToolCallAt("call_3", "Edit a.go", "edit", "pending", a)
		}, ask, []agentport.Location{{Path: "/w/a.go", Line: 12}}},
		"update replaced them": {func(t *acptest.Turn) {
			t.ToolCallAt("call_3", "Edit a.go", "edit", "pending", a)
			t.ToolCallUpdate("call_3", map[string]any{"locations": acptest.Locations(b)})
		}, ask, []agentport.Location{{Path: "/w/b.go", Line: 2}}},
		"update without locations kept them": {func(t *acptest.Turn) {
			t.ToolCallAt("call_3", "Edit a.go", "edit", "pending", a)
			t.ToolCallUpdate("call_3", map[string]any{"status": "in_progress"})
		}, ask, []agentport.Location{{Path: "/w/a.go", Line: 12}}},
		// Guards (hold today; must still hold after a fix).
		"update cleared them": {func(t *acptest.Turn) {
			t.ToolCallAt("call_3", "Edit a.go", "edit", "pending", a)
			t.ToolCallUpdate("call_3", map[string]any{"locations": []any{}})
		}, ask, nil},
		"ask's own replace them": {func(t *acptest.Turn) {
			t.ToolCallAt("call_3", "Edit a.go", "edit", "pending", a)
		}, map[string]any{"toolCallId": "call_3", "title": "Edit", "locations": acptest.Locations(c)},
			[]agentport.Location{{Path: "/w/c.go"}}},
		"ask's null clears them": {func(t *acptest.Turn) {
			t.ToolCallAt("call_3", "Edit a.go", "edit", "pending", a)
		}, map[string]any{"toolCallId": "call_3", "title": "Edit", "locations": nil}, nil},
		"another call's are not taken": {func(t *acptest.Turn) {
			t.ToolCallAt("call_4", "Edit a.go", "edit", "pending", a)
		}, ask, nil},
	} {
		t.Run(name, func(t *testing.T) {
			q, acts := zzLocAsk(t, tc.before, tc.ask)
			if len(q.Files)+len(tc.want) > 0 && !reflect.DeepEqual(q.Files, tc.want) {
				t.Fatalf("Question.Files = %+v, want %+v (ACP: the request refers to the tool call by id; absent locations mean unchanged)", q.Files, tc.want)
			}
			if q.ToolCallID != tc.ask["toolCallId"] || len(acts) == 0 {
				t.Fatalf("question %+v, activities %d", q, len(acts))
			}
		})
	}
}

// ACP's line is a JSON Schema "integer" (uint32): 7.0 and 1e1 are integers
// there, and Go's encoding/json rejects both for uint32.
func TestZZReviewACPLoc_IntegralLineInAnyJSONForm(t *testing.T) {
	q := askOnce(t, map[string]any{"toolCallId": "c1", "title": "Run", "locations": []any{
		map[string]any{"path": "/w/a", "line": json.Number("7.0")},
		map[string]any{"path": "/w/b", "line": json.Number("1e1")},
	}})
	want := []agentport.Location{{Path: "/w/a", Line: 7}, {Path: "/w/b", Line: 10}}
	if !reflect.DeepEqual(q.Files, want) {
		t.Fatalf("Files = %+v, want %+v", q.Files, want)
	}
}
