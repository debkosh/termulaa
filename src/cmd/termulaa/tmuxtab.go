package main

import (
	"errors"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// "Open terminal" on an agent (docs/agents.md): the tab that shows where it
// runs. For tmux that is a tab with a tmux client in it, one for each tmux
// session, which goes when its client does.

// attachWait bounds how long a new client may take to attach.
const attachWait = 5 * time.Second

func tmuxSays(socket string, args ...string) (string, error) {
	out, err := exec.Command(tmuxPath(), append([]string{"-S", socket}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

// terminalTab is the tab that shows a pane, opened if there is none.
func (m *SessionManager) terminalTab(pane, socket string) (*Tab, error) {
	if !panePattern.MatchString(pane) {
		if s := m.GetSession(pane); s != nil && s.IsAlive() {
			if tab := m.tabOf(pane); tab != nil {
				return tab, nil
			}
		}
		return nil, errPaneGone
	}
	m.tmuxMu.Lock()
	defer m.tmuxMu.Unlock()
	where, err := tmuxSays(socket, "display-message", "-p", "-t", pane, "#{session_id} #{window_id} #{session_name}")
	ids := strings.SplitN(where, " ", 3)
	if err != nil || len(ids) < 3 {
		return nil, errPaneGone
	}
	session, window, name := ids[0], ids[1], ids[2]
	if _, err := tmuxSays(socket, "select-window", "-t", session+":"+window, ";", "select-pane", "-t", pane); err != nil {
		return nil, errPaneGone
	}
	if tab := m.attachedTab(session, socket); tab != nil {
		return tab, nil
	}

	s, err := m.attachTmux(session, socket)
	if err != nil {
		return nil, err
	}
	tab := m.addTab(name, s)
	go m.closeWithTmux(s)
	for until := time.Now().Add(attachWait); time.Now().Before(until) && s.IsAlive(); time.Sleep(50 * time.Millisecond) {
		if m.attachedTab(session, socket) != nil {
			return tab, nil
		}
	}
	m.DeleteTab(tab.ID)
	return nil, errors.New("tmux does not show it")
}

// tabOf is the tab with a session in it, or nil.
func (m *SessionManager) tabOf(sessionID string) *Tab {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, tab := range m.tabs {
		if tab.HasSession(sessionID) {
			return tab
		}
	}
	return nil
}

// attachedTab is the tab whose tmux client shows a tmux session now. tmux is
// asked, as a client can be switched to another session.
func (m *SessionManager) attachedTab(session, socket string) *Tab {
	clients, _ := tmuxSays(socket, "list-clients", "-t", session, "-F", "#{client_pid}")
	for _, client := range strings.Fields(clients) {
		pid, _ := strconv.Atoi(client)
		m.mu.RLock()
		id := ""
		for _, s := range m.sessions {
			if s.Tmux && s.pid == pid && s.IsAlive() {
				id = s.ID
			}
		}
		m.mu.RUnlock()
		if tab := m.tabOf(id); tab != nil {
			return tab
		}
	}
	return nil
}

func (m *SessionManager) attachTmux(session, socket string) (*Session, error) {
	id, cwd := generateID(), m.defaultSessionCWD()
	cols, rows := m.defaultSessionSize()
	cmd := exec.Command(tmuxPath(), "-u", "-S", socket, "attach-session", "-t", session)
	s, err := startSession(id, cmd, "", m.shell, cwd, cols, rows, "", 0, m.scrollbackBytes(), nil)
	if err != nil {
		return nil, err
	}
	s.Tmux, s.Command = true, strings.Join(cmd.Args, " ")
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	return s, nil
}

// closeWithTmux waits until a tmux client ends and takes its pane away, and the
// tab with it unless the person split it.
func (m *SessionManager) closeWithTmux(s *Session) {
	<-s.Done()
	tab := m.tabOf(s.ID)
	if tab == nil {
		return
	}
	m.mu.RLock()
	split := len(tab.SessionIDs()) > 1
	m.mu.RUnlock()
	if !split {
		m.DeleteTab(tab.ID)
		return
	}
	layout, err := m.ClosePane(tab.ID, s.ID)
	if err != nil {
		log.Printf("manager: closing the pane of tmux client %s: %v", s.ID, err)
		return
	}
	m.BroadcastTabEvent(tab.ID, map[string]any{"type": "pane_closed", "id": s.ID, "layout": layout})
}
