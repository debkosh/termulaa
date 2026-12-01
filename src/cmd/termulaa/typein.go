package main

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// The phone answers a session by voice or text: POST /api/type with the
// session's tmux pane and the words, which are typed into that pane and
// entered, as if typed at the keyboard (docs/call.md). It gives no more than a
// terminal tab already does, and is reached the same way.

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

func handleType(w http.ResponseWriter, r *http.Request) {
	var req typeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	// One line: a newline would enter a half message.
	text := strings.Join(strings.Fields(req.Text), " ")
	switch {
	case !panePattern.MatchString(req.Pane):
		http.Error(w, "pane must look like %12", http.StatusBadRequest)
	case text == "":
		http.Error(w, "text is empty", http.StatusBadRequest)
	case len(text) > typeTextMax:
		http.Error(w, "text is too long", http.StatusRequestEntityTooLarge)
	default:
		if err := typeInto(req.Pane, text); err != nil {
			http.Error(w, "that pane is gone", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
