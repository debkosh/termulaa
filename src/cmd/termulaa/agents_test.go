package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
)

// agentRig is a machine paired with a server, a phone, and the API.
type agentRig struct {
	*relay
	t     *testing.T
	api   http.Handler
	phone *age.X25519Identity
}

func newAgentRig(t *testing.T) *agentRig {
	t.Helper()
	r := &agentRig{relay: newRelay(t), t: t}
	for _, k := range []string{sessionEnv, "CLAUDE_CODE_SESSION_ID", "CLAUDE_PROJECT_DIR"} {
		t.Setenv(k, "")
	}
	r.phone = r.relay.phone("/phone")
	mux := http.NewServeMux()
	registerAgentRoutes(mux, &SessionManager{sessions: map[string]*Session{}})
	r.api = mux
	return r
}

func (r *agentRig) call(method, path, body string, out any) int {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.api.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			r.t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
	}
	return rec.Code
}

func (r *agentRig) agent(id string) (a agentView) {
	r.t.Helper()
	if path := "/api/agents/" + url.PathEscape(id); r.call("GET", path, "", nil) == http.StatusOK {
		r.call("GET", path, "", &a)
	}
	return a
}

func (r *agentRig) reply(id, text string) int {
	return r.call("POST", "/api/agents/"+url.PathEscape(id)+"/reply", `{"text":"`+text+`"}`, nil)
}

// told is what the phone has got so far, the last message.
func (r *agentRig) told() (int, notifyMessage) {
	got := r.sent("/phone")
	if len(got) == 0 {
		return 0, notifyMessage{}
	}
	return len(got), open(r.t, r.phone, got[len(got)-1])
}

func (r *agentRig) until(what string, ok func() bool) {
	r.t.Helper()
	for range 300 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.t.Fatalf("not so: %s", what)
}

type answered struct {
	words string
	err   error
}

// ask asks with a key, and returns when the question stands.
func (r *agentRig) ask(ctx context.Context, key, title string) <-chan answered {
	r.t.Helper()
	m := notifyMessage{V: 1, Level: "decision", Title: title, From: key, Key: key}
	if err := m.answerBy(byWait); err != nil {
		r.t.Fatal(err)
	}
	done := make(chan answered, 1)
	go func() {
		words, after, err := m.ask(ctx, "", false, func(err error) { r.t.Error(err) })
		if err == nil {
			after()
		}
		done <- answered{words, err}
	}()
	r.until(title, func() bool { a := r.agent(key); return a.Last == title && a.CanReply })
	return done
}

func (r *agentRig) want(c <-chan answered, words, problem string) {
	r.t.Helper()
	select {
	case got := <-c:
		if got.words != words || (got.err == nil) != (problem == "") || problem != "" && !strings.Contains(got.err.Error(), problem) {
			r.t.Fatalf("it ended with %q, %v; want %q, %q", got.words, got.err, words, problem)
		}
	case <-time.After(5 * time.Second):
		r.t.Fatalf("it still waits; want %q, %q", words, problem)
	}
}

func TestAQuestionIsAnswered(t *testing.T) {
	r := newAgentRig(t)
	ctx := context.Background()
	q := r.ask(ctx, "tea", "Tea or coffee?")
	if a := r.agent("tea"); a.State != needsYou || a.Reply != byWait || a.Terminal {
		t.Fatalf("asked: %+v", a)
	}
	r.until("the phone is told", func() bool { n, _ := r.told(); return n == 1 })
	if _, m := r.told(); m.Reply != byWait || m.Pane != "" || m.Machine != "laptop" {
		t.Fatalf("the phone got %+v", m)
	}
	// Whatever else is told with its key leaves the question standing.
	for _, level := range []string{"info", "decision", "blocker"} {
		runClient([]string{"notify", level, "The kettle is on, " + level, "-key", "tea"}, io.Discard, io.Discard)
		if a := r.agent("tea"); a.State != needsYou || a.Reply != byWait || !a.CanReply || a.Last != "The kettle is on, "+level {
			t.Fatalf("after another message: %+v", a)
		}
	}
	if c := r.reply("tea", "Tea"); c != http.StatusNoContent {
		t.Fatalf("reply: %d", c)
	}
	r.want(q, "Tea", "")
	if _, m := r.told(); m.Cancel != "tea" {
		t.Fatalf("not taken back from the phone: %+v", m)
	}
	if a := r.agent("tea"); a.State != finished || a.CanReply || a.Messages[len(a.Messages)-1].Title != "Tea" {
		t.Fatalf("answered: %+v", a)
	}

	// What is said then waits for the next question, which tells no phone.
	before, _ := r.told()
	if a, b := r.reply("tea", "With milk"), r.reply("tea", "and sugar"); a != http.StatusAccepted || b != http.StatusAccepted {
		t.Fatalf("kept: %d %d", a, b)
	}
	m := notifyMessage{V: 1, Level: "decision", Title: "Anything in it?", Key: "tea", Reply: byWait}
	if words, _, err := m.ask(ctx, "", false, nil); err != nil || words != "With milk\nand sugar" {
		t.Fatalf("the next question got %q, %v", words, err)
	}
	if n, _ := r.told(); n != before {
		t.Fatal("a phone was told of a question that had its answer")
	}
	r.want(r.askThenReply("tea", "One more?", "No"), "No", "")
}

