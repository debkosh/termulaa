package main

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"slices"
	"strings"
)

// agentReach is how a reply gets to an agent at this moment.
type agentReach int

const (
	byNone   agentReach = iota
	byAsk               // its permission hook waits: a no, with the words
	byPane              // typed where it runs
	byListen            // handed over by its Stop hook, now or at its next stop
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

func (a *agentFile) reach(open func(pane, socket string) bool) agentReach {
	switch {
	case !alive(a.PID):
		return byNone
	case a.Ask != nil && a.Dialog.answerable():
		return byAsk
	case a.Dialog != nil:
		return byNone
	case a.Pane != "" && open(a.Pane, a.Socket):
		return byPane
	case a.listening():
		return byListen
	}
	return byNone
}

// view is what the API tells, without the messages.
func (a *agentFile) view(open func(pane, socket string) bool) agentView {
	v := a.agentView
	reach := a.reach(open)
	v.CanReply = reach != byNone
	if reach != byAsk {
		v.Ask = nil
	}
	v.Pane = ""
	if v.Terminal = a.Pane != "" && open(a.Pane, a.Socket); v.Terminal {
		v.Pane = plainPane(a.Pane, a.Socket)
	}
	v.Messages = nil
	return v
}

func registerAgentRoutes(mux *http.ServeMux, mgr *SessionManager) {
	mux.HandleFunc("GET /api/agents", func(w http.ResponseWriter, r *http.Request) {
		open := paneOpen(mgr)
		list := []agentView{}
		for _, a := range listAgents() {
			list = append(list, a.view(open))
		}
		jsonResponse(w, map[string]any{"agents": list})
	})
	mux.HandleFunc("GET /api/agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		a, ok := loadAgent(agentPath(r.PathValue("id")))
		if !ok {
			http.Error(w, "that agent is gone", http.StatusNotFound)
			return
		}
		a.settle()
		v := a.view(paneOpen(mgr))
		v.Messages = a.Messages
		jsonResponse(w, v)
	})
	mux.HandleFunc("POST /api/agents/{id}/reply", func(w http.ResponseWriter, r *http.Request) {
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
		pane, socket, open := "", "", paneOpen(mgr)
		answerAgent(w, r, func(a *agentFile) bool {
			switch a.reach(open) {
			case byAsk:
				a.Dialog.Answer = &agentAnswer{Words: text}
				a.say(working, yours(text))
			case byListen:
				a.keep(text)
				a.say(working, yours(text))
			case byPane:
				pane, socket = a.Pane, a.Socket
				if a.Agent == "" { // Claude Code's own hook tells of a prompt
					a.say(working, yours(text))
				}
			default:
				return false
			}
			return true
		}, "it can only be answered on its own screen now", func() error {
			if pane == "" {
				return nil
			}
			return typeText(mgr, pane, socket, text)
		})
	})
	mux.HandleFunc("POST /api/agents/{id}/terminal", func(w http.ResponseWriter, r *http.Request) {
		a, ok := loadAgent(agentPath(r.PathValue("id")))
		if !ok || !alive(a.PID) {
			http.Error(w, "that agent is gone", http.StatusNotFound)
			return
		}
		tab, err := mgr.terminalTab(a.Pane, a.Socket)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		jsonResponse(w, map[string]string{"tab": tab.ID})
	})
	mux.HandleFunc("POST /api/agents/{id}/answer", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Ask   string `json:"ask"`
			Allow bool   `json:"allow"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		answerAgent(w, r, func(a *agentFile) bool {
			if a.Ask == nil || a.Ask.ID != req.Ask || !a.Dialog.answerable() {
				return false
			}
			a.Dialog.Answer = &agentAnswer{Allow: req.Allow}
			said := "Denied"
			if req.Allow {
				said = "Allowed"
			}
			a.say(working, yours(said))
			return true
		}, "that was answered already", func() error { return nil })
	})
}

// answerAgent runs give on the agent as it stands now, and then do. When give
// says false the answer came too late, for the reason in late.
func answerAgent(w http.ResponseWriter, r *http.Request, give func(a *agentFile) bool, late string, do func() error) {
	id := r.PathValue("id")
	if _, ok := loadAgent(agentPath(id)); !ok {
		http.Error(w, "that agent is gone", http.StatusNotFound)
		return
	}
	given := false
	if err := changeAgent(id, func(a *agentFile) bool {
		a.settle()
		given = give(a)
		return given
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !given {
		http.Error(w, late, http.StatusConflict)
		return
	}
	if err := do(); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(v); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return false
	}
	return true
}
