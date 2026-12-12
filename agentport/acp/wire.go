package acp

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// wire.go holds every ACP method name and payload shape this package uses,
// and nothing else does. They follow ACP protocol version 1 as described in
// notes/design/03-comments-and-agent-sessions.md and as used by an earlier
// prototype; none of it has been checked against a real agent from this
// repository (see DECISIONS.md), so a correction is a change to this file.

// ProtocolVersion is the only version this adapter speaks.
const ProtocolVersion = 1

// Methods, client to agent.
const (
	methodInitialize    = "initialize"
	methodSessionNew    = "session/new"
	methodSessionLoad   = "session/load"
	methodSessionPrompt = "session/prompt"
)

// Methods, agent to client.
const (
	methodSessionUpdate     = "session/update"
	methodRequestPermission = "session/request_permission"
)

type initializeRequest struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities clientCapabilities `json:"clientCapabilities"`
	ClientInfo         *implementation    `json:"clientInfo,omitempty"`
}

// clientCapabilities: this client offers the agent no terminal, and a file
// system only with Options.Files.
type clientCapabilities struct {
	FS       fsCapabilities `json:"fs"`
	Terminal bool           `json:"terminal"`
}

type fsCapabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
}

type implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

type initializeResponse struct {
	ProtocolVersion   json.RawMessage `json:"protocolVersion"` // read with jsonInt`
	AgentCapabilities struct {
		LoadSession bool `json:"loadSession"`
	} `json:"agentCapabilities"`
	AgentInfo *implementation `json:"agentInfo,omitempty"`
}

type newSessionRequest struct {
	Cwd        string            `json:"cwd"`
	MCPServers []json.RawMessage `json:"mcpServers"` // always sent, always empty
}

type newSessionResponse struct {
	SessionID string `json:"sessionId"`
}

type loadSessionRequest struct {
	SessionID  string            `json:"sessionId"`
	Cwd        string            `json:"cwd"`
	MCPServers []json.RawMessage `json:"mcpServers"`
}

type promptRequest struct {
	SessionID string         `json:"sessionId"`
	Prompt    []contentBlock `json:"prompt"`
}

type promptResponse struct {
	StopReason string `json:"stopReason"`
}

// Stop reasons of a prompt turn.
const (
	stopEndTurn         = "end_turn"
	stopMaxTokens       = "max_tokens"
	stopMaxTurnRequests = "max_turn_requests"
	stopRefusal         = "refusal"
	stopCancelled       = "cancelled"
)

// contentBlock is a text block or a resource link, the two kinds every
// agent must accept.
type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URI  string `json:"uri,omitempty"`
	Name string `json:"name,omitempty"`
}

const (
	blockText         = "text"
	blockResourceLink = "resource_link"
)

type sessionNotification struct {
	SessionID string        `json:"sessionId"`
	Update    sessionUpdate `json:"update"`
}

// sessionUpdate is a union on SessionUpdate. Content is one block for
// message chunks and a list for tool calls, so it stays raw.
type sessionUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content,omitempty"`
	ToolCallID    string          `json:"toolCallId,omitempty"`
	Title         string          `json:"title,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	Status        string          `json:"status,omitempty"`
	// Locations stays raw so that a malformed list costs only the list
	// (see locations), not the whole update.
	Locations json.RawMessage `json:"locations,omitempty"`
}

const (
	updateAgentMessageChunk = "agent_message_chunk"
	updateToolCall          = "tool_call"
	updateToolCallUpdate    = "tool_call_update"
)

// Tool call statuses after which nothing more is asked about the call.
const (
	statusCompleted = "completed"
	statusFailed    = "failed"
)

type requestPermissionRequest struct {
	SessionID string `json:"sessionId"`
	ToolCall  struct {
		ToolCallID string          `json:"toolCallId,omitempty"`
		Title      string          `json:"title,omitempty"`
		Locations  json.RawMessage `json:"locations,omitempty"`
	} `json:"toolCall"`
	Options []struct {
		OptionID string `json:"optionId"`
		Name     string `json:"name,omitempty"`
		Kind     string `json:"kind,omitempty"`
	} `json:"options"`
}

type requestPermissionResponse struct {
	Outcome permissionOutcome `json:"outcome"`
}

type permissionOutcome struct {
	Outcome  string `json:"outcome"` // "selected" or "cancelled"
	OptionID string `json:"optionId,omitempty"`
}

// toolCallLocation is one entry of a tool call's locations: path is
// required, line optional (a non-negative integer, or null).
type toolCallLocation struct {
	Path json.RawMessage `json:"path"`
	Line json.RawMessage `json:"line"`
}

const (
	outcomeSelected  = "selected"
	outcomeCancelled = "cancelled"
)

// JSON-RPC 2.0 framing: one message per line.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// UnmarshalJSON reads the code with jsonInt: a code that is not an integer
// in int32 range is 0, and never costs the message or the reply.
func (e *rpcError) UnmarshalJSON(b []byte) error {
	var w struct {
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	code, _ := jsonInt(w.Code, math.MinInt32, math.MaxInt32)
	*e = rpcError{Code: int(code), Message: w.Message}
	return nil
}

// maxNumberLen bounds the text of a number jsonInt will read.
const maxNumberLen = 64

// jsonInt reads a number the agent sent. Every number from the agent is read
// with it, so that one rule holds: any JSON number whose value is an integer
// in lo..hi is accepted whatever its form (7, 7.0, 70e-1, 1e1, -0); anything
// else (not a number, a string, null, a fraction, out of range, longer than
// maxNumberLen) is rejected (0, false) and the caller skips the value.
// The value is computed exactly from the decimal text, never through float64.
func jsonInt(raw json.RawMessage, lo, hi int64) (v int64, ok bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || len(s) > maxNumberLen || !(s[0] == '-' || '0' <= s[0] && s[0] <= '9') || !json.Valid([]byte(s)) {
		return 0, false
	}
	neg := s[0] == '-'
	if neg {
		s = s[1:]
	}
	mant, exp := s, ""
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		mant, exp = s[:i], s[i+1:]
	}
	whole, frac := mant, ""
	if i := strings.IndexByte(mant, '.'); i >= 0 {
		whole, frac = mant[:i], mant[i+1:]
	}
	digits := strings.TrimLeft(whole+frac, "0")
	if digits == "" { // zero, in any form
		return 0, lo <= 0 && 0 <= hi
	}
	e := 0
	if exp != "" {
		n, err := strconv.Atoi(exp)
		if err != nil || n > 1000 || n < -1000 {
			// Too large for int64, or (with at most maxNumberLen digits)
			// not an integer.
			return 0, false
		}
		e = n
	}
	sig := strings.TrimRight(digits, "0")
	e += len(digits) - len(sig) - len(frac) // value = sig * 10^e
	if e < 0 {
		return 0, false // sig ends in a non-zero digit: a fraction
	}
	if len(sig)+e > 19 {
		return 0, false // at least 10^19: beyond int64
	}
	u, err := strconv.ParseUint(sig+strings.Repeat("0", e), 10, 64)
	switch {
	case err != nil, !neg && u > math.MaxInt64, neg && u > 1<<63:
		return 0, false
	case neg:
		v = int64(-u) // two's complement: -(1<<63) included
	default:
		v = int64(u)
	}
	if v < lo || v > hi {
		return 0, false
	}
	return v, true
}

const (
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
)
