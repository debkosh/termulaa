package main

// A question whose answer is waited for: `termulaa notify -reply wait`, and the
// same through `termulaa mcp`. The asking process writes it in the list and looks
// there until the API has put an answer beside it (docs/agents.md).

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
)

// answerPoll is how often a waiting process looks for its answer.
const answerPoll = 250 * time.Millisecond

var errStopped = errors.New("stopped waiting")

// ask tells of m and waits for what the person says. warn hears what went wrong
// on the way without ending it. after tells the phones, once the answer is there,
// that the question is over: it takes a moment, which the answer need not.
func (m notifyMessage) ask(ctx context.Context, body string, named bool, warn func(error)) (answer string, after func(), err error) {
	if loadRCState().Token == "" {
		return "", nil, errors.New("an answer comes through a termulaa server, and this machine is not paired with one: add it from the server's Terminals page")
	}
	question := generateID()
	kept, err := m.tellAgents(body, named, question)
	if err != nil || kept != "" {
		return kept, func() {}, err
	}
	told := sendNotify(m)
	if told != nil {
		warn(errors.New("no phone was told, and the website can answer: " + told.Error()))
	}
	after = func() {
		if told != nil {
			return
		}
		if err := sendNotify(notifyMessage{V: 1, Cancel: m.Key}); err != nil {
			warn(err)
		}
	}
	answer, err = awaitAnswer(ctx, m.Key, question)
	if errors.Is(err, errRemoved) {
		after()
	}
	return answer, after, err
}

var errRemoved = errors.New("the person took it off their list, unanswered")

func awaitAnswer(ctx context.Context, id, question string) (answer string, err error) {
	for {
		a, ok := loadAgent(agentPath(id))
		switch {
		case !ok:
			return "", errRemoved
		case a.Question == "":
			return "", errors.New("the question was taken back, or another message took its place")
		case a.Question != question:
			return "", errors.New("a newer question took its place")
		case a.Answer != "" || ctx.Err() != nil:
			err := changeAgent(id, func(a *agentFile) bool {
				if a.Question != question {
					return false
				}
				if answer, a.Answer, a.Waiter = a.Answer, "", 0; answer != "" {
					a.Question = ""
				}
				return true
			})
			if err == nil && answer == "" {
				err = errStopped
			}
			return answer, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(answerPoll):
		}
	}
}

// tellAgents puts a notification in the list of agents, with its body in full.
// named says whether the caller chose the name. question is the id of one that
// this process waits with; what was kept for it is its answer.
func (m notifyMessage) tellAgents(body string, named bool, question string) (kept string, err error) {
	err = changeAgent(m.Key, func(a *agentFile) bool {
		if named || a.Name == "" {
			a.Name, a.Named = m.From, named
		}
		if a.Title != "" {
			a.Name = a.Title
		}
		if a.Folder == "" {
			a.Folder, _ = os.Getwd()
		}
		if m.Link != "" {
			a.Link = m.Link
		}
		if pane, socket := replyPane(); pane != "" {
			a.Pane, a.Socket = pane, socket
		}
		a.say(agentMessage{Who: "agent", Level: m.Level, Title: m.Title, Body: strings.TrimSpace(body), Command: m.Command})
		if question == "" && a.waits() {
			return true // the question still stands: only another one takes its place
		}
		a.Kept = strings.TrimSpace(a.Answer + "\n" + a.Kept) // an older one not taken yet
		a.Reply, a.State = m.replyBy(), needsYou
		a.Question, a.Waiter, a.Answer = question, os.Getpid(), ""
		if question != "" && a.Kept != "" {
			kept, a.Kept, a.Question = a.Kept, "", ""
		}
		if kept != "" || m.Level == "info" && question == "" {
			a.State = finished
		}
		return true
	})
	return kept, err
}

// settleAgent takes back what an agent asked.
func settleAgent(id string) error {
	if _, ok := findAgent(id); !ok {
		return nil
	}
	return changeAgent(id, func(a *agentFile) bool {
		a.State, a.Question = finished, ""
		return true
	})
}
