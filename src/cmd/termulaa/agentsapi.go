package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// paneOpen says whether a tmux pane or a termulaa session is there to type into.
// It asks each tmux server once, however many agents there are.
func paneOpen(mgr *SessionManager) func(pane, socket string) bool {
	panes := map[string][]string{}
	return func(pane, socket string) bool {
		if !panePattern.MatchString(pane) {
			s := mgr.GetSession(pane)
			return s != nil && s.IsAlive()
		}
		if _, asked := panes[socket]; !asked {
			out, _ := exec.Command(tmuxPath(), "-S", socket, "list-panes", "-a", "-F", "#{pane_id}").Output()
			panes[socket] = strings.Fields(string(out))
		}
		return slices.Contains(panes[socket], pane)
	}
}

// view is what the API tells, without the messages.
func (a *agentFile) view(open func(pane, socket string) bool) agentView {
	v := a.agentView
	v.Pane, v.Messages = "", nil
	if v.Terminal = a.Pane != "" && open(a.Pane, a.Socket); v.Terminal {
		v.Pane = plainPane(a.Pane, a.Socket)
	}
	v.CanReply = a.Reply == byWait && a.waits() || a.Reply == byTerminal && v.Terminal
	return v
}

func registerAgentRoutes(mux *http.ServeMux, mgr *SessionManager) {
	// of runs do on the agent that a request names.
	of := func(do func(w http.ResponseWriter, r *http.Request, a agentFile)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			a, ok := findAgent(r.PathValue("id"))
			if !ok {
				http.Error(w, "that agent is gone", http.StatusNotFound)
				return
			}
			do(w, r, a)
		}
	}
	mux.HandleFunc("GET /api/agents", func(w http.ResponseWriter, r *http.Request) {
		open := paneOpen(mgr)
		list := []agentView{}
		for _, a := range listAgents() {
			list = append(list, a.view(open))
		}
		jsonResponse(w, map[string]any{"agents": list})
	})
	mux.HandleFunc("GET /api/agents/{id}", of(func(w http.ResponseWriter, r *http.Request, a agentFile) {
		v := a.view(paneOpen(mgr))
		v.Messages = a.Messages
		jsonResponse(w, v)
	}))
	mux.HandleFunc("DELETE /api/agents/{id}", of(func(w http.ResponseWriter, r *http.Request, a agentFile) {
		if err := os.Remove(agentPath(a.ID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/agents/{id}/terminal", of(func(w http.ResponseWriter, r *http.Request, a agentFile) {
		tab, err := mgr.terminalTab(a.Pane, a.Socket)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		jsonResponse(w, map[string]string{"tab": tab.ID})
	}))
	mux.HandleFunc("POST /api/agents/{id}/reply", of(func(w http.ResponseWriter, r *http.Request, a agentFile) {
		var req struct {
			Text string `json:"text"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		text := strings.TrimSpace(req.Text)
		if text == "" {
			http.Error(w, "text is empty", http.StatusBadRequest)
			return
		}
		if len(text) > typeTextMax {
			http.Error(w, "text is too long", http.StatusRequestEntityTooLarge)
			return
		}
		if a.Reply == byTerminal {
			if err := typeText(mgr, a.Pane, a.Socket, text); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
		}
		status, late := http.StatusNoContent, ""
		if err := changeAgent(a.ID, func(a *agentFile) bool {
			switch {
			case a.Reply == byTerminal:
			case a.Reply == byLink:
				late = "it is answered on its own page"
			case a.Reply == byNone:
				late = "it takes no answer"
			case a.waits():
				a.Answer = text
			case a.State == needsYou:
				late = "it stopped waiting"
			default:
				a.keep(text)
				status = http.StatusAccepted
			}
			if late != "" {
				return false
			}
			a.say(yours(text))
			a.State = finished
			return true
		}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if late != "" {
			http.Error(w, late, http.StatusConflict)
			return
		}
		w.WriteHeader(status)
	}))
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(v); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return false
	}
	return true
}