func (r *agentRig) askThenReply(key, title, words string) <-chan answered {
	q := r.ask(context.Background(), key, title)
	r.reply(key, words)
	return q
}

func TestAQuestionEndsUnanswered(t *testing.T) {
	r := newAgentRig(t)
	ctx, stop := context.WithCancel(context.Background())
	q := r.ask(ctx, "k", "First?")
	stop()
	r.want(q, "", "stopped waiting")
	if a := r.agent("k"); a.State != needsYou || a.Reply != byWait || a.CanReply {
		t.Fatalf("stopped: %+v", a)
	}
	if c := r.reply("k", "late"); c != http.StatusConflict {
		t.Fatalf("a reply to nobody: %d", c)
	}

	ctx = context.Background()
	older := r.ask(ctx, "k", "Second?")
	newer := r.ask(ctx, "k", "Third?")
	r.want(older, "", "newer question")
	r.reply("k", "yes")
	r.want(newer, "yes", "")

	q = r.ask(ctx, "k", "Fourth?")
	runClient([]string{"notify", "-cancel", "k"}, io.Discard, io.Discard)
	r.want(q, "", "taken back")
	q = r.ask(ctx, "k", "Fifth?")
	if c := r.call("DELETE", "/api/agents/k", "", nil); c != http.StatusNoContent {
		t.Fatalf("remove: %d", c)
	}
	r.want(q, "", "took it off")
	if c := r.call("GET", "/api/agents/k", "", nil); c != http.StatusNotFound {
		t.Fatalf("removed: %d", c)
	}

	// The process is gone without a word.
	if err := changeAgent("k", func(a *agentFile) bool {
		a.Reply, a.State, a.Question, a.Waiter = byWait, needsYou, "q", 1<<30
		return true
	}); err != nil || r.agent("k").CanReply || r.reply("k", "hello") != http.StatusConflict {
		t.Fatalf("killed: %v %+v", err, r.agent("k"))
	}

	if err := os.Remove(rcStatePath()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (notifyMessage{Key: "k", Title: "x"}).ask(ctx, "", false, nil); err == nil || errors.Is(err, errStopped) {
		t.Fatalf("a machine without a server waits: %v", err)
	}
}

func TestNotifyShowsAProgram(t *testing.T) {
	r := newAgentRig(t)
	const id = "nightly/backup 1"
	run := func(code int, args ...string) {
		t.Helper()
		if got := runClient(append([]string{"notify"}, args...), io.Discard, io.Discard); got != code {
			t.Fatalf("%v: exit %d, want %d", args, got, code)
		}
	}
	run(0, "info", "Backed up 41 GB", "-from", id)
	if a := r.agent(id); a.ID != id || a.Name != id || a.State != finished || a.Reply != byNone || a.CanReply {
		t.Fatalf("finished: %+v", a)
	}
	if c := r.reply(id, "thanks"); c != http.StatusConflict {
		t.Fatalf("a reply to none: %d", c)
	}
	run(0, "blocker", "The disk is full", "-from", id, "-body", "0 bytes left", "-link", "https://nas.test/")
	if a := r.agent(id); a.State != needsYou || a.Reply != byLink || a.Link != "https://nas.test/" || a.Messages[1].Body != "0 bytes left" {
		t.Fatalf("blocked: %+v", a)
	}
	run(0, "decision", "Unlock the keys", "-from", id, "-command", " keykosh unlock\n", "-link", "https://nas.test/")
	if m := r.agent(id).Messages[2]; m.Command != "keykosh unlock" || m.Body != "" {
		t.Fatalf("a command: %+v", m)
	}
	run(0, "-cancel", id)
	if a := r.agent(id); a.State != finished {
		t.Fatalf("taken back: %+v", a)
	}
	run(exitUsage, "decision", "x", "-reply", "link")
	run(exitUsage, "decision", "x", "-reply", "terminal")
	run(exitUsage, "decision", "x", "-reply", "shout")

	t.Setenv(sessionEnv, "abc123")
	run(0, "decision", "Merge?", "-from", id, "-link", "https://nas.test/")
	if _, m := r.told(); m.Pane != "abc123" || m.Reply != "" {
		t.Fatalf("typed into its terminal: %+v", m)
	}
	run(0, "decision", "Merge?", "-from", id, "-link", "https://nas.test/", "-reply", "none")
	if _, m := r.told(); m.Pane != "" || m.Reply != byNone || r.agent(id).Reply != byNone {
		t.Fatalf("with no answer: %+v", m)
	}

	// 0.17 wrote files that do not say how their agent is answered.
	if err := os.WriteFile(agentPath("old"), []byte(`{"id":"old","name":"old","state":"working","reply":"","pid":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := r.call("GET", "/api/agents/old", "", nil); c != http.StatusNotFound || len(listAgents()) != 1 {
		t.Fatalf("an agent of 0.17 is listed: %d", c)
	}
}
