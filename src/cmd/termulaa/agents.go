package main

// The list of agents on this machine (docs/agents.md): a file for each session,
// written by Claude Code's hooks and by `termulaa notify`, both short processes,
// and read by the API in agentsapi.go.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"time"
)

const (
	needsYou = "needs"
	working  = "working"
	finished = "finished"

	agentMessagesMax = 50
	agentBodyMax     = 16 << 10
	agentFileLife    = 7 * 24 * time.Hour
)

// agentView is what the API tells of an agent.
type agentView struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Agent    string         `json:"agent"`
	Folder   string         `json:"folder"`
	State    string         `json:"state"`
	At       int64          `json:"at"`
	Last     string         `json:"last"`
	Level    string         `json:"level"`
	Link     string         `json:"link"`
	CanReply bool           `json:"can_reply"`
	Terminal bool           `json:"terminal"`
	Pane     string         `json:"pane,omitempty"`
	Ask      *agentAsk      `json:"ask,omitempty"`
	Messages []agentMessage `json:"messages,omitempty"`
}

type agentAsk struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

type agentMessage struct {
	ID    string `json:"id"`
	At    int64  `json:"at"`
	Who   string `json:"who"` // agent or you
	Level string `json:"level"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// agentFile is an agent as it is kept: what the API tells, and how to reach it.
type agentFile struct {
	agentView
	Named bool   `json:"named,omitempty"` // whoever ran `termulaa notify` gave the name
	Title string `json:"title,omitempty"` // the session's own, which is its name then
	PID   int    `json:"pid,omitempty"`   // the agent's process, if known
	// Socket is the tmux server its Pane is on: another server has a %0 too.
	Socket string `json:"socket,omitempty"`

	Dialog *agentDialog `json:"dialog,omitempty"`
	// Transcript is where Claude Code writes the session down.
	Transcript string `json:"transcript,omitempty"`
	// Reply is what was said to a session without a terminal and not handed over
	// yet. Listener is the hook that waits for it since the session stopped, and
	// Listens says that the session works and its next stop starts one.
	Reply    string `json:"reply,omitempty"`
	Listener int    `json:"listener,omitempty"`
	Listens  bool   `json:"listens,omitempty"`
}

// agentDialog is a question the agent has open on its own screen. Nothing may be
// typed there meanwhile: Enter would choose an answer.
type agentDialog struct {
	Transcript string          `json:"transcript"`
	Size       int64           `json:"size"`            // of the transcript when the dialog opened
	Tool       string          `json:"tool,omitempty"`  // what it asks permission for
	Input      json.RawMessage `json:"input,omitempty"` // and with what
	Hook       int             `json:"hook,omitempty"`  // the hook waiting for an answer from here
	Answer     *agentAnswer    `json:"answer,omitempty"`
}

type agentAnswer struct {
	Allow bool   `json:"allow"`
	Words string `json:"words"`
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

func dropAgent(id string) error {
	if err := os.Remove(agentPath(id)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// listAgents is every agent as it stands now, newest first. Files of agents that
// are gone, or long silent, go.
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
		if err == nil && time.Since(info.ModTime()) > agentFileLife || !alive(a.PID) {
			os.Remove(path)
			continue
		}
		a.settle()
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out
}

// say adds a message and what it makes of the agent.
func (a *agentFile) say(state string, m agentMessage) {
	if m.ID == "" {
		m.ID = generateID()
	}
	m.At = time.Now().Unix()
	m.Body = clipBytes(m.Body, agentBodyMax)
	a.Messages = append(a.Messages, m)
	if n := len(a.Messages) - agentMessagesMax; n > 0 {
		a.Messages = a.Messages[n:]
	}
	a.State, a.At, a.Last, a.Level = state, m.At, m.Title, m.Level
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

// settle brings up to date what no hook tells: a dialog answered at the
// computer, a turn stopped there with Escape, and a session renamed.
func (a *agentFile) settle() {
	a.retitle()
	if a.Dialog != nil && a.Dialog.over() {
		a.Dialog, a.Ask, a.State = nil, nil, working
	}
	if a.State == working && interrupted(a.Transcript) {
		a.State = finished
	}
}

// retitle names a session by its title. A hook is given it only with a prompt; a
// rename since then is in the transcript.
func (a *agentFile) retitle() {
	if t := transcriptTitle(a.Transcript); t != "" {
		a.Title = t
	}
	if a.Title != "" {
		a.Name = a.Title
	}
}

// answerable says whether the dialog that is open can be answered from here: its
// hook is there, and has no answer yet.
func (d *agentDialog) answerable() bool {
	return d != nil && d.Answer == nil && d.Hook != 0 && alive(d.Hook)
}

// listening says whether a reply is handed over: by the hook that waits for one,
// or by the next to start. A turn stopped with Escape starts none.
func (a *agentFile) listening() bool {
	return a.Listener != 0 && alive(a.Listener) || a.Listens && !interrupted(a.Transcript)
}

// keep holds words for the hook that hands them over.
func (a *agentFile) keep(words string) {
	if a.Reply != "" {
		words = a.Reply + "\n\n" + words
	}
	a.Reply = words
}

// alive says whether a process is there. One that is not known, 0, may be.
func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// ── What the transcript says ───────────────────────────────────────────────

// transcriptTail bounds how much of a transcript is read back.
const transcriptTail = 1 << 20

type transcriptEntry struct {
	Type    string `json:"type"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	end int64 // where in the file the entry ends
}

