package host

// Linux review 2 (2026-11-20, d-rev2-pane at ba5d305). Finding: ShellFor
// strips CLAUDECODE and CLAUDE_CODE_ENTRYPOINT but not the rest of a
// launching Claude Code session's markers. A harness started from a shell
// inside Claude Code (as the self-test and the review rigs are, and as a
// person running agents does) hands its terminal's shell this session's id,
// its parent's PID, its messaging socket and token, "child session" and
// "attended" flags and AI_AGENT. A `claude` started in
// that terminal is then taken for a child of the launching session (and
// can talk to its socket).
// The person's own configuration (ANTHROPIC_API_KEY, CLAUDE_CONFIG_DIR, an
// EDITOR) must stay.
//
//	cd cmd/miniharness && go test ./internal/host -run ZZLinuxReview2

import (
	"strings"
	"testing"
)

func TestZZLinuxReview2ClaudeSessionStateNotInherited(t *testing.T) {
	session := []string{
		"CLAUDE_CODE_SESSION_ID=0f3d", "CLAUDE_CODE_HOST_SESSION_ID=local_b90d",
		"CLAUDE_CODE_CHILD_SESSION=1", "CLAUDE_CODE_SESSION_ATTENDED=1", "CLAUDE_PID=86318",
		"CLAUDE_CODE_MESSAGING_SOCKET=/tmp/cc-socks/86318.sock", "CLAUDE_CODE_MESSAGING_TOKEN=secret",
		"CLAUDE_CODE_EXECPATH=/x/claude", "CLAUDE_AGENT_SDK_VERSION=0.3", "AI_AGENT=claude-code_agent",
	}
	own := []string{"ANTHROPIC_API_KEY=k", "CLAUDE_CONFIG_DIR=/Users/p/.claude-work", "EDITOR=vi"}
	env := append([]string{"HOME=/Users/p", "PATH=/usr/bin:/bin", "SHELL=/bin/zsh", "CLAUDECODE=1"}, session...)
	env = append(env, own...)
	s := ShellFor("darwin", env, "", "/work", usableOnly("/bin/zsh"))
	for _, kv := range session {
		k, _, _ := strings.Cut(kv, "=")
		if v := lookup(s.Env, k); v != "" {
			t.Errorf("%s=%q: the launching Claude Code session's state reaches the terminal's shell", k, v)
		}
	}
	for _, kv := range own {
		k, v, _ := strings.Cut(kv, "=")
		if got := lookup(s.Env, k); got != v {
			t.Errorf("%s=%q, want the person's %q", k, got, v)
		}
	}
}
