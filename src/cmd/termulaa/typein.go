package main

import (
	"encoding/json"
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

// typeInto is the tmux call, a variable so tests can watch it.
var typeInto = func(pane, text string) error {
	tmux := "tmux"
	if _, err := os.Stat("/opt/homebrew/bin/tmux"); err == nil {
		tmux = "/opt/homebrew/bin/tmux"
	}
	if err := exec.Command(tmux, "send-keys", "-t", pane, "-l", text).Run(); err != nil {
		return err
	}
	return exec.Command(tmux, "send-keys", "-t", pane, "Enter").Run()
}

// enterGap separates the words from Enter: a program that reads both at once
// takes them for a paste, and the Enter for a line in it.
const enterGap = 100 * time.Millisecond

func handleType(w http.ResponseWriter, r *http.Request, mgr *SessionManager) {
	var req typeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	// One line: a newline would enter a half message.
	text := strings.Join(strings.Fields(req.Text), " ")
	switch {
	case !panePattern.MatchString(req.Pane) && !isValidID(req.Pane):
		http.Error(w, "pane must look like %12 or be a session's id", http.StatusBadRequest)
	case text == "":
		http.Error(w, "text is empty", http.StatusBadRequest)
	case len(text) > typeTextMax:
		http.Error(w, "text is too long", http.StatusRequestEntityTooLarge)
	case isValidID(req.Pane):
		sess := mgr.GetSession(req.Pane)
		if sess == nil || !sess.IsAlive() {
			http.Error(w, "that session is gone", http.StatusNotFound)
			return
		}
		sess.WriteInput([]byte(text))
		time.Sleep(enterGap)
		sess.WriteInput([]byte("\r"))
		w.WriteHeader(http.StatusNoContent)
	default:
		if err := typeInto(req.Pane, text); err != nil {
			http.Error(w, "that pane is gone", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
