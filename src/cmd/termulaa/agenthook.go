package main

// What Claude Code's hooks tell the list of agents, and how an answer gets back
// to a session from the website or the phone: the permission hook waits for one
// beside the dialog on its own screen, and a background Stop hook waits for a
// reply when there is no terminal to type it into. See docs/agents.md.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// answerPoll is how often a waiting hook looks for its answer.
const answerPoll = 250 * time.Millisecond

// wakeSession is the exit code with which a hook with asyncRewake wakes its
// session, which then reads what the hook said on stderr.
const wakeSession = 2

// notTyped is a prompt that the person did not give: background work that is
// done, a reply that `termulaa notify listen` handed over, or a message from
// another session.
var notTyped = regexp.MustCompile(`^<(task-notification|cross-session-message)[ >]`)

// pasteMarks are the lines Claude Code puts around what was pasted.
var pasteMarks = regexp.MustCompile(`(?m)^</?pasted_content id="[^"]*">\n?`)

// tellAgents writes down what a hook said. For a permission that can be answered
// from here it returns the ask's id, and the hook then waits for it.
func (in hookInput) tellAgents() (askID string, err error) {
	if in.Event == "SessionEnd" {
		return "", dropAgent(in.SessionID)
	}
	err = changeAgent(in.SessionID, func(a *agentFile) bool {
		in.describe(a)
		a.settle()
		switch in.Event {
		case "UserPromptSubmit":
			a.State, a.Dialog, a.Ask, a.Listener = working, nil, nil, 0
			_, current := hooksInstalled()
			a.Listens = current && attended() && a.Pane == ""
			if !notTyped.MatchString(in.Prompt) {
				a.say(working, yours(pasteMarks.ReplaceAllString(in.Prompt, "")))
			}
		case "PermissionRequest":
			askID = in.askPermission(a)
		case "Notification":
			if a.Dialog != nil {
				return false // its PermissionRequest said more
			}
			a.Dialog = &agentDialog{Transcript: in.Transcript, Size: fileSize(in.Transcript)}
			a.say(needsYou, agentMessage{Who: "agent", Level: "decision", Title: clipRunes(in.Message, notifyTitleMax)})
		case "Stop":
			asked := a.State == needsYou // by `termulaa notify`, during this turn
			a.Dialog, a.Ask = nil, nil
			m := stopMessage(in.LastMessage)
			state := finished
			switch {
			case m.Level == "decision" || asked:
				state = needsYou
			case len(in.Background) > 0:
				state = working
			}
			if m.Title == "" {
				a.State = state
				break
			}
			if m.Level == "info" { // to be read rather than heard, so with its code
				m.Title = clipRunes(sentences(in.LastMessage)[0], notifyTitleMax)
			}
			a.say(state, agentMessage{Who: "agent", Level: m.Level, Title: m.Title, Body: strings.TrimSpace(in.LastMessage)})
		default:
			return false
		}
		return true
	})
	return askID, err
}

// describe says which session it is and where it runs.
func (in hookInput) describe(a *agentFile) {
	if !a.Named {
		a.Name = defaultFrom()
	}
	if in.Title != "" {
		a.Title = in.Title
	}
	a.Agent, a.Folder, a.Transcript = "Claude Code", in.CWD, in.Transcript
	a.Pane, a.Socket = replyPane()
	a.PID, _ = strconv.Atoi(os.Getenv("CLAUDE_PID"))
}

// attended says whether a person sits at this session. Nobody does at a script's
// `claude -p`, which would wait for our hooks before it ends, and neither may a
// program of the Agent SDK be kept waiting.
func attended() bool {
	return os.Getenv("CLAUDE_CODE_SESSION_ATTENDED") == "1" && !strings.HasPrefix(os.Getenv("CLAUDE_CODE_ENTRYPOINT"), "sdk-")
}

// askPermission records the dialog the session opens, and returns the ask's id
// if it can be answered from here.
func (in hookInput) askPermission(a *agentFile) string {
	title, detail, yesOrNo := in.permission()
	// Claude Code opens a subagent's dialog only when its hooks are done, so
	// waiting would keep it from the person at the computer.
	waits := yesOrNo && in.AgentID == "" && attended()
	m := agentMessage{ID: generateID(), Who: "agent", Level: "decision", Title: title, Body: detail}
	if !waits && a.Dialog.answerable() {
		a.say(needsYou, m)
		return ""
	}
	transcript := in.Transcript
	if in.AgentID != "" {
		transcript = filepath.Join(strings.TrimSuffix(transcript, ".jsonl"), "subagents", "agent-"+in.AgentID+".jsonl")
	}
	a.say(needsYou, m)
	a.Ask, a.Dialog = nil, &agentDialog{Transcript: transcript, Size: fileSize(transcript), Tool: in.Tool, Input: in.ToolInput}
	if !waits {
		return ""
	}
	a.Dialog.Hook = os.Getpid()
	a.Ask = &agentAsk{ID: m.ID, Title: title, Detail: detail}
	return m.ID
}

