//go:build !unix

package agentproc

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
)

// Options configure Start.
type Options struct {
	Argv      []string
	Dir       string
	Title     string
	Stderr    io.Writer
	Handshake time.Duration
	Env       []string
}

// Phase is where the agent process is.
type Phase string

const (
	Starting Phase = "starting"
	Ready    Phase = "ready"
	Working  Phase = "working"
	Asking   Phase = "asking"
	Ended    Phase = "ended"
)

// Agent is not available on this platform: process groups are unix.
type Agent struct{ agentport.Port }

// Start fails: this platform has no process groups to tie the agent to.
func Start(Options) (*Agent, error) {
	return nil, errors.New("agentproc: running an agent process needs unix process groups")
}

func (*Agent) PID() int                                                          { return 0 }
func (*Agent) Status() (Phase, string)                                           { return Ended, "" }
func (*Agent) AgentStatus() (string, string)                                     { return string(Ended), "" }
func (*Agent) Exited() <-chan struct{}                                           { return nil }
func (*Agent) Close() error                                                      { return nil }
func (*Agent) Answer(context.Context, agentport.SessionID, string, string) error { return nil }
