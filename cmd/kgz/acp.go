//go:build darwin || cgo

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/ui/agentproc"
)

// acpAgent is the agent of `dt -acp "CMD"`: CMD run as dt's child process,
// speaking ACP on its stdin and stdout (ui/agentproc), started on the
// working tree once dt knows it. Its lifetime is dt's: every exit path of
// dt calls close (the window's OnClose, the signal handler, the return of
// runLoop), which ends the agent's process group.
type acpAgent struct {
	argv []string

	mu     sync.Mutex
	a      *agentproc.Agent
	log    *os.File
	closed bool
}

// newACPAgent reads the -acp command line ("" = none). Words are split on
// blanks; a word with blanks in it needs a wrapper script.
func newACPAgent(cmdline string) (*acpAgent, error) {
	argv := strings.Fields(cmdline)
	if len(argv) == 0 {
		return nil, errors.New(`-acp takes the agent's command, e.g. -acp "opencode acp"`)
	}
	return &acpAgent{argv: argv}, nil
}

// start runs the agent on root (once) and returns the Port in front of it.
// The handshake goes on in the background; the strip says "starting" until
// it is done.
func (g *acpAgent) start(root string) (agentport.Port, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, errors.New("kgz is exiting")
	}
	if g.a != nil {
		return g.a, nil
	}
	if c, err := comments.Canonical(root); err == nil {
		root = c
	}
	var logPath string
	if dir, err := os.UserCacheDir(); err == nil {
		// one log per working tree (a second dt on it is refused anyway)
		sum := sha256.Sum256([]byte(root))
		logPath = filepath.Join(dir, "kaagaz", "agent-"+filepath.Base(root)+"-"+hex.EncodeToString(sum[:4])+".log")
		if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err == nil {
			g.log, _ = os.Create(logPath)
		}
	}
	o := agentproc.Options{Argv: g.argv, Dir: root, Title: filepath.Base(g.argv[0])}
	if g.log != nil {
		o.Stderr = g.log
	}
	a, err := agentproc.Start(o)
	if err != nil {
		if g.log != nil {
			g.log.Close()
		}
		return nil, err
	}
	g.a = a
	where := ""
	if g.log != nil {
		where = "; its stderr goes to " + logPath
	}
	fmt.Fprintf(os.Stderr, "kgz: agent %s started (pid %d) in %s%s\n", display.SafeLine(strings.Join(g.argv, " ")), a.PID(), root, where)
	return a, nil
}

// close ends the agent and its process group, and waits for it. Safe to
// call more than once and from any goroutine.
func (g *acpAgent) close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.closed = true
	a, log := g.a, g.log
	g.a, g.log = nil, nil
	g.mu.Unlock()
	if a != nil {
		a.Close()
	}
	if log != nil {
		log.Close()
	}
}