// permission says what a session wants to do, and with what. Some dialogs are a
// choice of their own rather than a yes or no.
func (in hookInput) permission() (title, detail string, yesOrNo bool) {
	var input struct {
		Command     string `json:"command"`
		Description string `json:"description"`
		File        string `json:"file_path"`
		Notebook    string `json:"notebook_path"`
		URL         string `json:"url"`
		Plan        string `json:"plan"`
		Questions   []struct {
			Question string `json:"question"`
			Options  []struct {
				Label string `json:"label"`
			} `json:"options"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(in.ToolInput, &input)
	switch {
	case in.Tool == "AskUserQuestion" && len(input.Questions) > 0:
		q := input.Questions[0]
		var options []string
		for _, o := range q.Options {
			options = append(options, "- "+o.Label)
		}
		return clipRunes(q.Question, notifyTitleMax), strings.Join(options, "\n"), false
	case in.Tool == "ExitPlanMode":
		return "Wants to start on its plan", input.Plan, true
	case input.Command != "":
		title = "Wants to run a command"
		if input.Description != "" {
			title = clipRunes(title+": "+input.Description, notifyTitleMax)
		}
		return title, input.Command, true
	case in.Tool == "Read":
		return "Wants to read a file", input.File, true
	case input.File != "":
		return "Wants to change a file", input.File, true
	case input.Notebook != "":
		return "Wants to change a notebook", input.Notebook, true
	case input.URL != "":
		return "Wants to open a web page", input.URL, true
	}
	return clipRunes("Wants to use "+in.Tool, notifyTitleMax), string(in.ToolInput), true
}

// answerPermission waits beside the dialog until somebody answers, here or
// there, and hands Claude Code an answer from here.
func (in hookInput) answerPermission(ask string, stdout io.Writer) error {
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	mine := func(a *agentFile) bool { return a.Ask != nil && a.Ask.ID == ask }
	for size := int64(0); ; {
		select {
		case <-stopped:
			// Out of time, or Escape there. If the dialog still stands, only the
			// person at the computer can answer it now.
			return changeAgent(in.SessionID, func(a *agentFile) bool {
				if !mine(a) {
					return false
				}
				a.Ask, a.Dialog.Hook = nil, 0
				return true
			})
		case <-time.After(answerPoll):
		}
		a, ok := loadAgent(agentPath(in.SessionID))
		if !ok || !mine(&a) || !alive(a.PID) {
			return nil
		}
		now := fileSize(a.Dialog.Transcript)
		if a.Dialog.Answer == nil && now == size {
			continue
		}
		size = now
		var answer *agentAnswer
		if err := changeAgent(in.SessionID, func(a *agentFile) bool {
			if !mine(a) {
				return false
			}
			answer = a.Dialog.Answer
			a.settle()
			if answer == nil {
				return a.Ask == nil
			}
			a.Ask, a.Dialog, a.State = nil, nil, working
			return true
		}); err != nil || answer != nil {
			if err == nil {
				err = json.NewEncoder(stdout).Encode(in.decision(*answer))
			}
			return err
		}
	}
}

// decision is an answer as Claude Code takes it from a PermissionRequest hook.
func (in hookInput) decision(answer agentAnswer) map[string]any {
	d := map[string]any{"behavior": "allow"}
	switch {
	case answer.Allow && in.Tool == "ExitPlanMode":
		d["updatedInput"] = in.ToolInput // it wants its input back with a yes
	case !answer.Allow && answer.Words != "":
		d = map[string]any{"behavior": "deny", "message": "The user did not allow this, and replied:\n" + answer.Words}
	case !answer.Allow:
		d = map[string]any{"behavior": "deny", "message": "The user did not allow this."}
	}
	return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": d}}
}

// runNotifyListen is the background Stop hook. It waits for a reply from the
// website or the phone, and wakes the session with it. With a terminal
// replies are typed there instead.
func runNotifyListen(stdin io.Reader, stderr io.Writer) int {
	var in hookInput
	if err := json.NewDecoder(stdin).Decode(&in); err != nil || !isValidID(in.SessionID) {
		fmt.Fprintln(stderr, "termulaa: notify listen is for Claude Code to run, with a hook's JSON on stdin")
		return exitUsage
	}
	if pane, _ := replyPane(); pane != "" || !attended() {
		return 0
	}
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	me := os.Getpid()
	if err := changeAgent(in.SessionID, func(a *agentFile) bool {
		in.describe(a)
		a.Listener, a.Listens = me, false
		return true
	}); err != nil {
		return 1
	}
	for over := false; ; {
		select {
		case <-stopped: // its time is over, or the session
			over = true
		case <-time.After(answerPoll):
		}
		a, ok := loadAgent(agentPath(in.SessionID))
		if !ok || a.Listener != me || !alive(a.PID) {
			return 0
		}
		if a.Reply == "" && !over {
			continue
		}
		var words string
		if err := changeAgent(in.SessionID, func(a *agentFile) bool {
			if a.Listener != me {
				return false
			}
			words, a.Listener, a.Reply = a.Reply, 0, ""
			a.Listens = words != "" // it works again
			return true
		}); err != nil || words == "" {
			return 0
		}
		fmt.Fprintf(stderr, "The user replied from another device:\n%s\n", words)
		return wakeSession
	}
}
