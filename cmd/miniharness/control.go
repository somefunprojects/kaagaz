package main

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// listenControl makes the socket dt reaches the embedded editor on (as in
// a dt window's terminals): a new path in the user's socket directory, and
// the variables the terminal's shell gets (host.Control). The editor
// serves it (embed.Editor.Serve) once made. Without a socket the control
// still names this workspace, so the terminal's dt is refused by any other
// editor rather than reach it.
func listenControl() (*sock.Listener, host.Control, error) {
	var id [8]byte
	_, _ = rand.Read(id[:])
	ctl := host.Control{
		Session:   "miniharness-" + strconv.Itoa(os.Getpid()) + "-terminal",
		Workspace: "miniharness-" + hex.EncodeToString(id[:]),
	}
	path, err := sock.NewPath()
	if err != nil {
		return nil, ctl, err
	}
	ln, err := sock.Listen(path)
	if err != nil {
		return nil, ctl, err
	}
	ctl.Socket = path
	return ln, ctl, nil
}
