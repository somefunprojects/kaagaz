// Command fakeacp is a fake ACP agent for the scenarios of dt's ACP route
// (testdata/scenarios/acp-*.txt; ui/agentproc): it speaks the agent side of
// ACP v1 on stdin and stdout with agentport/acp/acptest and does with each
// prompt what -mode says. It is a real child process, so the scenarios see
// what dt sees of one: a handshake that takes time, a crash, a process
// group to end.
//
//	fakeacp [-mode ok|ask|crash] [-delay D] [-gate F] [-helper] [-pidfile F] [-ignoreterm] [-hang]
//
// Modes, per prompt (FILE is the first file the prompt links):
//
//	ok     reports reading FILE, says "done", ends the turn.
//	ask    reports reading FILE at line 1, then a pending edit of FILE at
//	       line 21, asks permission for the edit by its tool call id alone
//	       (allow once, always allow, reject), and on "allow once" appends
//	       a line to FILE; says what it did; ends the turn.
//	crash  reports reading FILE, writes a line on stderr, exits with 3.
//
// -helper starts a helper process (sleep) in its process group, as real
// agents start language servers; -pidfile writes its own pid and the
// helper's, one per line, so a test can check that both are gone.
// -ignoreterm and -hang (it stays when its stdin closes) make it an agent
// only SIGKILL ends.
package main

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/acp/acptest"
)

func main() {
	mode := flag.String("mode", "ok", "ok, ask or crash")
	delay := flag.Duration("delay", 0, "wait this long before answering anything (a slow start)")
	helper := flag.Bool("helper", false, "start a helper process in the group")
	pidfile := flag.String("pidfile", "", "write the pids of this process and its helper here")
	ignoreTerm := flag.Bool("ignoreterm", false, "ignore SIGTERM (only SIGKILL ends it)")
	hang := flag.Bool("hang", false, "do not exit when stdin closes")
	gate := flag.String("gate", "", "after -delay, answer nothing until this file exists (a slow start the scenario ends: acp-release)")
	flag.Parse()
	if *ignoreTerm {
		signal.Ignore(syscall.SIGTERM)
	}
	pids := fmt.Sprintf("%d\n", os.Getpid())
	if *helper {
		h := exec.Command("sleep", "600")
		if err := h.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "fakeacp: helper:", err)
			os.Exit(1)
		}
		pids += fmt.Sprintf("%d\n", h.Process.Pid)
	}
	if *pidfile != "" {
		if err := os.WriteFile(*pidfile+".tmp", []byte(pids), 0o644); err == nil {
			os.Rename(*pidfile+".tmp", *pidfile)
		}
	}
	time.Sleep(*delay)
	if *gate != "" {
		for end := time.Now().Add(5 * time.Minute); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if _, err := os.Stat(*gate); err == nil {
				break
			}
		}
	}
	p := acptest.New(os.Stdin, os.Stdout)
	p.Handler = func(t *acptest.Turn) { turn(t, *mode) }
	p.Serve()
	if *hang {
		for {
			time.Sleep(time.Hour)
		}
	}
}

func turn(t *acptest.Turn, mode string) {
	file := ""
	if len(t.Prompt.Links) > 0 {
		if u, err := url.Parse(t.Prompt.Links[0]); err == nil {
			file = u.Path
		}
	}
	base := filepath.Base(file)
	switch mode {
	case "crash":
		t.ToolCall("Read "+base, "read", "in_progress", file, 1)
		time.Sleep(50 * time.Millisecond)
		fmt.Fprintln(os.Stderr, "fakeacp: crashing on purpose")
		os.Exit(3)
	case "ask":
		// the last place reported is not the request's: the strip names the
		// request's own file (Question.Files, from the edit's tool call)
		t.ToolCallAt("read-1", "Read "+base, "read", "completed", acptest.Location{Path: file, Line: 1})
		t.ToolCallAt("edit-1", "Edit "+base, "edit", "pending", acptest.Location{Path: file, Line: 21})
		res, ok := t.Peer.Call("session/request_permission", map[string]any{"sessionId": t.Prompt.SessionID,
			"toolCall": map[string]any{"toolCallId": "edit-1"},
			"options": []map[string]any{
				{"optionId": "once", "name": "Allow once", "kind": "allow_once"},
				{"optionId": "always", "name": "Always allow", "kind": "allow_always"},
				{"optionId": "no", "name": "Reject", "kind": "reject_once"},
			}})
		if !ok {
			return
		}
		chosen := string(res)
		if strings.Contains(chosen, `"optionId":"once"`) && strings.Contains(chosen, `"selected"`) {
			f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
			if err == nil {
				fmt.Fprintln(f, "// edited with permission")
				f.Close()
			}
			t.Say("edited " + base + " with your permission")
		} else {
			t.Say("not allowed: " + base + " is unchanged (" + chosen + ")")
		}
		t.End("end_turn")
	default:
		t.ToolCall("Read "+base, "read", "completed", file, 1)
		t.Say("done")
		t.End("end_turn")
	}
}