type transcriptPart struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
}

// readTranscript is what was said from an offset on, as far as it can be read.
func readTranscript(path string, from int64) []transcriptEntry {
	data, err := readFrom(path, from)
	if err != nil {
		return nil
	}
	var out []transcriptEntry
	for at := max(from, 0); len(data) > 0; {
		line, rest, _ := bytes.Cut(data, []byte("\n"))
		at += int64(len(data) - len(rest))
		data = rest
		e := transcriptEntry{end: at}
		if json.Unmarshal(line, &e) == nil && (e.Type == "user" || e.Type == "assistant") {
			out = append(out, e)
		}
	}
	return out
}

func readFrom(path string, from int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	from = max(from, 0)
	data := make([]byte, max(info.Size()-from, 0))
	n, err := f.ReadAt(data, from)
	if n == len(data) {
		err = nil
	}
	return data[:n], err
}

func (e transcriptEntry) parts() (parts []transcriptPart) {
	_ = json.Unmarshal(e.Message.Content, &parts) // a prompt's content is a string
	return parts
}

func fileSize(path string) int64 {
	if fi, err := os.Stat(path); err == nil {
		return fi.Size()
	}
	return 0
}

// over says whether the dialog was answered at the computer, which only the
// transcript tells: the tool it asked about has its result there. Other tools of
// the same turn finish meanwhile, so it has to be that one's.
func (d *agentDialog) over() bool {
	if d.Tool == "" {
		return wentOn(d.Transcript, d.Size)
	}
	if fileSize(d.Transcript) == d.Size {
		return false
	}
	var asked any
	_ = json.Unmarshal(d.Input, &asked)
	uses := map[string]bool{}
	for _, e := range readTranscript(d.Transcript, d.Size-transcriptTail) {
		for _, p := range e.parts() {
			switch {
			case p.Type == "tool_use" && p.Name == d.Tool:
				var input any
				_ = json.Unmarshal(p.Input, &input)
				uses[p.ID] = reflect.DeepEqual(input, asked)
			case p.Type == "tool_result" && uses[p.ToolUseID] && e.end > d.Size:
				return true
			}
		}
	}
	return false
}

// transcriptTitle is the title last given to the session, with /rename for one,
// or "" if there is none. Claude Code repeats it there as the session goes on.
func transcriptTitle(transcript string) string {
	data, _ := readFrom(transcript, fileSize(transcript)-transcriptTail)
	at := bytes.LastIndex(data, []byte(`{"type":"custom-title",`))
	if at < 0 {
		return ""
	}
	var line struct {
		Title string `json:"customTitle"`
	}
	_ = json.NewDecoder(bytes.NewReader(data[at:])).Decode(&line)
	return line.Title
}

// interrupted says whether the last thing in a transcript is that the person
// stopped the turn.
func interrupted(transcript string) bool {
	entries := readTranscript(transcript, fileSize(transcript)-transcriptTail)
	if len(entries) == 0 {
		return false
	}
	for _, p := range entries[len(entries)-1].parts() {
		if strings.HasPrefix(p.Text, "[Request interrupted by user") {
			return true
		}
	}
	return false
}
