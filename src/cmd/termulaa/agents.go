package main

// The list of agents on this machine (docs/agents.md): a file for each sender,
// written by `termulaa notify`, and read by the API in agentsapi.go.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const (
	needsYou = "needs"
	finished = "finished"

	agentMessagesMax = 50
	agentBodyMax     = 16 << 10
	agentFileLife    = 7 * 24 * time.Hour
)

// agentView is what the API tells of an agent.
type agentView struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Folder   string         `json:"folder"`
	State    string         `json:"state"`
	At       int64          `json:"at"`
	Last     string         `json:"last"`
	Level    string         `json:"level"`
	Link     string         `json:"link"`
	Reply    string         `json:"reply"`
	CanReply bool           `json:"can_reply"`
	Terminal bool           `json:"terminal"`
	Pane     string         `json:"pane,omitempty"`
	Messages []agentMessage `json:"messages,omitempty"`
}

type agentMessage struct {
	ID    string `json:"id"`
	At    int64  `json:"at"`
	Who   string `json:"who"` // agent or you
	Level string `json:"level"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// Command is one the person is to run, shown to be copied.
	Command string `json:"command,omitempty"`
}

// How an agent is answered.
const (
	byWait     = "wait"     // it waits for the words: ask in ask.go
	byTerminal = "terminal" // they are typed where it runs
	byLink     = "link"     // on a page of its own
	byNone     = "none"
)

// agentFile is an agent as it is kept: what the API tells, and how to reach it.
type agentFile struct {
	agentView
	Named bool   `json:"named,omitempty"` // whoever ran `termulaa notify` gave the name
	Title string `json:"title,omitempty"` // of its Claude Code session, which is its name then
	// Socket is the tmux server its Pane is on: another server has a %0 too.
	Socket string `json:"socket,omitempty"`

	// Question is the id of the one that stands, and Waiter the process that
	// waits for its Answer. Kept is what was said when nothing was asked.
	Question string `json:"question,omitempty"`
	Waiter   int    `json:"waiter,omitempty"`
	Answer   string `json:"answer,omitempty"`
	Kept     string `json:"kept,omitempty"`
}

func agentsDir() string { return filepath.Join(termulaaHome(), "agents") }

// agentPath is an agent's file. A key that does not fit a file name, such as
// "nightly backup", is kept under its hash.
func agentPath(id string) string {
	if !isValidID(id) {
		sum := sha256.Sum256([]byte(id))
		id = "h-" + hex.EncodeToString(sum[:])[:40]
	}
	return filepath.Join(agentsDir(), id+".json")
}

// changeAgent runs do on an agent's file with every other writer kept out. An
// agent not seen before comes empty but for its ID. When do says false nothing
// is written.
func changeAgent(id string, do func(a *agentFile) bool) error {
	if err := os.MkdirAll(agentsDir(), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(agentsDir(), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // and with it the lock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	a, ok := loadAgent(agentPath(id))
	if !ok {
		a = agentFile{agentView: agentView{ID: id}}
	}
	if !do(&a) {
		return nil
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	tmp := agentPath(id) + ".new"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, agentPath(id))
}

func loadAgent(path string) (a agentFile, ok bool) {
	data, err := os.ReadFile(path)
	return a, err == nil && json.Unmarshal(data, &a) == nil
}

// findAgent is an agent that has said something. A file of 0.17 does not say how
// it is answered, and is left until its agent speaks again.
func findAgent(id string) (agentFile, bool) {
	a, ok := loadAgent(agentPath(id))
	return a, ok && a.Reply != ""
}

// listAgents is every agent, newest first. Files of agents that are
// long silent go.
func listAgents() []agentFile {
	entries, _ := os.ReadDir(agentsDir())
	var out []agentFile
	for _, e := range entries {
		path := filepath.Join(agentsDir(), e.Name())
		if filepath.Ext(path) != ".json" {
			continue
		}
		a, ok := loadAgent(path)
		if !ok {
			continue
		}
		info, err := e.Info()
		if err == nil && time.Since(info.ModTime()) > agentFileLife {
			os.Remove(path)
			continue
		}
		if a.Reply != "" {
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out
}

// say adds a message.
func (a *agentFile) say(m agentMessage) {
	m.ID, m.At = generateID(), time.Now().Unix()
	m.Body = clipBytes(m.Body, agentBodyMax)
	a.Messages = append(a.Messages, m)
	if n := len(a.Messages) - agentMessagesMax; n > 0 {
		a.Messages = a.Messages[n:]
	}
	a.At, a.Last, a.Level = m.At, m.Title, m.Level
}

// yours is a message from the person: its first line, and the whole if there is
// more.
func yours(text string) agentMessage {
	text = strings.TrimSpace(text)
	first, _, _ := strings.Cut(text, "\n")
	m := agentMessage{Who: "you", Title: clipRunes(strings.TrimSpace(first), notifyTitleMax)}
	if m.Title != text {
		m.Body = text
	}
	return m
}

// waits says whether a question stands whose command is still there.
func (a *agentFile) waits() bool {
	return a.Question != "" && a.Answer == "" && a.Waiter != 0 && alive(a.Waiter)
}

// keep holds words for the next question.
func (a *agentFile) keep(words string) {
	a.Kept = strings.TrimSpace(a.Kept + "\n" + words)
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
