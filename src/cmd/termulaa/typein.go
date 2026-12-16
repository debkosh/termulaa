package main

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// The phone answers a session by voice or text: POST /api/type with where the
// session runs (its tmux pane, or its termulaa session's id) and the words,
// which are typed there and entered, as if typed at the keyboard
// (docs/call.md). It gives no more than a terminal tab already does, and is
// reached the same way.

// sessionEnv tells a program its own termulaa session's id, as $TMUX_PANE does
// its pane.
const sessionEnv = "TERMULAA_SESSION"

// replyPane is where an answer to this process is to be typed, or "".
func replyPane() string {
	if p := os.Getenv("TMUX_PANE"); p != "" {
		return p
	}
	return os.Getenv(sessionEnv)
}

const typeTextMax = 4000

var panePattern = regexp.MustCompile(`^%[0-9]+$`)

type typeRequest struct {
	Pane string `json:"pane"`
	Text string `json:"text"`
}

func tmuxPath() string {
	if _, err := os.Stat("/opt/homebrew/bin/tmux"); err == nil {
		return "/opt/homebrew/bin/tmux"
	}
	return "tmux"
}

// typeInto is the tmux call, a variable so tests can watch it.
var typeInto = func(pane, text string) error {
	tmux := tmuxPath()
	if err := exec.Command(tmux, "send-keys", "-t", pane, "-l", text).Run(); err != nil {
		return err
	}
	return exec.Command(tmux, "send-keys", "-t", pane, "Enter").Run()
}

// enterGap separates the words from Enter: a program that reads both at once
// takes them for a paste, and the Enter for a line in it.
const enterGap = 100 * time.Millisecond

var errPaneGone = errors.New("its terminal is gone")

// typeText types a line where an agent runs, and enters it.
func typeText(mgr *SessionManager, pane, text string) error {
	// One line: a newline would enter a half message.
	text = strings.Join(strings.Fields(text), " ")
	if panePattern.MatchString(pane) {
		if typeInto(pane, text) != nil {
			return errPaneGone
		}
		return nil
	}
	sess := mgr.GetSession(pane)
	if sess == nil || !sess.IsAlive() {
		return errPaneGone
	}
	sess.WriteInput([]byte(text))
	time.Sleep(enterGap)
	sess.WriteInput([]byte("\r"))
	return nil
}

func handleType(w http.ResponseWriter, r *http.Request, mgr *SessionManager) {
	var req typeRequest
	if !readJSON(w, r, &req) {
		return
	}
	switch {
	case !panePattern.MatchString(req.Pane) && !isValidID(req.Pane):
		http.Error(w, "pane must look like %12 or be a session's id", http.StatusBadRequest)
	case strings.TrimSpace(req.Text) == "":
		http.Error(w, "text is empty", http.StatusBadRequest)
	case len(req.Text) > typeTextMax:
		http.Error(w, "text is too long", http.StatusRequestEntityTooLarge)
	default:
		if err := typeText(mgr, req.Pane, req.Text); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
