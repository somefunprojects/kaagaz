package testrig

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/ui/agentproc"
)

// The ACP route as dt runs it (cmd/dt -acp): the agent a child process
// behind ui/agentproc, here the fake agent testrig/fakeacp. A real process,
// so a scenario sees a handshake that takes time, a crash, a process group
// that must be gone after the loop closes. Layer B (R30): no display and
// no real agent.

// acpRig is what the "acp" verb set up.
type acpRig struct {
	args     []string // fakeacp's flags
	bin      string   // the built fakeacp
	wait     time.Duration
	n        int
	agents   []*agentproc.Agent
	pidfiles []string // of the agents whose loop was closed
	cur      string   // the open agent's pidfile
	gate     string   // -held: the file whose creation (acp-release) lets the agent answer
}

// acpCmd handles the verbs before open: "acp MODE [FLAG...]" (the fake
// agent's mode and flags: -delay D, -held, -helper, -ignoreterm, -hang) and
// "question-wait DURATION" (ui.Config.QuestionWait); and, in the loop,
// "acp-release": an agent started -held answers from then on. -held is a
// slow start that ends when the scenario says, not after a time, so a
// scenario can see the start under way whatever the machine's load.
func (r *run) acpCmd(cmd string, args []string) error {
	if cmd == "acp-release" {
		if len(args) != 0 || r.acp == nil || r.acp.gate == "" {
			return usage("acp-release takes nothing, after \"acp MODE -held\"")
		}
		return os.WriteFile(r.acp.gate, nil, 0o644)
	}
	if r.sf != nil {
		return usage("%s comes before \"loop\"", cmd)
	}
	switch cmd {
	case "question-wait":
		if len(args) != 1 {
			return usage("question-wait DURATION")
		}
		d, err := time.ParseDuration(args[0])
		if err != nil {
			return usage("question-wait DURATION, not %q", args[0])
		}
		if r.acp == nil {
			r.acp = &acpRig{}
		}
		r.acp.wait = d
		return nil
	}
	if len(args) < 1 {
		return usage("acp ok|ask|crash [-delay D] [-held] [-helper] [-ignoreterm] [-hang]")
	}
	switch args[0] {
	case "ok", "ask", "crash":
	default:
		return usage("acp MODE: ok, ask or crash, not %q", args[0])
	}
	if r.o.Agent != nil {
		return errors.New("acp: the run already has an agent (Options.Agent)")
	}
	if r.acp == nil {
		r.acp = &acpRig{}
	}
	// The rig's own flags (-pidfile) go first and the scenario's are a fixed
	// allowlist with checked values, so a scenario (possibly untrusted, R57)
	// cannot end flag parsing early or name a file for fakeacp to write.
	fl := []string{"-mode", args[0]}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "-helper", "-ignoreterm", "-hang":
			fl = append(fl, args[i])
		case "-held":
			r.acp.gate = filepath.Join(r.dir, "acp-gate") // the rig names the file (R57)
			fl = append(fl, "-gate", r.acp.gate)
		case "-delay":
			if i+1 == len(args) {
				return usage("acp: -delay DURATION")
			}
			d, err := time.ParseDuration(args[i+1])
			if err != nil || d < 0 || d > time.Minute {
				return usage("acp: -delay DURATION (0 to 1m), not %q", args[i+1])
			}
			fl = append(fl, "-delay", d.String())
			i++
		default:
			return usage("acp: flags are -delay D, -held, -helper, -ignoreterm, -hang; not %q", args[i])
		}
	}
	r.acp.args = fl
	bin := filepath.Join(r.dir, "fakeacp")
	out, err := exec.Command("go", "build", "-o", bin, "github.com/somefunprojects/kaagaz/testrig/fakeacp").CombinedOutput()
	if err != nil {
		return fmt.Errorf("building testrig/fakeacp: %v\n%s", err, out)
	}
	r.acp.bin = bin
	return nil
}

// startACP starts the fake agent for an open of the loop on root.
func (r *run) startACP(root string) (agentport.Port, func(), error) {
	a := r.acp
	a.n++
	pidfile := filepath.Join(r.dir, fmt.Sprintf("acp-%d.pids", a.n))
	argv := append([]string{a.bin, "-pidfile", pidfile}, a.args...)
	ag, err := agentproc.Start(agentproc.Options{Argv: argv, Dir: root, Title: "fake", Handshake: 10 * time.Second})
	if err != nil {
		return nil, nil, err
	}
	a.agents = append(a.agents, ag)
	a.cur = pidfile
	return ag, func() {
		ag.Close()
		a.pidfiles = append(a.pidfiles, pidfile)
		a.cur = ""
	}, nil
}

// acpProbe answers the probes of the ACP route:
//
//	question       the pending question as the strip says it ("" for none)
//	tray-note      the tray header's note
//	orphans        processes still alive of the agents whose loop closed
//	               (the fake's pid and its helper's), as "pid pid" or ""
//	agent-procs    how many of the open agent's processes are alive
func (r *run) acpProbe(name string) (string, error) {
	w := r.loop.W
	switch name {
	case "question":
		return w.AgentQuestion(), nil
	case "tray-note":
		return w.TrayNote(), nil
	}
	if r.acp == nil {
		return "", usage("%s needs \"acp MODE\" before the loop", name)
	}
	switch name {
	case "orphans":
		var alive []string
		for _, f := range r.acp.pidfiles {
			for _, pid := range readPids(f) {
				if running(pid) {
					alive = append(alive, strconv.Itoa(pid))
				}
			}
		}
		return strings.Join(alive, " "), nil
	case "agent-procs":
		k := 0
		for _, pid := range readPids(r.acp.cur) {
			if running(pid) {
				k++
			}
		}
		return strconv.Itoa(k), nil
	}
	return "", fmt.Errorf("unknown probe %q", name)
}

// closeACP ends what the loop's close did not (a run that failed before).
func (r *run) closeACP() {
	if r.acp == nil {
		return
	}
	for _, a := range r.acp.agents {
		a.Close()
	}
}

func readPids(file string) []int {
	if file == "" {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var out []int
	for _, f := range strings.Fields(string(data)) {
		if pid, err := strconv.Atoi(f); err == nil && pid > 0 {
			out = append(out, pid)
		}
	}
	return out
}

// running reports whether pid is a live process (a zombie counts as gone:
// its parent, launchd or init after the fake died, reaps it soon).
func running(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	st := strings.TrimSpace(string(out))
	return st != "" && !strings.HasPrefix(st, "Z")
}
